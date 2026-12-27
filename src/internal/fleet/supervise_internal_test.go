//go:build unix

package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// fakeRuntime is a container runtime that keeps one file for each container.
const fakeRuntime = `#!/bin/sh
d=$(dirname "$0")
case "$1" in
image) [ ! -f "$d/absent" ] ;;
pull) exec sleep 20 ;;
run)
  printf '%s\n' "$*" >> "$d/argv"
  while [ $# -gt 0 ]; do
    case "$1" in
    --name) name=$2 ;;
    --env-file) env=$2 ;;
    --label) case "$2" in
      probaci.pool=*) pool=${2#*=} ;; probaci.on=*) on=${2#*=} ;; probaci.place=*) place=${2#*=} ;; probaci.limit=*) limit=${2#*=} ;;
      probaci.runner=*) id=${2#*=} ;; probaci.started=*) started=${2#*=} ;; esac ;;
    esac
    shift
  done
  if [ -f "$d/refuse" ]; then echo "no space left on device" >&2; exit 125; fi
  cat "$env" >> "$d/given"
  echo "$pool|$on|$id|$started|$place|$limit" > "$d/c/$name"; echo running > "$d/s/$name"; echo 0 > "$d/x/$name" ;;
ps) [ ! -f "$d/off" ] || { echo "Cannot connect to the Docker daemon" >&2; exit 1; }; ls "$d/c" ;;
inspect)
  shift 3
  for n in "$@"; do echo "/$n|$(cat "$d/s/$n")|$(cat "$d/x/$n")|$(cat "$d/c/$n")"; done ;;
stop) shift 3; echo exited > "$d/s/$1"; echo 143 > "$d/x/$1"; echo "$1" >> "$d/stopped" ;;
rm) shift 3; rm -f "$d/c/$1" "$d/s/$1" "$d/x/$1" ;;
logs) cat "$d/log"; echo "on the second stream" >&2 ;;
esac
`

// world is a fake GitHub with one repository, and the fake runtime.
type world struct {
	t        *testing.T
	dir      string
	url      string
	token    string
	secret   string
	mu       sync.Mutex
	public   bool
	down     bool
	taken    bool       // a job arrives after the list of runners was read
	waiting  [][]string // the labels of each queued job
	listed   []any      // jobs of the same run that are not queued
	runners  map[int64]*Runner
	next     int64
	now      time.Time
	events   []Event
	gone     bool // the run was deleted after the list of runs was read
	limit    int  // requests an hour; 0 is a server without a limit
	unlisted bool // the list of runners is empty for a moment
	looked   int  // how often the waiting jobs were read
}

func newWorld(t *testing.T, pool string) *world {
	testutil.Isolate(t)
	testutil.RequireListen(t)
	w := &world{t: t, dir: t.TempDir(), token: testutil.Hex(t, 20), secret: testutil.Hex(t, 40), runners: map[int64]*Runner{}, next: 100, now: time.Unix(1_800_000_000, 0)}
	for _, d := range []string{"c", "s", "x"} {
		w.ok(os.Mkdir(filepath.Join(w.dir, d), 0o700))
	}
	w.ok(os.WriteFile(filepath.Join(w.dir, "docker"), []byte(fakeRuntime), 0o700))
	w.ok(os.WriteFile(filepath.Join(w.dir, "log"), []byte("hello \x1b[31mred\nAuthorization: Bearer "+w.secret+"\n"), 0o600))
	t.Setenv("PBC_TEST_RUNNERS", w.token)
	file, err := File()
	w.ok(err)
	w.ok(os.MkdirAll(filepath.Dir(file), 0o700))
	w.ok(os.WriteFile(file, []byte("connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: container, labels: [self-hosted, linux], cpus: 1, memory: 2g, timeout: 30m, "+pool+"}\n"), 0o600))

	mux := http.NewServeMux()
	reply := func(pattern string, f func(*http.Request) (int, any)) {
		mux.HandleFunc(pattern, func(rw http.ResponseWriter, r *http.Request) {
			w.mu.Lock()
			defer w.mu.Unlock()
			code, v := http.StatusUnauthorized, any(nil)
			if r.Header.Get("Authorization") == "Bearer "+w.token {
				if code, v = f(r); w.down {
					code = http.StatusBadGateway
				}
			}
			rw.WriteHeader(code)
			if v != nil {
				_ = json.NewEncoder(rw).Encode(v)
			}
		})
	}
	const base = " /repos/acme/widgets"
	reply("GET"+base, func(*http.Request) (int, any) { return 200, map[string]any{"private": !w.public} })
	reply("GET /orgs/acme/actions/runner-groups/1", func(*http.Request) (int, any) {
		return 200, map[string]any{"allows_public_repositories": w.public}
	})
	reply("GET /orgs/acme/repos", func(*http.Request) (int, any) {
		repo := func(name string, private, archived bool) map[string]any {
			return map[string]any{"full_name": name, "private": private, "archived": archived}
		}
		// Asking for the runs of any but widgets is answered with 404 by the server.
		return 200, []any{repo("acme/widgets", true, false), repo("acme/open", false, false), repo("acme/old", true, true), repo("acme/../evil", true, false)}
	})
	reply("GET /rate_limit", func(*http.Request) (int, any) {
		if w.limit == 0 {
			return 404, nil
		}
		return 200, map[string]any{"resources": map[string]any{"core": map[string]any{"limit": w.limit}}}
	})
	for _, base := range []string{base, " /orgs/acme"} {
		reply("GET"+base+"/actions/runners", func(*http.Request) (int, any) {
			list := []any{}
			for _, r := range w.runners {
				if w.unlisted {
					break
				}
				list = append(list, map[string]any{"id": r.ID, "name": r.Name, "status": r.Status, "busy": r.Busy})
			}
			return 200, map[string]any{"total_count": len(list), "runners": list}
		})
		reply("POST"+base+"/actions/runners/generate-jitconfig", func(r *http.Request) (int, any) {
			var in struct {
				Name   string   `json:"name"`
				Labels []string `json:"labels"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !slices.Equal(in.Labels, []string{"self-hosted", "linux"}) {
				return 400, nil
			}
			w.next++
			w.runners[w.next] = &Runner{ID: w.next, Name: in.Name, Status: "offline"}
			return 201, map[string]any{"runner": map[string]any{"id": w.next}, "encoded_jit_config": w.secret}
		})
		reply("DELETE"+base+"/actions/runners/{id}", func(r *http.Request) (int, any) {
			id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if w.runners[id] == nil {
				return 404, nil
			}
			if w.runners[id].Busy || w.taken {
				return 422, nil
			}
			delete(w.runners, id)
			return 204, nil
		})
	}
	reply("GET"+base+"/actions/runs", func(r *http.Request) (int, any) {
		// One run that has begun, whose other jobs still wait.
		w.looked++
		runs := []any{}
		if r.URL.Query().Get("status") == "in_progress" {
			runs = append(runs, map[string]any{"id": 1})
		}
		return 200, map[string]any{"workflow_runs": runs}
	})
	reply("GET"+base+"/actions/runs/1/jobs", func(r *http.Request) (int, any) {
		if w.gone {
			return 404, nil
		}
		jobs := []any{map[string]any{"status": "in_progress", "labels": []string{"linux"}}}
		jobs = append(jobs, w.listed...)
		for _, l := range w.waiting {
			jobs = append(jobs, map[string]any{"status": "queued", "labels": l})
		}
		total, page := len(jobs), 1
		_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
		jobs = jobs[min(total, (page-1)*100):min(total, page*100)]
		return 200, map[string]any{"total_count": total, "jobs": jobs}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	w.url = srv.URL
	return w
}

func (w *world) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

// supervisor is a new one, as after the last was killed.
func (w *world) supervisor() *Supervisor {
	return &Supervisor{
		Bin: filepath.Join(w.dir, "docker"), Now: func() time.Time { return w.now }, Say: func(e Event) { w.events = append(w.events, e) },
		Client: func(c Connection) (Platform, error) {
			token, err := c.Secret()
			return GitHub{BaseURL: w.url, Token: token}, err
		},
	}
}

func (w *world) opened() *Supervisor {
	s := w.supervisor()
	lock, err := s.open(context.Background())
	w.ok(err)
	lock.Release()
	return s
}

func (w *world) step(s *Supervisor, drain bool) []machine {
	w.t.Helper()
	alive, err := s.step(context.Background(), drain)
	w.ok(err)
	return alive
}

func (w *world) containers() []string {
	entries, err := os.ReadDir(filepath.Join(w.dir, "c"))
	w.ok(err)
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (w *world) read(name string) string {
	raw, _ := os.ReadFile(filepath.Join(w.dir, name))
	return string(raw)
}

func (w *world) set(name, state string, exit int) {
	w.ok(os.WriteFile(filepath.Join(w.dir, "s", name), []byte(state), 0o600))
	w.ok(os.WriteFile(filepath.Join(w.dir, "x", name), []byte(strconv.Itoa(exit)), 0o600))
}

func (w *world) said(kind string) string {
	var out []string
	for _, e := range w.events {
		if e.Kind == kind {
			out = append(out, e.Text)
		}
	}
	return strings.Join(out, "\n")
}

func (w *world) runner() *Runner {
	w.t.Helper()
	if len(w.runners) != 1 {
		w.t.Fatalf("%d runners are registered, not 1", len(w.runners))
	}
	for _, r := range w.runners {
		return r
	}
	return nil
}

func TestAWaitingJobGetsARunnerWhichIsClearedUp(t *testing.T) {
	w := newWorld(t, "min: 0, max: 2")
	s := w.opened()
	w.step(s, false)
	w.waiting = [][]string{{"self-hosted", "gpu"}, {"ubuntu-latest"}, {}}
	if w.step(s, false); len(w.containers()) != 0 {
		t.Fatal("a runner was started for jobs it cannot take")
	}
	w.waiting = [][]string{{"self-hosted", "Linux"}}
	w.step(s, false)
	w.step(s, false) // the job still waits while the runner comes up
	if got := w.containers(); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if !strings.Contains(w.read("given"), w.secret) {
		t.Error("the runner did not get its registration")
	}
	if strings.Contains(w.read("argv"), w.secret) || strings.Contains(w.read("argv"), w.token) {
		t.Error("a secret is in the arguments, where every process can read it")
	}

	name := w.containers()[0]
	delete(w.runners, w.runner().ID) // GitHub drops it after its job
	w.waiting = nil
	w.set(name, "exited", 0)
	if alive := w.step(s, false); len(alive) != 0 || len(w.containers()) != 0 {
		t.Errorf("left: %v %v", alive, w.containers())
	}
	text, err := Log(context.Background(), "", name)
	if err != nil || !strings.Contains(text, "hello red") || !strings.Contains(text, "second stream") || strings.Contains(text, w.secret) {
		t.Errorf("the log: %v %q", err, text)
	}
	dir, err := Dir()
	w.ok(err)
	files := 0
	w.ok(filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		raw, err := os.ReadFile(p)
		if strings.Contains(string(raw), w.secret) || strings.Contains(string(raw), w.token) || strings.HasPrefix(d.Name(), "registration-") {
			t.Errorf("%s holds a secret, or is a registration left behind", d.Name())
		}
		return err
	}))
	if files < 3 { // the log, the events and the identity
		t.Errorf("only %d files were read", files)
	}
	if got, err := Events(100); err != nil || len(got) != len(w.events) {
		t.Errorf("%d events were kept of %d: %v", len(got), len(w.events), err)
	}
}

func TestAKilledSupervisorLeavesNothingTheNextOneDoesNotFind(t *testing.T) {
	w := newWorld(t, "min: 1, max: 2")
	first := w.opened()
	w.step(first, false)
	kept := w.containers()[0]
	w.runner().Status = "online"

	// Killed after registering, and after making a container it never started.
	w.runners[7] = &Runner{ID: 7, Name: "probaci-fast-" + first.id + "-aaaaaa", Status: "offline"}
	w.runners[8] = &Runner{ID: 8, Name: "office-mac", Status: "offline"}
	w.runners[9] = &Runner{ID: 9, Name: "probaci-fast-00000000-bbbbbb", Status: "offline"} // of another computer
	half := "probaci-fast-" + first.id + "-cccccc"
	w.ok(os.WriteFile(filepath.Join(w.dir, "c", half), []byte("fast|widgets|10|1800000000||"), 0o600))
	w.set(half, "created", 0)
	dir, err := Dir()
	w.ok(err)
	w.ok(os.WriteFile(filepath.Join(dir, "registration-1"), []byte("x"), 0o600))

	second := w.opened()
	if second.id != first.id {
		t.Fatal("the second supervisor does not know the runners of the first")
	}
	w.step(second, false)
	if got := w.containers(); !slices.Equal(got, []string{kept}) {
		t.Errorf("%v, not only %s", got, kept)
	}
	if w.runners[7] != nil || w.runners[8] == nil || w.runners[9] == nil {
		t.Errorf("removed the wrong runners: %v", w.runners)
	}
	if _, err := os.Stat(filepath.Join(dir, "registration-1")); err == nil {
		t.Error("a registration was left on the disk")
	}
}

func TestAPublicRepositoryGetsNoRunner(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.public = true
	w.step(s, false)
	if len(w.runners) != 0 || len(w.containers()) != 0 || !strings.Contains(w.said("problem"), "public") {
		t.Errorf("%v %v %s", w.runners, w.containers(), w.said("problem"))
	}
}

func TestARunnerGoesWhenItsRepositoryBecomesPublic(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.runner().Status = "online"
	w.step(s, false)
	if len(w.runners) != 1 {
		t.Fatal("a private repository lost its runner")
	}
	w.public = true
	w.step(s, false)
	w.step(s, false)
	if len(w.runners) != 0 || len(w.containers()) != 0 || !strings.Contains(w.said("stopped"), "public") {
		t.Errorf("%v %v %q", w.runners, w.containers(), w.said("stopped"))
	}

	// A job that runs was started by a member; it ends, and no other follows.
	w.public = false
	w.now = w.now.Add(time.Hour)
	w.step(s, false)
	w.runner().Status, w.runner().Busy = "online", true
	w.public = true
	w.step(s, false)
	if len(w.runners) != 1 || len(w.containers()) != 1 {
		t.Errorf("a running job was cut off: %v %v", w.runners, w.containers())
	}
}

func TestAPoolThatFailsWaitsLongerEachTime(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.ok(os.WriteFile(filepath.Join(w.dir, "refuse"), nil, 0o600))
	tries := func() int { return strings.Count(w.read("argv"), "\n") }
	for i, wait := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute} {
		if w.step(s, false); tries() != i+1 {
			t.Fatalf("%d tries, not %d", tries(), i+1)
		}
		if len(w.runners) != 0 {
			t.Error("a runner that did not start stays registered")
		}
		if w.now = w.now.Add(wait - time.Second); len(w.step(s, false)) != 0 || tries() != i+1 {
			t.Errorf("tried again before %s", wait)
		}
		w.now = w.now.Add(2 * time.Second)
	}
	if len(w.runners) != 0 {
		t.Errorf("%d registrations were left", len(w.runners))
	}
	if !strings.Contains(w.said("problem"), "no space left") {
		t.Errorf("the reason is not said: %s", w.said("problem"))
	}
	w.ok(os.Remove(filepath.Join(w.dir, "refuse")))
	w.now = w.now.Add(longestWait)
	if len(w.step(s, false)) != 1 {
		t.Error("the pool never came back")
	}
}

func TestAJobIsStoppedOnlyWhenItTakesTooLong(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.now = w.now.Add(5 * time.Hour) // idle all that time
	w.runner().Status, w.runner().Busy = "online", true
	w.step(s, false)
	w.now = w.now.Add(29 * time.Minute)
	if w.step(s, false); w.read("stopped") != "" {
		t.Fatal("stopped too early")
	}
	w.now = w.now.Add(2 * time.Minute)
	if w.step(s, false); w.read("stopped") == "" {
		t.Fatal("not stopped")
	}
	w.runner().Busy = false
	w.step(s, false)
	if w.said("problem") != "" {
		t.Errorf("stopping it counts as a failure of the pool: %s", w.said("problem"))
	}
}

func TestDrainingWaitsForJobsAndRemovesIdleRunners(t *testing.T) {
	w := newWorld(t, "min: 2, max: 2")
	s := w.opened()
	if len(w.step(s, false)) != 2 {
		t.Fatal("the pool is not full")
	}
	var working *Runner
	for _, r := range w.runners {
		r.Status = "online"
		working = r
	}
	working.Busy = true
	w.step(s, true)
	alive := w.step(s, true)
	if len(alive) != 1 || alive[0].name != working.Name || !slices.Equal(w.containers(), []string{working.Name}) || len(w.runners) != 1 {
		t.Errorf("%v %v", alive, w.containers())
	}
	if n, err := w.supervisor().Clean(context.Background()); err != nil || n != 1 || len(w.containers()) != 1 {
		t.Errorf("clean took a runner with a job: %d %v", n, err)
	}
	working.Busy = false
	dry := w.supervisor()
	dry.Dry = true
	if _, err := dry.Clean(context.Background()); err != nil || len(w.containers()) != 1 || len(w.runners) != 1 {
		t.Errorf("--dry-run removed something: %v", err)
	}
	if n, err := w.supervisor().Clean(context.Background()); err != nil || n != 0 || len(w.containers()) != 0 || len(w.runners) != 0 {
		t.Errorf("%d %v %v", n, err, w.containers())
	}
}

func TestWhileGitHubIsAwayNothingChanges(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.down = true
	w.now = w.now.Add(time.Hour)
	for range 3 {
		if len(w.step(s, false)) != 1 {
			t.Fatal("the runner was forgotten")
		}
	}
	if len(w.containers()) != 1 || w.read("stopped") != "" {
		t.Error("the runner was stopped")
	}
	if strings.Count(w.said("problem"), "502") != 1 {
		t.Errorf("said more or less than once: %s", w.said("problem"))
	}
}

func TestARunnerThatNothingWaitsForIsRemoved(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	w.waiting = [][]string{{"linux"}}
	w.step(s, false)
	w.runner().Status = "online"
	w.waiting = nil // someone cancelled the job
	if w.step(s, false); len(w.runners) != 1 {
		t.Error("removed at once, though a job may be on its way to it")
	}
	w.now = w.now.Add(settle + time.Second)
	w.step(s, false)
	w.step(s, false)
	if len(w.runners) != 0 || len(w.containers()) != 0 {
		t.Errorf("%v %v", w.runners, w.containers())
	}
}

func TestOnceTakesOneJobAndEnds(t *testing.T) {
	w := newWorld(t, "min: 0, max: 2")
	s := w.supervisor()
	s.Once = true
	s.Say = func(e Event) {
		if w.events = append(w.events, e); e.Kind == "started" {
			w.mu.Lock()
			w.runners = map[int64]*Runner{}
			w.mu.Unlock()
			w.set(e.Runner, "exited", 0)
		}
	}
	hurry := func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }
	w.ok(s.Up(context.Background(), hurry))
	if n := strings.Count(w.read("argv"), "\n"); n != 1 || len(w.containers()) != 0 {
		t.Errorf("%d were started; left %v", n, w.containers())
	}
	w.public = true
	refused := w.supervisor()
	refused.Once = true
	if err := refused.Up(context.Background(), hurry); err == nil || !strings.Contains(err.Error(), "public") {
		t.Errorf("a refusal does not end it: %v", err)
	}
}

func TestOnlyOneSupervisorRuns(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	lock, err := w.supervisor().open(context.Background())
	w.ok(err)
	defer lock.Release()
	if _, err := w.supervisor().Clean(context.Background()); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("%v", err)
	}
}

func TestAPoolThatCannotBeStartedIsExplained(t *testing.T) {
	pool := func(backend, on string, least int) Pool {
		return Pool{Name: backend, On: on, Backend: backend, Min: least, Max: 1}
	}
	places := []Connection{{Name: "repo", Repo: "a/b"}, {Name: "org", Org: "a"}}
	for i, c := range []struct {
		pools []Pool
		only  string
		once  bool
		want  string
	}{
		{nil, "", false, "no pool yet"},
		{[]Pool{pool("container", "repo", 0)}, "other", false, "no pool"},
		{[]Pool{pool("host", "repo", 0)}, "", false, "cannot start yet"},
		{[]Pool{pool("vm", "repo", 0)}, "", false, ""},
		{[]Pool{pool("container", "org", 0)}, "", false, ""},
		{[]Pool{pool("container", "org", 1)}, "", false, ""},
		{[]Pool{pool("host", "repo", 0), pool("container", "repo", 0)}, "container", false, ""},
		{[]Pool{pool("container", "repo", 0), pool("container", "repo", 0)}, "", true, "--pool"},
	} {
		s := &Supervisor{Only: c.only, Once: c.once}
		_, err := s.pools(&Setup{Connections: places, Pools: c.pools})
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%d: %v", i, err)
		}
	}
}

func TestARunnerGetsNothingOfThisComputer(t *testing.T) {
	args := Args(Pool{Name: "fast", CPUs: 2, Memory: "4g"}, "n", "on", "a/b", "id", 7, time.Unix(9, 0), "/f")
	line := strings.Join(args, " ")
	for _, want := range []string{"--cap-drop ALL", "--security-opt no-new-privileges", "--pids-limit ", "--cpus 2", "--memory 4g", "--env-file /f", Image} {
		if !strings.Contains(line, want) {
			t.Errorf("%s is missing: %s", want, line)
		}
	}
	for _, bad := range []string{"-v", "--volume", "--mount", "--privileged", "--network", "--pid", "--ipc", "--device", "--cap-add", "-e", "--env"} {
		if slices.ContainsFunc(args, func(a string) bool { return a == bad || strings.HasPrefix(a, bad+"=") }) {
			t.Errorf("%s is there: %s", bad, line)
		}
	}
	if !imageRe.MatchString(Image) {
		t.Error("the image is not named with its checksum")
	}
}

func TestTheLogOfAnythingElseIsRefused(t *testing.T) {
	testutil.Isolate(t)
	for _, name := range []string{"../../etc/passwd", "postgres", "probaci-fast-0a1b2c3d-4e5f60/../x", ""} {
		if _, err := Log(context.Background(), "false", name); err == nil || !strings.Contains(err.Error(), "not a runner") {
			t.Errorf("%q: %v", name, err)
		}
	}
	if _, err := Log(context.Background(), "", fmt.Sprintf("probaci-fast-%s-4e5f60", "0a1b2c3d")); err == nil {
		t.Error("a log that does not exist was found")
	}
}

func TestAJobThatArrivesAtTheLastMomentIsNotCutOff(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.runner().Status = "online" // and idle, as far as the list says
	w.taken = true
	if alive := w.step(s, true); len(alive) != 1 || w.read("stopped") != "" {
		t.Errorf("stopped a runner that had just been given a job: %v", alive)
	}
}

func TestAPausedPoolFinishesItsJobAndTakesNoOther(t *testing.T) {
	w := newWorld(t, "min: 1, max: 2")
	s := w.opened()
	w.step(s, false)
	w.runner().Status, w.runner().Busy = "online", true
	w.waiting = [][]string{{"linux"}}
	pause := func(on bool) {
		w.ok(Update(context.Background(), func(s *Setup) error { return s.Pause("fast", on) }))
	}
	pause(true)
	if w.step(s, false); len(w.containers()) != 1 {
		t.Fatalf("a job was stopped, or another taken: %v", w.containers())
	}
	w.runner().Busy = false
	w.step(s, false) // stops it
	if w.step(s, false); len(w.containers()) != 0 || len(w.runners) != 0 {
		t.Error("an idle runner of a paused pool stays")
	}
	pause(false)
	if w.step(s, false); len(w.containers()) != 1 {
		t.Error("nothing is started after resume")
	}
	pause(true)
	one := w.supervisor()
	one.Once = true
	if err := one.Up(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Errorf("--once with a paused pool: %v", err)
	}
}

func TestWhatTheSupervisorSawCanBeRead(t *testing.T) {
	w := newWorld(t, "min: 0, max: 2")
	if st, err := Last(); err != nil || st.Running() {
		t.Fatalf("before the first start: %+v %v", st, err)
	}
	w.waiting = [][]string{{"linux"}}
	s := w.supervisor()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- s.Up(ctx, func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) })
	}()
	see := func(what string, ok func(Status) bool) Status {
		t.Helper()
		var st Status
		for range 1500 {
			st, _ = Last()
			if ok(st) {
				return st
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s was not written down: %+v", what, st)
		return st
	}
	st := see("the runner", func(st Status) bool { return len(st.Runners) == 1 })
	if !st.Running() || st.Runners[0].Pool != "fast" || st.Runners[0].Stage != "starting" || st.Waiting["fast"] != 1 || !IsRunner(st.Runners[0].Name) {
		t.Errorf("%+v", st)
	}
	if st.Quiet(w.now.Add(time.Minute)) || !st.Quiet(w.now.Add(time.Hour)) {
		t.Error("a supervisor that does not look any more is not noticed, or one that does is")
	}
	w.mu.Lock()
	w.runner().Status, w.runner().Busy = "online", true
	w.mu.Unlock()
	// A change of the pools is seen long before the next look is due.
	w.ok(Update(context.Background(), func(s *Setup) error { return s.Pause("fast", true) }))
	see("busy", func(st Status) bool { return len(st.Runners) == 1 && st.Runners[0].Stage == "busy" })
	stop()
	see("draining", func(st Status) bool { return st.Draining && len(st.Runners) == 1 })
	w.mu.Lock()
	w.runner().Busy = false
	w.mu.Unlock()
	w.ok(<-done)
	if st, _ := Last(); st.Running() || !st.Ended || len(st.Runners) != 0 {
		t.Errorf("after the end: %+v", st)
	}
}

func TestWhyAPoolFailsIsWrittenDownAndForgotten(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	s.seen = &Status{PID: os.Getpid()}
	w.ok(os.WriteFile(filepath.Join(w.dir, "refuse"), nil, 0o600))
	w.step(s, false)
	if st, _ := Last(); !strings.Contains(st.Problems["fast"], "no space left") {
		t.Errorf("%+v", st)
	}
	w.ok(os.Remove(filepath.Join(w.dir, "refuse")))
	w.now = w.now.Add(time.Hour)
	w.step(s, false)
	if st, _ := Last(); len(st.Problems) != 0 {
		t.Errorf("the failure stays after it worked: %+v", st)
	}
	w.down = true
	w.step(s, false)
	if st, _ := Last(); st.Unread["widgets"] == "" || st.Problems["fast"] != "" {
		t.Errorf("%+v", st)
	}
	w.down = false
	w.step(s, false)
	if st, _ := Last(); len(st.Unread) != 0 {
		t.Errorf("%+v", st)
	}
}

// serveOrg makes the connection one of the whole organisation.
func (w *world) serveOrg() {
	file, err := File()
	w.ok(err)
	raw, err := os.ReadFile(file)
	w.ok(err)
	w.ok(os.WriteFile(file, []byte(strings.Replace(string(raw), "repo: acme/widgets", "org: acme", 1)), 0o600))
}

func TestAnOrganisationsWaitingJobGetsARunner(t *testing.T) {
	w := newWorld(t, "min: 0, max: 2")
	w.serveOrg()
	s := w.opened()
	w.step(s, false)
	if got := w.containers(); len(got) != 0 {
		t.Fatalf("nothing waits, but %v was started", got)
	}
	if w.looked != 2 {
		t.Errorf("%d lists of runs were read; the one private repository in use has two", w.looked)
	}
	w.waiting = [][]string{{"self-hosted", "linux"}, {"windows"}}
	w.step(s, false)
	if got := w.containers(); len(got) != 1 {
		t.Fatalf("one job waits for the pool's labels, but %v was started", got)
	}
}

func TestAnOrganisationIsLookedAtLessOftenWhenRequestsAreFew(t *testing.T) {
	w := newWorld(t, "min: 0, max: 2")
	w.serveOrg()
	w.limit = 100 // 4 requests a look, at most 50 an hour: every 288 seconds
	w.waiting = [][]string{{"self-hosted", "linux"}}
	s := w.opened()
	w.step(s, false)
	if len(w.containers()) != 1 || w.looked != 2 {
		t.Fatalf("%v after %d reads", w.containers(), w.looked)
	}
	// The job has begun, and what was read before says that it waits.
	w.mu.Lock()
	w.runner().Status, w.runner().Busy = "online", true
	w.mu.Unlock()
	w.now = w.now.Add(287 * time.Second)
	w.step(s, false)
	if len(w.containers()) != 1 || w.looked != 2 {
		t.Errorf("too soon: %v after %d reads", w.containers(), w.looked)
	}
	w.now = w.now.Add(time.Second)
	w.step(s, false)
	if len(w.containers()) != 2 || w.looked != 4 {
		t.Errorf("a second job waits: %v after %d reads", w.containers(), w.looked)
	}
}

func TestThePaceStaysUnderHalfTheLimit(t *testing.T) {
	for _, c := range []struct {
		asked, limit, connections int
		want                      time.Duration
	}{{3, 5000, 1, poll}, {91, 5000, 1, 131040 * time.Millisecond}, {91, 5000, 2, 262080 * time.Millisecond}, {91, 0, 1, poll}} {
		if got := Pace(c.asked, c.limit, c.connections); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
