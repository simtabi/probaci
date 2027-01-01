package fleet

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/store"
)

// Image is GitHub's own runner image, version 2.339.1. GitHub refuses runners that are
// months old, so it has to be moved on; a pool can name another.
const Image = "ghcr.io/actions/actions-runner@sha256:c42d2486c3e48af611257202bf1616cceaa916d5b56d5a1c84a5a138d206e84f"

const (
	poll = 30 * time.Second
	// settle is how long a runner may take to appear at GitHub, or an idle one that
	// nothing waits for any more is kept.
	settle      = 2 * time.Minute
	longestWait = 10 * time.Minute
	logLimit    = "20000" // lines
	logBytes    = 4 << 20
	lineLimit   = 300 // of what a runner said last, in an event
	pullLimit   = 15 * time.Minute
	// A list of GitHub's can leave one out by mistake, so a runner that is missing is
	// stopped only after this many looks, and one with a job after more.
	missingIdle = 2
	missingBusy = 6
	eventsLimit = 1 << 20
)

// Event is one thing the supervisor did.
type Event struct {
	Time   string `json:"time"`
	Kind   string `json:"kind"` // up | started | stopped | ended | removed | problem | down
	Pool   string `json:"pool,omitempty"`
	Runner string `json:"runner,omitempty"`
	Text   string `json:"text"`
}

// Supervisor starts runners in containers and VMs and clears up after them. Nothing else
// starts one. What runs is asked of the container runtime, of the lock each VM's runner
// holds, and of the platform each time, so a supervisor that was killed leaves nothing the next
// one cannot find.
type Supervisor struct {
	Bin    string // the container runtime, or "" where there is none
	VMPal  string // the vmpal command, or ""
	Only   string // one pool, or every one
	Once   bool   // start one runner, wait for it to end, and stop
	Dry    bool   // only say what would be done
	Client func(Connection) (Platform, error)
	Now    func() time.Time
	Say    func(Event)
	// Awake keeps this computer from going to sleep until what it returns is called. It is
	// called while a job runs; nil where nothing does that.
	Awake   func() func()
	Service bool // this computer started it, not a person

	id       string
	clients  map[string]Platform
	looks    map[string]look          // by connection
	busy     map[string]time.Time     // since when, by runner
	waited   map[string]time.Duration // how long its job had waited, by runner
	quiet    map[string]time.Time     // no new runner before, by pool
	failures map[string]int
	said     map[string]string // the last problem, by connection or pool
	images   map[string]bool
	halted   map[string]bool   // stopped by us, so how it ended says nothing
	once     string            // the one runner of Once
	refused  error             // why Once could not start it
	seen     *Status           // what this look saw, for the pages; nil outside Up
	why      map[string]string // the last failure, by pool
	missing  map[string]int    // looks in a row in which the platform did not list it, by runner
	blind    bool              // the last look could not see everything
	unseen   error             // why it could not see the runner End looks after
	stop     context.Context   // ends when no more work is wanted; nil outside Up
	sole     string            // the one runner End looks after
	wanted   string            // of it
	rested   func()            // ends Awake; nil while no job runs
}

// look is the last time the waiting jobs of a connection were read.
type look struct {
	jobs   [][]string
	waited map[string]time.Duration // of jobs that had begun, by runner
	next   time.Time
}

// machine is one container or clone of ours.
type machine struct {
	name, pool, on string
	place          string        // what on served when it started; "" is not known
	limit          time.Duration // the longest its job may take; 0 is not known
	alive          bool
	vm             bool
	rent           string // where the token of its rented server is kept; "" for other machines
	exit           int
	runner         int64
	started        time.Time
}

// Dir is where the log of each runner and the list of events are.
func Dir() (string, error) {
	logs := diag.Dir()
	if logs == "" {
		return "", exitcode.New(exitcode.Environment, "this user has no folder for logs; set PROBACI_LOG_DIR")
	}
	return filepath.Join(logs, "runners"), nil
}

var runnerRe = regexp.MustCompile(`^probaci-([a-z0-9][a-z0-9-]{0,30})-([0-9a-f]{8})-[0-9a-f]{6}$`)

// IsRunner reports whether name is one probaci could have given a runner.
func IsRunner(name string) bool { return runnerRe.MatchString(name) }

// open takes the lock that lets one supervisor of this user run at a time.
func (s *Supervisor) open(ctx context.Context) (*store.Lock, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	lock, err := store.AcquireFile(ctx, filepath.Join(dir, "up.lock"), 0)
	if err != nil {
		return nil, exitcode.New(exitcode.Environment, "probaci runners up is already running, or its lock cannot be taken: %v", err)
	}
	// A supervisor killed while it started a runner may have left a registration.
	left, _ := filepath.Glob(filepath.Join(dir, "registration-*"))
	for _, f := range left {
		_ = os.Remove(f)
	}
	if s.id, err = identity(filepath.Join(dir, "id")); err != nil {
		lock.Release()
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	s.waited = map[string]time.Duration{}
	s.clients, s.busy, s.quiet = map[string]Platform{}, map[string]time.Time{}, map[string]time.Time{}
	s.failures, s.said, s.images = map[string]int{}, map[string]string{}, map[string]bool{}
	s.halted, s.why, s.looks, s.missing = map[string]bool{}, map[string]string{}, map[string]look{}, map[string]int{}
	return lock, nil
}

// identity tells the runners of this user on this computer from those of another. The
// computer's name would not do: a network can change it.
func identity(file string) (string, error) {
	raw, err := os.ReadFile(file)
	if err == nil && regexp.MustCompile(`^[0-9a-f]{8}$`).Match(raw) {
		return string(raw), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	id := random(4)
	return id, store.WriteFileAtomic(file, []byte(id))
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // it never fails
	return hex.EncodeToString(b)
}

func (s *Supervisor) pools(setup *Setup) ([]Pool, error) {
	var out []Pool
	for _, p := range setup.Pools {
		if s.Only != "" && p.Name != s.Only {
			continue
		}
		needs := p
		if s.Once { // it starts one whatever waits
			needs.Min = max(p.Min, 1)
		}
		if why := setup.Obstacle(needs); why != "" {
			return nil, exitcode.New(exitcode.Usage, "pool %s cannot be served: %s; --pool serves another alone", p.Name, why)
		}
		if s.Once && p.Paused {
			return nil, exitcode.New(exitcode.Usage, "pool %s is paused; probaci runners resume %s lets it take jobs", p.Name, p.Name)
		}
		out = append(out, p)
	}
	switch {
	case len(out) == 0 && s.Only != "":
		return nil, exitcode.New(exitcode.Usage, "there is no pool %q", s.Only)
	case len(out) == 0:
		return nil, exitcode.New(exitcode.Usage, "there is no pool yet; probaci runners pool add NAME --on CONNECTION --backend container adds one")
	case s.Once && len(out) > 1:
		return nil, exitcode.New(exitcode.Usage, "--once starts one runner, so choose its pool with --pool")
	}
	return out, nil
}

// drainPoll is how often a supervisor that ends looks; shorter in tests.
var drainPoll = 3 * time.Second

// Up keeps the pools at the size they need until ctx ends. Then idle runners go at once and
// running jobs are waited for, until hurry ends; what still runs then is found by the next Up.
func (s *Supervisor) Up(ctx context.Context, hurry func() (context.Context, context.CancelFunc)) error {
	setup, err := Load()
	if err != nil {
		return err
	}
	pools, err := s.pools(setup)
	if err != nil {
		return err
	}
	lock, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()
	answered(askDown) // of an earlier one
	ctx, end := untilDown(ctx)
	defer end()
	defer answered(askDown)
	s.stop = ctx
	s.seen = &Status{Started: s.Now().UTC().Format(time.RFC3339), PID: os.Getpid(), Only: s.Only, Service: s.Service}
	if last, err := Last(); err == nil { // what an earlier one left is there until a look says otherwise
		for _, r := range last.Runners {
			r.Stage = "unknown"
			s.seen.Runners = append(s.seen.Runners, r)
		}
	}
	defer func() {
		s.wake(false)
		s.seen.Ended = true
		s.publish()
	}()
	s.publish() // a download can take minutes, and runners down has to find this supervisor
	for _, p := range pools {
		c, _ := setup.Connection(p.On)
		if err := s.fetch(ctx, c, p); ctx.Err() != nil {
			break // it was told to stop, which is no failure
		} else if err != nil {
			return err
		}
	}
	how := "press Ctrl-C to stop"
	if s.Service {
		how = "started by this computer"
	}
	s.say("up", "", "", fmt.Sprintf("serving %d pool(s); %s", len(pools), how))
	for ctx.Err() == nil {
		read := settingsTime()
		// Not ctx: a signal must not cut a registration off half way.
		alive, err := s.step(context.WithoutCancel(ctx), false)
		if err != nil {
			s.problem("probaci", err)
		}
		if s.Once && s.refused != nil {
			return s.refused
		}
		if s.Once && s.once != "" && err == nil && !s.blind && !slices.ContainsFunc(alive, func(m machine) bool { return m.name == s.once }) {
			s.say("down", "", "", "the runner has ended")
			return nil
		}
		wait := poll
		if s.Once && s.once != "" {
			wait = drainPoll
		}
		s.rest(ctx, wait, read)
	}
	s.say("stopped", "", "", "taking no more jobs; press Ctrl-C again to leave running jobs to the next probaci runners up")
	s.seen.Draining = true
	last, stop := hurry()
	defer stop()
	for unsure := 1; ; unsure++ {
		alive, err := s.step(context.WithoutCancel(ctx), true)
		if err != nil {
			s.problem("probaci", err)
		} else if len(alive) == 0 && !s.blind {
			s.say("down", "", "", "no runner is left")
			return nil
		} else if len(alive) > 0 {
			unsure = 0
		} else if s.Service && unsure >= missingBusy { // nobody is there to press Ctrl-C again
			s.say("down", "", "", "no runner is left here; what could not be asked is looked at by the next probaci runners up")
			return nil
		}
		if pause(last, drainPoll); last.Err() != nil {
			s.say("down", "", "", fmt.Sprintf("%d runner(s) left running", len(alive)))
			return nil
		}
	}
}

// Preview says what Up would do at its first look.
func (s *Supervisor) Preview(ctx context.Context) error {
	setup, err := Load()
	if err != nil {
		return err
	}
	if _, err := s.pools(setup); err != nil {
		return err
	}
	lock, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()
	s.Dry = true
	_, err = s.step(ctx, false)
	return err
}

// Clean removes what a killed supervisor left: ended containers, idle runners, and
// registrations without a container. A runner with a job is left, and returned.
func (s *Supervisor) Clean(ctx context.Context) (left int, err error) {
	lock, err := s.open(ctx)
	if err != nil {
		return 0, err
	}
	defer lock.Release()
	alive, err := s.step(ctx, true)
	for look := 1; err == nil && !s.Dry && len(alive) > 0 && look <= missingIdle; look++ {
		alive, err = s.step(ctx, true) // what one look stopped is removed by the next
	}
	return len(alive), err
}

// rest waits for d, or until someone changes the pools or asks for something.
func (s *Supervisor) rest(ctx context.Context, d time.Duration, read time.Time) {
	requests := asked()
	for end := time.Now().Add(d); ctx.Err() == nil && time.Now().Before(end) && settingsTime().Equal(read) && maps.Equal(asked(), requests); {
		pause(ctx, time.Second)
	}
}

// settingsTime is when the settings were last written.
func settingsTime() time.Time {
	file, _ := File()
	fi, err := os.Stat(file)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func verb(dry bool, why string) string {
	if dry {
		return "would stop it: " + why
	}
	return why
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// step looks once, does what is needed, and returns the runners still there.
func (s *Supervisor) step(ctx context.Context, drain bool) ([]machine, error) {
	setup, err := Load()
	if err != nil {
		return nil, err
	}
	all, off, err := s.machines(ctx, setup)
	if err != nil {
		return nil, err
	}
	s.blind, s.unseen = off != nil, nil
	wants := asked()
	if s.sole != "" {
		wants = map[string]string{s.sole: s.wanted}
	} else if off == nil && s.Only == "" && !s.Dry {
		for name := range wants {
			if !slices.ContainsFunc(all, func(m machine) bool { return m.name == name }) {
				answered(askPrefix + name)
			}
		}
	}
	var alive []machine
	seen := map[string]bool{}
	stage := map[string]string{}
	if s.seen != nil {
		s.seen.Waiting, s.seen.Problems, s.seen.Unread = map[string]int{}, map[string]string{}, map[string]string{}
	}
	if off == nil {
		delete(s.said, "containers")
	} else {
		s.problem("containers", off)
		if s.seen != nil {
			for _, p := range setup.Pools {
				if p.Backend == "container" {
					s.seen.Problems[p.Name] = clean(off.Error())
				}
			}
		}
	}
	strange := func(m machine, c Connection) bool { return m.place != "" && sameWhere(m.place) != c.where() }
	for _, c := range setup.Connections {
		seen[c.Name] = true
		here := slices.DeleteFunc(slices.Clone(all), func(m machine) bool { return m.on != c.Name || strange(m, c) || s.sole != "" && m.name != s.sole })
		pools := slices.DeleteFunc(slices.Clone(setup.Pools), func(p Pool) bool {
			return s.sole != "" || p.On != c.Name || p.Backend == "host" || s.Only != "" && p.Name != s.Only
		})
		if len(here) == 0 && len(pools) == 0 {
			continue
		}
		// Which registrations belong to a container is not known while the runtime is off.
		hidden := func(pool string) bool {
			p, ok := setup.Pool(pool)
			return off != nil && (!ok || p.Backend == "container")
		}
		kept, err := s.place(ctx, glance{c, pools, here, all, drain, stage, wants, len(setup.Connections), hidden})
		alive = append(alive, kept...)
		for _, m := range kept { // the next connection may be to the same place
			if m.name != "" && !slices.ContainsFunc(all, func(o machine) bool { return o.name == m.name }) { // a dry run names none
				all = append(all, m)
			}
		}
		if err != nil {
			s.blind, s.unseen = true, err
			delete(s.clients, c.Name) // the token may have been replaced
			if s.seen != nil {
				s.seen.Unread[c.Name] = clean(err.Error())
			}
			s.problem(c.Name, err)
			continue
		}
		delete(s.said, c.Name)
	}
	for _, m := range all {
		if s.sole != "" && m.name != s.sole {
			continue
		}
		if c, _ := setup.Connection(m.on); !seen[m.on] || strange(m, c) {
			err := fmt.Errorf("%s serves %s, which is no longer a connection; connect it again to have the runner removed", m.name, strings.TrimSpace(m.on+" "+m.place))
			s.unseen = err
			s.problem(m.name, err)
			if m.alive {
				alive = append(alive, m)
			}
		}
	}
	if s.seen != nil {
		s.seen.Runners = []Seen{}
		for _, m := range alive {
			s.seen.Runners = append(s.seen.Runners, Seen{Name: m.name, Pool: m.pool, On: m.on, Stage: cmp.Or(stage[m.name], "unknown"), Started: m.started.UTC().Format(time.RFC3339)})
		}
		for pool, why := range s.why {
			s.seen.Problems[pool] = why
		}
		s.publish()
		// A job goes on while the server that gave it cannot be reached.
		s.wake(slices.ContainsFunc(alive, func(m machine) bool { return !s.busy[m.name].IsZero() }))
	}
	return alive, nil
}

// wake keeps the computer from sleeping while a job runs.
func (s *Supervisor) wake(busy bool) {
	switch {
	case s.Awake == nil:
	case busy && s.rested == nil:
		s.rested = s.Awake()
	case !busy && s.rested != nil:
		s.rested()
		s.rested = nil
	}
}

// Failed writes down why a supervisor that this computer started has ended. It is tried again
// every minute, so what the last event says already is not said again.
func (s *Supervisor) Failed(err error) {
	if last, _ := Events(1); len(last) == 1 && last[0].Kind == "problem" && last[0].Text == clean(err.Error()) {
		return
	}
	if dir, err := Dir(); err == nil { // it may have failed before there was a folder
		_ = os.MkdirAll(dir, 0o700)
	}
	s.say("problem", "", "", err.Error())
}

// glance is what one look knows about one connection.
type glance struct {
	c           Connection
	pools       []Pool
	here, all   []machine // of this connection, and of every one
	drain       bool
	stage       map[string]string
	wants       map[string]string // what was asked of a runner
	connections int
	hidden      func(pool string) bool // its containers cannot be seen in this look
}

// place looks after the runners of one connection, and notes the stage of each.
func (s *Supervisor) place(ctx context.Context, l glance) ([]machine, error) {
	c, pools, here, drain, stage := l.c, l.pools, l.here, l.drain, l.stage
	alive := slices.DeleteFunc(slices.Clone(here), func(m machine) bool { return !m.alive })
	g, ok := s.clients[c.Name]
	if !ok {
		var err error
		if g, err = s.Client(c); err != nil {
			return alive, err
		}
		s.clients[c.Name] = g
	}
	listed, err := g.Runners(ctx, c)
	if err != nil {
		return alive, err
	}
	at := map[string]Runner{}
	for _, r := range listed {
		at[r.Name] = r
	}
	for _, m := range here {
		if !m.alive {
			if err := s.finish(ctx, g, c, m, at[m.name]); err != nil {
				return alive, err
			}
		}
	}
	// GitLab calls a runner online for two hours after it was last heard of, so there that
	// says nothing; whether it has a job is asked before it goes.
	for _, r := range listed {
		part := runnerRe.FindStringSubmatch(r.Name)
		if part == nil || part[2] != s.id || s.Only != "" && part[1] != s.Only || r.Status != "offline" && c.Platform != "gitlab" || r.Busy || s.sole != "" ||
			l.hidden(part[1]) || slices.ContainsFunc(l.all, func(m machine) bool { return m.name == r.Name }) {
			continue
		}
		if s.Dry {
			s.say("removed", part[1], r.Name, "would remove its registration, which has no container")
			continue
		}
		if gone, err := g.Remove(ctx, c, r.ID); err != nil {
			return alive, err
		} else if gone {
			s.say("removed", part[1], r.Name, "its registration had no container")
		}
	}

	// late ends a job that has run for longer than it may.
	late := func(m machine) error {
		longest := m.limit // as it was when the runner started
		if i := slices.IndexFunc(pools, func(p Pool) bool { return p.Name == m.pool }); i >= 0 && longest == 0 {
			longest, _ = time.ParseDuration(pools[i].Timeout)
		}
		if longest == 0 || s.Dry || s.Now().Sub(s.busy[m.name]) <= longest {
			return nil
		}
		s.say("stopped", m.pool, m.name, "its job took longer than "+longest.String())
		stage[m.name] = "stopping"
		return s.halt(ctx, m)
	}
	idle, working := map[string][]machine{}, map[string]int{}
	for _, m := range alive {
		r, known := at[m.name]
		if known {
			delete(s.missing, m.name)
		} else if s.Now().Sub(m.started) > settle {
			s.missing[m.name]++
		}
		enough := missingIdle
		if !s.busy[m.name].IsZero() || m.place == "" { // GitHub is not asked about the latter
			enough = missingBusy
		}
		if m.vm && r.Status == "online" { // it has read its registration
			if file, err := vmPath(m.name, "jit"); err == nil {
				_ = os.Remove(file)
			}
		}
		switch {
		case known && r.Busy:
			working[m.pool]++
			stage[m.name] = "busy"
			if s.busy[m.name].IsZero() {
				s.busy[m.name] = s.Now()
			}
			if l.wants[m.name] == atOnce {
				s.say("stopped", m.pool, m.name, verb(s.Dry, "someone asked for that; its job ends too"))
				if stage[m.name] = "stopping"; s.Dry {
					continue
				}
				if err := s.halt(ctx, m); err != nil {
					return alive, err
				}
				continue
			}
			if err := late(m); err != nil {
				return alive, err
			}
		case s.missing[m.name] > 0 && s.missing[m.name] < enough && l.wants[m.name] != atOnce:
			working[m.pool]++ // it may well have a job
		case !known && s.Now().Sub(m.started) > settle:
			working[m.pool]++ // it takes its place until it has ended
			// Its job is over, or someone removed it at GitHub: it will get no other. The
			// list may also have left it out, so GitHub is asked for this one.
			if !s.Dry && m.place != "" { // else its number may be another's
				gone, err := g.Remove(ctx, c, m.runner)
				if err != nil {
					return alive, err
				}
				if !gone && l.wants[m.name] != atOnce {
					stage[m.name] = "busy"
					if s.busy[m.name].IsZero() {
						s.busy[m.name] = s.Now()
					}
					if err := late(m); err != nil {
						return alive, err
					}
					continue
				}
			}
			stage[m.name] = "stopping"
			if !s.Dry {
				if err := s.halt(ctx, m); err != nil {
					return alive, err
				}
			}
			s.say("stopped", m.pool, m.name, c.Site()+" no longer knows it")
		default:
			idle[m.pool] = append(idle[m.pool], m)
			if stage[m.name] = "starting"; r.Status == "online" {
				stage[m.name] = "idle"
			}
		}
	}
	retire := func(m machine, why string) error {
		if stage[m.name] == "stopping" {
			return nil
		}
		if s.Dry {
			s.say("stopped", m.pool, m.name, verb(true, why))
			return nil
		}
		if m.place == "" && at[m.name].ID != m.runner {
			return nil // started by an earlier version, so its number may be another's
		}
		// The platform is asked whether it is still idle, so no job is cut off.
		gone, err := g.Remove(ctx, c, m.runner)
		if err != nil || !gone {
			return err
		}
		s.say("stopped", m.pool, m.name, why)
		stage[m.name] = "stopping"
		return s.halt(ctx, m)
	}
	paused := func(name string) bool {
		return slices.ContainsFunc(pools, func(p Pool) bool { return p.Name == name && p.Paused })
	}
	for _, ms := range idle {
		for _, m := range ms {
			i := slices.IndexFunc(pools, func(p Pool) bool { return p.Name == m.pool })
			switch {
			case l.wants[m.name] != "":
				err = retire(m, "someone asked for that")
			case i >= 0 && !m.started.After(pools[i].changed()):
				err = retire(m, "its pool was changed since it started")
			case at[m.name].Paused: // by a removal that was cut off, or by someone
				err = retire(m, "it was paused at "+c.Site())
			}
			if err != nil {
				return alive, err
			}
		}
	}
	if s.sole != "" {
		return alive, nil
	}
	if len(idle) > 0 && !drain {
		// A repository can become public while runners wait for it.
		open, err := g.Open(ctx, c)
		if err != nil {
			return alive, err
		}
		if open != "" {
			for _, ms := range idle {
				for _, m := range ms {
					if err := retire(m, open); err != nil {
						return alive, err
					}
				}
			}
			idle = map[string][]machine{}
		}
	}
	for name, ms := range idle {
		for _, m := range ms {
			old := m.vm && m.limit > 0 && s.Now().Sub(m.started)+m.limit > cloneLimit || m.rent != "" && s.Now().Sub(m.started) > idleServer
			if old && !drain {
				if err := retire(m, "it has waited so long that its VM could end in the middle of a job"); err != nil {
					return alive, err
				}
			}
		}
		if drain || paused(name) || !slices.ContainsFunc(pools, func(p Pool) bool { return p.Name == name }) {
			for _, m := range ms {
				if err := retire(m, "it had no job"); err != nil {
					return alive, err
				}
			}
		}
	}
	if drain {
		return alive, nil
	}
	fresh := false
	if !s.Once && slices.ContainsFunc(pools, func(p Pool) bool { return !p.Paused }) {
		if fresh, err = s.look(ctx, g, c, l.connections); err != nil {
			return alive, err
		}
		for _, m := range alive {
			if waited, ok := s.looks[c.Name].waited[m.name]; ok {
				s.waited[m.name] = waited
			}
		}
	}
	for _, p := range pools {
		if p.Paused || l.hidden(p.Name) {
			continue
		}
		waiting := 0
		if s.Once {
			if s.once != "" {
				continue
			}
			if waiting = 1; len(idle[p.Name]) > 0 { // left by an earlier supervisor
				i := slices.IndexFunc(idle[p.Name], func(m machine) bool { return stage[m.name] != "stopping" })
				if i < 0 {
					continue // once it is gone, another one starts
				}
				s.once = idle[p.Name][i].name
			}
		} else {
			offers := c.offers(p)
			for _, job := range s.looks[c.Name].jobs {
				if c.serves(offers, job) {
					waiting++
				}
			}
		}
		if s.seen != nil {
			s.seen.Waiting[p.Name] = waiting
		}
		need := waiting
		if !s.Once && !fresh {
			// Those jobs may have begun since, so what is there stays and nothing is added.
			need = len(idle[p.Name])
		}
		want := min(max(p.Min, need), p.Max-working[p.Name])
		for _, m := range idle[p.Name][min(len(idle[p.Name]), max(want, 0)):] {
			if s.Now().Sub(m.started) > settle && !s.Once {
				if err := retire(m, "nothing waits for it"); err != nil {
					return alive, err
				}
			}
		}
		for i := len(idle[p.Name]); i < want; i++ {
			if s.Now().Before(s.quiet[p.Name]) {
				break
			}
			m, err := s.start(ctx, g, c, p)
			if err != nil && s.stop != nil && s.stop.Err() != nil {
				break // it was told to stop, which is no failure
			}
			if err != nil {
				s.failed(p.Name, err)
				s.refused = err
				break
			}
			alive = append(alive, m)
			stage[m.name] = "starting"
			delete(s.why, p.Name)
			if s.Once {
				s.once = m.name
				break
			}
		}
	}
	return alive, nil
}

// look reads the jobs that wait, unless it is too soon for that, and says whether it did.
func (s *Supervisor) look(ctx context.Context, g Platform, c Connection, connections int) (bool, error) {
	last := s.looks[c.Name]
	if s.Now().Before(last.next) {
		return false, nil
	}
	limit, err := g.Limit(ctx)
	if err != nil {
		return false, err
	}
	q, err := g.Queued(ctx, c)
	last.next = time.Time{}
	if wait := Pace(q.Asked, limit, connections); wait > poll {
		last.next = s.Now().Add(wait) // also after a failure, which used requests as well
	}
	if err == nil {
		last.jobs = q.Jobs
		last.waited = q.Waited
	}
	s.looks[c.Name] = last
	return err == nil, err
}

// start registers a runner and starts its container.
func (s *Supervisor) start(ctx context.Context, g Platform, c Connection, p Pool) (machine, error) {
	// Asked each time: a repository can become public.
	if err := g.Usable(ctx, c); err != nil {
		return machine{}, err
	}
	if s.Dry {
		s.say("started", p.Name, "", "would start a runner")
		return machine{}, nil
	}
	if err := s.fetch(ctx, c, p); err != nil {
		return machine{}, err
	}
	name := prefix + p.Name + "-" + s.id + "-" + random(3)
	id, registration, err := g.Register(ctx, c, name, p.Labels)
	if err != nil {
		return machine{}, err
	}
	limit, _ := time.ParseDuration(p.Timeout) // checked when the pool was read
	m := machine{name: name, pool: p.Name, on: c.Name, place: c.where(), limit: limit, alive: true, vm: p.Backend == "vm", runner: id, started: s.Now()}
	if p.Server != nil {
		m.rent = p.Server.Token
	}
	if err := s.launch(ctx, c, p, m, registration); err != nil {
		_ = s.remove(ctx, m)
		_, removed := g.Remove(ctx, c, id)
		return machine{}, errors.Join(err, removed)
	}
	s.say("started", p.Name, name, "waiting for a job")
	return m, nil
}

func (s *Supervisor) launch(ctx context.Context, c Connection, p Pool, m machine, registration string) error {
	if m.vm {
		return s.launchVM(c, p, m, registration)
	}
	if p.Server != nil {
		return s.launchServer(ctx, p, m, registration)
	}
	dir, err := Dir()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "registration-") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString("ACTIONS_RUNNER_INPUT_JITCONFIG=" + registration + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	_, err = s.docker(ctx, Args(p, m.name, m.on, m.place, s.id, m.runner, m.started, f.Name())...)
	return err
}

// Args is the command that starts one runner. Exposed for tests: it is the security
// boundary. The container gets no folder of this computer and no socket.
func Args(p Pool, name, on, place, id string, number int64, started time.Time, envFile string) []string {
	return []string{
		"run", "-d", "--name", name,
		"--label", "probaci.fleet=" + id, "--label", "probaci.pool=" + p.Name, "--label", "probaci.on=" + on,
		"--label", "probaci.place=" + place, "--label", "probaci.limit=" + p.Timeout,
		"--label", "probaci.runner=" + strconv.FormatInt(number, 10), "--label", "probaci.started=" + strconv.FormatInt(started.Unix(), 10),
		"--env-file", envFile,
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--pids-limit", "4096",
		"--cpus", strconv.Itoa(p.CPUs), "--memory", p.Memory,
		cmp.Or(p.Image, Image), "/home/runner/run.sh",
	}
}

// fetch makes sure that there is something to start a runner from.
func (s *Supervisor) fetch(ctx context.Context, c Connection, p Pool) error {
	if p.Backend == "vm" {
		if err := CheckBase(ctx, s.VMPal, p.Base(), c.Platform); err != nil {
			return err
		}
		image, _, err := FindImage(p.Base())
		if err != nil {
			return err
		}
		return p.hooksReady(image.Runs())
	}
	if p.Server != nil {
		return nil
	}
	if s.Bin == "" {
		return exitcode.New(exitcode.Environment, "pool %s needs a container runtime, and none was found; install Docker or Podman", p.Name)
	}
	image := cmp.Or(p.Image, Image)
	if s.images[image] {
		return nil
	}
	if s.stop != nil {
		ctx = s.stop // unlike the rest of a look, a download can be cut off
	}
	ctx, cancel := context.WithTimeout(ctx, pullLimit)
	defer cancel()
	run := runner.RuntimeCommand(s.Bin)
	if _, err := run(ctx, "image", "inspect", image); err != nil {
		s.say("up", p.Name, "", "downloading "+image)
		if _, err := run(ctx, "pull", "-q", image); err != nil {
			return exitcode.New(exitcode.Environment, "%v", err)
		}
	}
	s.images[image] = true
	return nil
}

func (s *Supervisor) docker(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := runner.RuntimeCommand(s.Bin)(ctx, args...)
	if err != nil {
		return "", exitcode.New(exitcode.Environment, "%v", err)
	}
	return out, nil
}

// halt lets the runner end by itself for half a minute; the next step clears it up.
func (s *Supervisor) halt(ctx context.Context, m machine) error {
	s.halted[m.name] = true
	if m.vm {
		return haltVM(m)
	}
	if m.rent != "" {
		return s.haltServer(ctx, m)
	}
	_, err := s.docker(ctx, "stop", "-t", "30", m.name)
	return err
}

// remove takes an ended runner away.
func (s *Supervisor) remove(ctx context.Context, m machine) error {
	if m.vm {
		return s.removeVM(ctx, m)
	}
	if m.rent != "" {
		return s.removeServer(ctx, m)
	}
	_, err := s.docker(ctx, "rm", "-f", "-v", m.name)
	return err
}

// machines finds every runner. off says why those in containers cannot be seen, where a
// pool needs them; the VMs are looked after all the same.
func (s *Supervisor) machines(ctx context.Context, setup *Setup) (found []machine, off, err error) {
	if found, err = s.vms(); err != nil {
		return found, nil, err
	}
	rented, err := s.servers(ctx, setup)
	if found = append(found, rented...); err != nil || s.Bin == "" {
		return found, nil, err
	}
	more, off := s.containers(ctx)
	served := func(p Pool) bool { return p.Backend == "container" && (s.Only == "" || p.Name == s.Only) }
	if off != nil && !slices.ContainsFunc(setup.Pools, served) {
		off = nil // a runtime that nobody needs here may be off
	}
	return append(found, more...), off, nil
}

func (s *Supervisor) containers(ctx context.Context) ([]machine, error) {
	ids, err := s.docker(ctx, "ps", "-aq", "--filter", "label=probaci.fleet="+s.id)
	if err != nil || strings.TrimSpace(ids) == "" {
		return nil, err
	}
	const format = `{{.Name}}|{{.State.Status}}|{{.State.ExitCode}}|{{index .Config.Labels "probaci.pool"}}|{{index .Config.Labels "probaci.on"}}|{{index .Config.Labels "probaci.runner"}}|{{index .Config.Labels "probaci.started"}}|{{index .Config.Labels "probaci.place"}}|{{index .Config.Labels "probaci.limit"}}`
	out, err := s.docker(ctx, append([]string{"inspect", "--format", format}, strings.Fields(ids)...)...)
	if err != nil {
		return nil, err
	}
	var found []machine
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(strings.TrimSpace(l), "|")
		if len(f) != 9 {
			return nil, exitcode.New(exitcode.Environment, "%s describes a container in a form probaci does not know", s.Bin)
		}
		m := machine{name: strings.TrimPrefix(f[0], "/"), pool: f[3], on: f[4], place: f[7]}
		// The name becomes a file name, so a container that only carries our label is left alone.
		if part := runnerRe.FindStringSubmatch(m.name); part == nil || part[1] != m.pool || part[2] != s.id || s.Only != "" && m.pool != s.Only {
			continue
		}
		// One that was made and never started is what a cut-off start leaves.
		m.alive = f[1] != "exited" && f[1] != "dead" && f[1] != "created"
		m.exit, _ = strconv.Atoi(f[2])
		m.runner, _ = strconv.ParseInt(f[5], 10, 64)
		sec, _ := strconv.ParseInt(f[6], 10, 64)
		m.started = time.Unix(sec, 0)
		m.limit, _ = time.ParseDuration(f[8])
		found = append(found, m)
	}
	return found, nil
}

// finish keeps the log of an ended runner and removes the rest of it. listed is what
// the platform said of it in this look.
func (s *Supervisor) finish(ctx context.Context, g Platform, c Connection, m machine, listed Runner) error {
	if s.Dry {
		s.say("removed", m.pool, m.name, "would remove what is left of it")
		return nil
	}
	kept, last, text := "its log could not be kept", "", ""
	if dir, err := Dir(); err == nil {
		text, err = Log(ctx, s.Bin, m.name)
		if last = short(lastLine(text)); err == nil && store.WriteFileAtomic(filepath.Join(dir, m.name+".log"), []byte(text)) == nil {
			kept = "probaci runners logs " + m.name + " shows its log"
		}
	}
	unused := s.busy[m.name].IsZero() && listed.Name == m.name && !listed.Busy
	if unused { // asked first: the answer goes with the runner
		var err error
		if unused, err = g.Unused(ctx, m.runner); err != nil {
			return err
		}
	}
	gone := true
	if m.place != "" || listed.ID == m.runner { // else its number may be another's
		if _, known := s.waited[m.name]; !known && !unused {
			// Before the runner goes. A failure here only leaves the time unknown.
			if waited, ok, err := g.Waited(ctx, m.runner); err != nil {
				diag.Log().Warn("runners", "waited", err)
			} else if ok {
				s.waited[m.name] = waited
			}
		}
		var err error
		if gone, err = g.Remove(ctx, c, m.runner); err != nil {
			return err
		}
	}
	if !gone {
		kept += "; " + c.Site() + " still counts a job on it; it goes once that ends"
	}
	if err := s.remove(ctx, m); err != nil {
		return err
	}
	answered(askPrefix + m.name)
	s.did(c, m, text)
	halted := s.halted[m.name]
	delete(s.busy, m.name)
	delete(s.waited, m.name)
	delete(s.halted, m.name)
	delete(s.missing, m.name)
	if (m.exit != 0 || unused) && !halted {
		s.say("ended", m.pool, m.name, fmt.Sprintf("exit %d; %s", m.exit, kept))
		how := fmt.Sprintf("%s ended with %d", m.name, m.exit)
		if m.exit == 0 {
			how = m.name + " ended without doing a job"
		}
		failure := exitcode.New(exitcode.Environment, "%s", strings.TrimSuffix(how+": "+last, ": "))
		s.failed(m.pool, failure)
		if m.name == s.once {
			s.refused = failure
		}
		return nil
	}
	s.failures[m.pool] = 0
	s.say("ended", m.pool, m.name, kept)
	return nil
}

// failed makes the pool wait longer after each failure in a row.
func (s *Supervisor) failed(pool string, err error) {
	wait := min(poll<<min(s.failures[pool], 8), longestWait)
	s.failures[pool]++
	s.quiet[pool] = s.Now().Add(wait)
	s.why[pool] = clean(err.Error())
	s.say("problem", pool, "", fmt.Sprintf("%v; trying again in %s", err, wait))
}

// problem says a thing once, not at every look.
func (s *Supervisor) problem(about string, err error) {
	if s.said[about] != err.Error() {
		s.said[about] = err.Error()
		s.say("problem", "", "", about+": "+err.Error())
	}
}

func (s *Supervisor) say(kind, pool, name, text string) {
	e := Event{Time: s.Now().UTC().Format(time.RFC3339), Kind: kind, Pool: pool, Runner: name, Text: clean(text)}
	if s.Say != nil {
		s.Say(e)
	}
	if dir, err := Dir(); err == nil && !s.Dry {
		if err := keep(filepath.Join(dir, "events.jsonl"), e); err != nil {
			diag.Log().Warn("runners", "event", err)
		}
	}
}

// keep adds one line to a file, which begins anew when it is long. The one before stays.
func keep(file string, e any) error {
	if fi, err := os.Stat(file); err == nil && fi.Size() > eventsLimit {
		if err := os.Rename(file, file+".old"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(e), f.Close())
}

// short cuts a line that a job may have made as long as it liked.
func short(line string) string {
	if r := []rune(line); len(r) > lineLimit {
		return string(r[:lineLimit]) + "…"
	}
	return line
}

// clean takes control characters and whatever looks like a secret out of text from elsewhere.
func clean(text string) string { return (&secrets.Masker{}).String(report.Plain(text)) }

// Log is what a runner printed: from its container, or as kept when it ended.
func Log(ctx context.Context, bin, name string) (string, error) {
	if !runnerRe.MatchString(name) {
		return "", exitcode.New(exitcode.Usage, "%q is not a runner of probaci's", name)
	}
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	if raw, err := os.ReadFile(filepath.Join(dir, name+".log")); err == nil {
		return string(raw), nil
	}
	if text, ok := vmLog(name); ok {
		return text, nil
	}
	if isServer(name) {
		return noLog, nil
	}
	if bin == "" {
		return "", exitcode.New(exitcode.Usage, "there is no log of %s", name)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// Both of its streams: a runner that cannot start says so on the second.
	var out tail
	cmd := exec.CommandContext(ctx, bin, "logs", "--tail", logLimit, name)
	cmd.Stdout, cmd.Stderr = &out, &out
	if cmd.Run() != nil {
		return "", exitcode.New(exitcode.Usage, "there is no log of %s", name)
	}
	return clean(string(out.end())), nil
}

// tail keeps the last logBytes of what is written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	if t.b = append(t.b, p...); len(t.b) > 2*logBytes {
		t.b = append([]byte(nil), t.end()...)
	}
	return len(p), nil
}

func (t *tail) end() []byte { return t.b[max(0, len(t.b)-logBytes):] }

// Events returns the last n events.
func Events(n int) ([]Event, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	out := []Event{}
	for _, name := range []string{"events.jsonl.old", "events.jsonl"} {
		more, err := readEvents(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out[max(0, len(out)-n):], nil
}

func readEvents(file string) ([]Event, error) { return readLines[Event](file) }

func readLines[E any](file string) ([]E, error) {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	var out []E
	lines := bufio.NewReader(f)
	for err == nil {
		var line []byte
		line, err = lines.ReadBytes('\n') // of any length
		var e E
		if json.Unmarshal(line, &e) == nil { // a line cut off by a crash is passed over
			out = append(out, e)
		}
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	return out, nil
}
