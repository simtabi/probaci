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
	poll      = 30 * time.Second
	drainPoll = 3 * time.Second
	// settle is how long a runner may take to appear at GitHub, or an idle one that
	// nothing waits for any more is kept.
	settle      = 2 * time.Minute
	longestWait = 10 * time.Minute
	logLimit    = "20000" // lines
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
// holds, and of GitHub each time, so a supervisor that was killed leaves nothing the next
// one cannot find.
type Supervisor struct {
	Bin    string // the container runtime, or "" where there is none
	VMPal  string // the vmpal command, or ""
	Only   string // one pool, or every one
	Once   bool   // start one runner, wait for it to end, and stop
	Dry    bool   // Clean only says what it would do
	Client func(Connection) (GitHub, error)
	Now    func() time.Time
	Say    func(Event)

	id       string
	clients  map[string]GitHub
	looks    map[string]look      // by connection
	busy     map[string]time.Time // since when, by runner
	quiet    map[string]time.Time // no new runner before, by pool
	failures map[string]int
	said     map[string]string // the last problem, by connection or pool
	images   map[string]bool
	halted   map[string]bool   // stopped by us, so how it ended says nothing
	once     string            // the one runner of Once
	refused  error             // why Once could not start it
	seen     *Status           // what this look saw, for the pages; nil outside Up
	why      map[string]string // the last failure, by pool
}

// look is the last time the waiting jobs of a connection were read.
type look struct {
	jobs [][]string
	next time.Time
}

// machine is one container or clone of ours.
type machine struct {
	name, pool, on string
	alive          bool
	vm             bool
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
	s.clients, s.busy, s.quiet = map[string]GitHub{}, map[string]time.Time{}, map[string]time.Time{}
	s.failures, s.said, s.images = map[string]int{}, map[string]string{}, map[string]bool{}
	s.halted, s.why, s.looks = map[string]bool{}, map[string]string{}, map[string]look{}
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
	for _, p := range pools {
		if err := s.fetch(ctx, p); err != nil {
			return err
		}
	}
	s.seen = &Status{Started: s.Now().UTC().Format(time.RFC3339), PID: os.Getpid(), Only: s.Only}
	defer func() {
		s.seen.Ended = true
		s.publish()
	}()
	s.say("up", "", "", fmt.Sprintf("serving %d pool(s); press Ctrl-C to stop", len(pools)))
	for ctx.Err() == nil {
		// Not ctx: a signal must not cut a registration off half way.
		alive, err := s.step(context.WithoutCancel(ctx), false)
		if err != nil {
			s.problem("probaci", err)
		}
		if s.Once && s.refused != nil {
			return s.refused
		}
		if s.Once && s.once != "" && err == nil && !slices.ContainsFunc(alive, func(m machine) bool { return m.name == s.once }) {
			s.say("down", "", "", "the runner has ended")
			return nil
		}
		wait := poll
		if s.Once && s.once != "" {
			wait = drainPoll
		}
		s.rest(ctx, wait)
	}
	s.say("stopped", "", "", "taking no more jobs; press Ctrl-C again to leave running jobs to the next probaci runners up")
	s.seen.Draining = true
	last, stop := hurry()
	defer stop()
	for {
		alive, err := s.step(context.WithoutCancel(ctx), true)
		if err != nil {
			s.problem("probaci", err)
		} else if len(alive) == 0 {
			s.say("down", "", "", "no runner is left")
			return nil
		}
		if pause(last, drainPoll); last.Err() != nil {
			s.say("down", "", "", fmt.Sprintf("%d runner(s) left running", len(alive)))
			return nil
		}
	}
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
	if err == nil && !s.Dry {
		alive, err = s.step(ctx, true) // what the first look stopped is removed by the second
	}
	return len(alive), err
}

// rest waits for d, or until someone changes the pools.
func (s *Supervisor) rest(ctx context.Context, d time.Duration) {
	file, _ := File()
	changed := func() time.Time {
		fi, err := os.Stat(file)
		if err != nil {
			return time.Time{}
		}
		return fi.ModTime()
	}
	before := changed()
	for end := time.Now().Add(d); ctx.Err() == nil && time.Now().Before(end) && changed().Equal(before); {
		pause(ctx, time.Second)
	}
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
	all, err := s.machines(ctx, setup)
	if err != nil {
		return nil, err
	}
	var alive []machine
	seen := map[string]bool{}
	stage := map[string]string{}
	if s.seen != nil {
		s.seen.Waiting, s.seen.Problems, s.seen.Unread = map[string]int{}, map[string]string{}, map[string]string{}
	}
	for _, c := range setup.Connections {
		seen[c.Name] = true
		here := slices.DeleteFunc(slices.Clone(all), func(m machine) bool { return m.on != c.Name })
		pools := slices.DeleteFunc(slices.Clone(setup.Pools), func(p Pool) bool {
			return p.On != c.Name || p.Backend == "host" || s.Only != "" && p.Name != s.Only
		})
		if len(here) == 0 && len(pools) == 0 {
			continue
		}
		kept, err := s.place(ctx, c, pools, here, drain, stage, len(setup.Connections))
		alive = append(alive, kept...)
		if err != nil {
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
		if !seen[m.on] {
			s.problem(m.name, fmt.Errorf("%s serves %s, which is no longer a connection; connect it again to have the runner removed", m.name, m.on))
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
	}
	return alive, nil
}

// place looks after the runners of one connection, and notes the stage of each.
func (s *Supervisor) place(ctx context.Context, c Connection, pools []Pool, here []machine, drain bool, stage map[string]string, connections int) ([]machine, error) {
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
			if err := s.finish(ctx, g, c, m); err != nil {
				return alive, err
			}
		}
	}
	for _, r := range listed {
		part := runnerRe.FindStringSubmatch(r.Name)
		if part == nil || part[2] != s.id || s.Only != "" && part[1] != s.Only || r.Status != "offline" || r.Busy ||
			slices.ContainsFunc(here, func(m machine) bool { return m.name == r.Name }) {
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

	idle, working := map[string][]machine{}, map[string]int{}
	for _, m := range alive {
		r, known := at[m.name]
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
			i := slices.IndexFunc(pools, func(p Pool) bool { return p.Name == m.pool })
			if i < 0 || s.Dry {
				continue
			}
			if longest, _ := time.ParseDuration(pools[i].Timeout); s.Now().Sub(s.busy[m.name]) > longest {
				s.say("stopped", m.pool, m.name, "its job took longer than "+pools[i].Timeout)
				stage[m.name] = "stopping"
				if err := s.halt(ctx, m); err != nil {
					return alive, err
				}
			}
		case !known && s.Now().Sub(m.started) > settle:
			stage[m.name] = "stopping"
			// Its job is over, or someone removed it at GitHub: it will get no other.
			if !s.Dry {
				if err := s.halt(ctx, m); err != nil {
					return alive, err
				}
			}
			s.say("stopped", m.pool, m.name, "GitHub no longer knows it")
		default:
			idle[m.pool] = append(idle[m.pool], m)
			if stage[m.name] = "starting"; r.Status == "online" {
				stage[m.name] = "idle"
			}
		}
	}
	retire := func(m machine, why string) error {
		if s.Dry {
			s.say("stopped", m.pool, m.name, "would stop it: "+why)
			return nil
		}
		// GitHub decides whether it is still idle, so no job is cut off.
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
		if drain || paused(name) || !slices.ContainsFunc(pools, func(p Pool) bool { return p.Name == name }) && s.Only == "" {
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
		if fresh, err = s.look(ctx, g, c, connections); err != nil {
			return alive, err
		}
	}
	for _, p := range pools {
		if p.Paused {
			continue
		}
		waiting := 0
		if s.Once {
			if s.once != "" {
				continue
			}
			if waiting = 1; len(idle[p.Name]) > 0 { // left by an earlier supervisor
				s.once = idle[p.Name][0].name
			}
		} else {
			for _, job := range s.looks[c.Name].jobs {
				if serves(p.Labels, job) {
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
func (s *Supervisor) look(ctx context.Context, g GitHub, c Connection, connections int) (bool, error) {
	last := s.looks[c.Name]
	if s.Now().Before(last.next) {
		return false, nil
	}
	limit, err := g.Limit(ctx)
	if err != nil {
		return false, err
	}
	jobs, asked, err := g.Queued(ctx, c)
	last.next = time.Time{}
	if wait := Pace(asked, limit, connections); wait > poll {
		last.next = s.Now().Add(wait) // also after a failure, which used requests as well
	}
	if err == nil {
		last.jobs = jobs
	}
	s.looks[c.Name] = last
	return err == nil, err
}

// start registers a runner and starts its container.
func (s *Supervisor) start(ctx context.Context, g GitHub, c Connection, p Pool) (machine, error) {
	// Asked each time: a repository can become public.
	if err := g.Usable(ctx, c); err != nil {
		return machine{}, err
	}
	if err := s.fetch(ctx, p); err != nil {
		return machine{}, err
	}
	name := prefix + p.Name + "-" + s.id + "-" + random(3)
	id, registration, err := g.Register(ctx, c, name, p.Labels)
	if err != nil {
		return machine{}, err
	}
	m := machine{name: name, pool: p.Name, on: c.Name, alive: true, vm: p.Backend == "vm", runner: id, started: s.Now()}
	if err := s.launch(ctx, p, m, registration); err != nil {
		_ = s.remove(ctx, m)
		_, removed := g.Remove(ctx, c, id)
		return machine{}, errors.Join(err, removed)
	}
	s.say("started", p.Name, name, "waiting for a job")
	return m, nil
}

func (s *Supervisor) launch(ctx context.Context, p Pool, m machine, registration string) error {
	if m.vm {
		return s.launchVM(p, m, registration)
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
	_, err = s.docker(ctx, Args(p, m.name, m.on, s.id, m.runner, m.started, f.Name())...)
	return err
}

// Args is the command that starts one runner. Exposed for tests: it is the security
// boundary. The container gets no folder of this computer and no socket.
func Args(p Pool, name, on, id string, number int64, started time.Time, envFile string) []string {
	return []string{
		"run", "-d", "--name", name,
		"--label", "probaci.fleet=" + id, "--label", "probaci.pool=" + p.Name, "--label", "probaci.on=" + on,
		"--label", "probaci.runner=" + strconv.FormatInt(number, 10), "--label", "probaci.started=" + strconv.FormatInt(started.Unix(), 10),
		"--env-file", envFile,
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--pids-limit", "4096",
		"--cpus", strconv.Itoa(p.CPUs), "--memory", p.Memory,
		cmp.Or(p.Image, Image), "/home/runner/run.sh",
	}
}

// fetch makes sure that there is something to start a runner from.
func (s *Supervisor) fetch(ctx context.Context, p Pool) error {
	if p.Backend == "vm" {
		return CheckBase(ctx, s.VMPal, p.Base())
	}
	if s.Bin == "" {
		return exitcode.New(exitcode.Environment, "pool %s needs a container runtime, and none was found; install Docker or Podman", p.Name)
	}
	image := cmp.Or(p.Image, Image)
	if s.images[image] {
		return nil
	}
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
	_, err := s.docker(ctx, "stop", "-t", "30", m.name)
	return err
}

// remove takes an ended runner away.
func (s *Supervisor) remove(ctx context.Context, m machine) error {
	if m.vm {
		return s.removeVM(ctx, m)
	}
	_, err := s.docker(ctx, "rm", "-f", "-v", m.name)
	return err
}

func (s *Supervisor) machines(ctx context.Context, setup *Setup) ([]machine, error) {
	found, err := s.vms()
	if err != nil || s.Bin == "" {
		return found, err
	}
	more, err := s.containers(ctx)
	if err != nil && !slices.ContainsFunc(setup.Pools, func(p Pool) bool { return p.Backend == "container" }) {
		return found, nil // a runtime that nobody needs may be off
	}
	return append(found, more...), err
}

func (s *Supervisor) containers(ctx context.Context) ([]machine, error) {
	ids, err := s.docker(ctx, "ps", "-aq", "--filter", "label=probaci.fleet="+s.id)
	if err != nil || strings.TrimSpace(ids) == "" {
		return nil, err
	}
	const format = `{{.Name}}|{{.State.Status}}|{{.State.ExitCode}}|{{index .Config.Labels "probaci.pool"}}|{{index .Config.Labels "probaci.on"}}|{{index .Config.Labels "probaci.runner"}}|{{index .Config.Labels "probaci.started"}}`
	out, err := s.docker(ctx, append([]string{"inspect", "--format", format}, strings.Fields(ids)...)...)
	if err != nil {
		return nil, err
	}
	var found []machine
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(strings.TrimSpace(l), "|")
		if len(f) != 7 {
			return nil, exitcode.New(exitcode.Environment, "%s describes a container in a form probaci does not know", s.Bin)
		}
		m := machine{name: strings.TrimPrefix(f[0], "/"), pool: f[3], on: f[4]}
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
		found = append(found, m)
	}
	return found, nil
}

// finish keeps the log of an ended runner and removes the rest of it.
func (s *Supervisor) finish(ctx context.Context, g GitHub, c Connection, m machine) error {
	if s.Dry {
		s.say("removed", m.pool, m.name, "would remove what is left of it")
		return nil
	}
	kept, last := "its log could not be kept", ""
	if dir, err := Dir(); err == nil {
		text, err := Log(ctx, s.Bin, m.name)
		if last = lastLine(text); err == nil && store.WriteFileAtomic(filepath.Join(dir, m.name+".log"), []byte(text)) == nil {
			kept = "probaci runners logs " + m.name + " shows its log"
		}
	}
	gone, err := g.Remove(ctx, c, m.runner)
	if err != nil {
		return err
	}
	if !gone {
		kept += "; GitHub still counts a job on it, and will drop it"
	}
	if err := s.remove(ctx, m); err != nil {
		return err
	}
	delete(s.busy, m.name)
	halted := s.halted[m.name]
	delete(s.halted, m.name)
	if m.exit != 0 && !halted {
		s.say("ended", m.pool, m.name, fmt.Sprintf("exit %d; %s", m.exit, kept))
		s.failed(m.pool, errors.New(strings.TrimSuffix(fmt.Sprintf("%s ended with %d: %s", m.name, m.exit, last), ": ")))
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

func keep(file string, e Event) error {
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
	if bin == "" {
		return "", exitcode.New(exitcode.Usage, "there is no log of %s", name)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// Both of its streams: a runner that cannot start says so on the second.
	out, err := exec.CommandContext(ctx, bin, "logs", "--tail", logLimit, name).CombinedOutput()
	if err != nil {
		return "", exitcode.New(exitcode.Usage, "there is no log of %s", name)
	}
	return clean(string(out)), nil
}

// Events returns the last n events.
func Events(n int) ([]Event, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	out := []Event{}
	for _, name := range []string{"events.jsonl.old", "events.jsonl"} {
		f, err := os.Open(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, exitcode.New(exitcode.Environment, "%v", err)
		}
		lines := bufio.NewScanner(f)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var e Event
			if json.Unmarshal(lines.Bytes(), &e) == nil { // a line cut off by a crash is passed over
				out = append(out, e)
			}
		}
		err = errors.Join(lines.Err(), f.Close())
		if err != nil {
			return nil, exitcode.New(exitcode.Environment, "%v", err)
		}
	}
	return out[max(0, len(out)-n):], nil
}
