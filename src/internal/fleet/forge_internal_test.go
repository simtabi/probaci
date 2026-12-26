//go:build unix

package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// forgeOne is one runner of the fake server's.
type forgeOne struct {
	name           string
	labels         []string
	offline        bool
	job, told      bool // has a job; and the runner has reported on it
	off, ephemeral bool
}

// forgeWorld is a fake Gitea or Forgejo with the private organisation acme and its
// repository acme/widgets.
type forgeWorld struct {
	*world
	kind       string
	token      string // of the last runner it made
	visibility string // of the organisation
	private    bool   // the repository
	writes     bool   // the token may write
	runners    map[int64]*forgeOne
	waiting    [][]string // the labels of each waiting job
	cut        []int64    // runners that were deleted in the middle of a job
	hasty      bool       // a job is given out just before anything is asked about one runner
	few        int        // the most the server puts on a page
}

var forges = []string{"gitea", "forgejo"}

func newForge(t *testing.T, kind, place, pool string) *forgeWorld {
	f := &forgeWorld{world: vmWorld(t, "min: 0, max: 1"), kind: kind, visibility: "private", private: true, writes: true, runners: map[int64]*forgeOne{}, few: 50}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/api/v1"
	file, err := File()
	f.ok(err)
	f.ok(os.WriteFile(file, []byte("connections:\n  - {name: widgets, platform: "+kind+", "+place+", api: 'https://git.example.com/api/v1', token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: vm, cpus: 1, memory: 2g, timeout: 30m, "+pool+"}\n"), 0o600))
	testutil.Write(t, filepath.Join(filepath.Dir(file), "images"), map[string]string{BaseVM + ".json": `{"name":"` + BaseVM + `","processor":"arm64","parts":[{"kind":"runner","id":"` + kind + `","version":"1.0.0"}]}`})

	reply := func(pattern string, answer func(*http.Request) (int, any)) {
		mux.HandleFunc(pattern, func(rw http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			code, v := http.StatusUnauthorized, any(nil)
			if r.Header.Get("Authorization") == "Bearer "+f.world.token {
				if code, v = answer(r); r.Method != http.MethodGet && !f.writes {
					code, v = http.StatusForbidden, nil
				}
			}
			rw.WriteHeader(code)
			if v != nil {
				_ = json.NewEncoder(rw).Encode(v)
			}
		})
	}
	page := func(r *http.Request, all []any) []any {
		n, _ := strconv.Atoi(r.URL.Query().Get("page"))
		return all[min(len(all), (n-1)*f.few):min(len(all), n*f.few)]
	}
	one := func(r *http.Request) (int64, *forgeOne) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		got := f.runners[id]
		if got != nil && f.hasty && r.Method != http.MethodDelete && !got.job {
			got.job, f.waiting = true, nil
		}
		return id, got
	}
	show := func(id int64, o *forgeOne) any {
		state := "idle"
		switch {
		case o.offline:
			state = "offline"
		case o.told:
			state = "active"
		}
		if kind == "forgejo" {
			return map[string]any{"id": id, "name": o.name, "status": state, "labels": o.labels}
		}
		labels := []any{}
		for _, l := range o.labels {
			labels = append(labels, map[string]any{"id": 0, "name": l, "type": "custom"})
		}
		if state != "offline" {
			state = "online"
		}
		return map[string]any{"id": id, "name": o.name, "status": state, "busy": o.told, "disabled": o.off, "labels": labels}
	}
	reply("GET /api/v1/orgs/acme", func(*http.Request) (int, any) { return 200, map[string]any{"visibility": f.visibility} })
	reply("GET /api/v1/repos/acme/widgets", func(*http.Request) (int, any) {
		return 200, map[string]any{"private": f.private, "internal": !f.private && f.visibility == "private"}
	})
	reply("GET /api/v1/orgs/acme/repos", func(r *http.Request) (int, any) {
		return 200, page(r, []any{map[string]any{"full_name": "acme/widgets"}, map[string]any{"full_name": "acme/old", "archived": true}, map[string]any{"full_name": "acme/more"}})
	})
	for _, at := range []string{"/api/v1/orgs/acme/actions", "/api/v1/repos/acme/widgets/actions"} {
		reply("GET "+at+"/runners", func(r *http.Request) (int, any) {
			ids := []int64{}
			for id := range f.runners {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			all := []any{}
			for _, id := range ids {
				all = append(all, show(id, f.runners[id]))
			}
			if kind == "forgejo" {
				return 200, page(r, all)
			}
			return 200, map[string]any{"total_count": len(all), "runners": page(r, all)}
		})
		reply("DELETE "+at+"/runners/{id}", func(r *http.Request) (int, any) {
			id, got := one(r)
			if got == nil {
				return 404, nil
			}
			if got.job { // as both servers do
				f.cut = append(f.cut, id)
			}
			delete(f.runners, id)
			return 204, nil
		})
		if kind == "forgejo" {
			reply("POST "+at+"/runners", func(r *http.Request) (int, any) {
				var in struct {
					Name      string `json:"name"`
					Ephemeral bool   `json:"ephemeral"`
				}
				if json.NewDecoder(r.Body).Decode(&in) != nil {
					return 400, nil
				}
				f.next++
				f.token = testutil.Hex(t, 20)
				f.runners[f.next] = &forgeOne{name: in.Name, ephemeral: in.Ephemeral, offline: true}
				return 201, map[string]any{"id": f.next, "uuid": testutil.Hex(t, 16), "token": f.token}
			})
			reply("GET "+at+"/runners/jobs", func(*http.Request) (int, any) {
				if len(f.waiting) == 0 {
					return 200, json.RawMessage("null") // as Forgejo does
				}
				all := []any{map[string]any{"status": "running", "runs_on": []string{"linux"}}}
				for _, l := range f.waiting {
					all = append(all, map[string]any{"status": "waiting", "runs_on": l})
				}
				return 200, all
			})
			reply("GET "+at+"/runners/{id}", func(r *http.Request) (int, any) {
				id, got := one(r)
				if got == nil {
					return 404, nil
				}
				answer := show(id, got)
				got.told = got.job // it reports soon after
				return 200, answer
			})
			continue
		}
		reply("POST "+at+"/runners/registration-token", func(*http.Request) (int, any) {
			return 200, map[string]any{"token": "key-" + f.world.token}
		})
		reply("PATCH "+at+"/runners/{id}", func(r *http.Request) (int, any) {
			var in struct {
				Disabled bool `json:"disabled"`
			}
			id, got := one(r)
			if got == nil {
				return 404, nil
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || !in.Disabled {
				return 400, nil
			}
			got.off = true
			return 200, show(id, got)
		})
		reply("GET "+at+"/jobs", func(r *http.Request) (int, any) {
			all := []any{}
			switch r.URL.Query().Get("status") {
			case "queued":
				for _, l := range f.waiting {
					all = append(all, map[string]any{"status": "queued", "labels": l})
				}
			case "in_progress":
				for id, o := range f.runners {
					if o.job {
						all = append(all, map[string]any{"status": "in_progress", "labels": o.labels, "runner_id": id})
					}
				}
			default:
				return 400, nil
			}
			return 200, map[string]any{"total_count": len(all), "jobs": page(r, all)}
		})
	}
	reply("POST /api/actions/runner.v1.RunnerService/Register", func(r *http.Request) (int, any) {
		var in struct {
			Name      string   `json:"name"`
			Token     string   `json:"token"`
			Labels    []string `json:"labels"`
			Ephemeral bool     `json:"ephemeral"`
		}
		if kind == "forgejo" || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Token != "key-"+f.world.token {
			return 400, nil
		}
		f.next++
		f.token = testutil.Hex(t, 20)
		f.runners[f.next] = &forgeOne{name: in.Name, labels: in.Labels, ephemeral: in.Ephemeral, offline: true}
		return 200, map[string]any{"runner": map[string]any{"id": strconv.FormatInt(f.next, 10), "uuid": testutil.Hex(t, 16), "token": f.token}} // a number is text there
	})
	return f
}

func (f *forgeWorld) client() Forge {
	return Forge{BaseURL: f.url, Token: f.world.token, Forgejo: f.kind == "forgejo", settle: time.Millisecond}
}

func (f *forgeWorld) openedForge() *Supervisor {
	s := f.openedVM()
	s.Client = func(Connection) (Platform, error) { return f.client(), nil }
	return s
}

// started waits for the clone, and lets its runner be heard of at the server.
func (f *forgeWorld) started(s *Supervisor) (string, int64, *forgeOne) {
	f.t.Helper()
	f.step(s, false)
	f.until("a clone runs", func() bool { return len(f.clones()) == 1 && f.read("given") != "" })
	for id, r := range f.runners {
		r.offline = false
		r.labels = []string{"linux", "arm64"} // Forgejo learns them now
		return f.clones()[0], id, r
	}
	f.t.Fatalf("no runner is registered; said: %v", f.events)
	return "", 0, nil
}

// gone looks until the ended runner is cleared up.
func (f *forgeWorld) gone(s *Supervisor, name string) {
	f.t.Helper()
	f.ends(name, "0")
	file, err := vmPath(name, "exit")
	f.ok(err)
	lock, err := vmPath(name, "lock")
	f.ok(err)
	f.until("the clone ends", func() bool { return exists(file) && !locked(lock) })
	if alive := f.step(s, false); len(alive) != 0 {
		f.t.Errorf("left: %v", alive)
	}
}

func TestAWaitingJobOfAForgeGetsACloneWhichIsClearedUp(t *testing.T) {
	for _, kind := range forges {
		t.Run(kind, func(t *testing.T) {
			f := newForge(t, kind, "org: acme", "labels: [linux, arm64], min: 0, max: 2")
			s := f.openedForge()
			f.waiting = [][]string{{"linux", "gpu"}}
			if kind == "forgejo" {
				f.waiting = append(f.waiting, []string{"Linux"}) // told apart by case there
			}
			if f.step(s, false); len(f.runners) != 0 {
				t.Fatal("a runner was made for jobs it cannot take")
			}
			f.waiting = [][]string{{"linux"}}
			name, id, r := f.started(s)
			if r.name != name || !r.ephemeral {
				t.Errorf("registered as %+v", r)
			}
			given := f.read("given")
			for _, want := range []string{strings.TrimSuffix(f.url, "/api/v1") + `"`, f.token, `["linux:host","arm64:host"]`} {
				if !strings.Contains(given, want) {
					t.Errorf("%q is missing from what the runner starts with", want)
				}
			}
			if argv := f.read("vmpal-argv"); strings.Contains(argv, f.token) || strings.Contains(argv, f.world.token) || !strings.Contains(argv, "runners/"+kind+"/"+kind) {
				t.Error("a secret is in the arguments, or another runner is what starts")
			}
			r.job, r.told, f.waiting = true, true, nil
			if alive := f.step(s, false); len(alive) != 1 || len(f.runners) != 1 {
				t.Fatalf("%v %v", alive, f.runners)
			}
			if jit, err := vmPath(name, "jit"); err != nil || exists(jit) {
				t.Errorf("the registration is still there: %v", err)
			}
			delete(f.runners, id) // the server does that when the job ends
			f.gone(s, name)
			if len(f.cut) != 0 || f.said("problem") != "" {
				t.Errorf("%v %s", f.cut, f.said("problem"))
			}
		})
	}
}

func TestAJobThatAForgeGivesOutAtTheLastMomentIsNotCutOff(t *testing.T) {
	for _, kind := range forges {
		t.Run(kind, func(t *testing.T) {
			f := newForge(t, kind, "org: acme", "labels: [linux, arm64], min: 0, max: 1")
			s := f.openedForge()
			f.waiting = [][]string{{"linux"}}
			name, id, _ := f.started(s)
			f.waiting, f.hasty = nil, true
			if alive := f.step(s, true); len(alive) != 1 || len(f.cut) != 0 || len(f.runners) != 1 || !slices.Contains(f.clones(), name) {
				t.Errorf("%v, cut off: %v", alive, f.cut)
			}
			f.hasty = false
			delete(f.runners, id)
			f.gone(s, name)
		})
	}
}

func TestAForgesIdleRunnerGoesAndOneThatDidNothingIsAFailure(t *testing.T) {
	for _, kind := range forges {
		t.Run(kind, func(t *testing.T) {
			f := newForge(t, kind, "repo: acme/widgets", "labels: [linux, arm64], min: 1, max: 1")
			s := f.openedForge()
			name, _, r := f.started(s)
			f.gone(s, name)
			if !strings.Contains(f.said("problem"), "ended without doing a job") || slices.ContainsFunc(f.events, func(e Event) bool { return e.Kind == "problem" && strings.Contains(e.Text, f.token) }) {
				t.Errorf("%q", f.said("problem"))
			}
			if len(f.runners) != 0 {
				t.Errorf("still registered: %+v", r)
			}
			f.runners[70] = &forgeOne{name: "probaci-fast-" + s.id + "-aaaaaa", offline: true}
			f.runners[71] = &forgeOne{name: "probaci-fast-" + s.id + "-bbbbbb", labels: []string{"linux"}, job: true, told: true}
			f.runners[72] = &forgeOne{name: "office", offline: true}
			f.step(s, true)
			if f.runners[70] != nil || f.runners[71] == nil || f.runners[72] == nil {
				t.Errorf("%v", f.runners)
			}
		})
	}
}

// Forgejo cannot be told to give a runner no more jobs.
func TestAForgejoRunnerStaysWhileAJobWaitsForIt(t *testing.T) {
	f := newForge(t, "forgejo", "org: acme", "labels: [linux], min: 0, max: 1")
	c, ctx := Connection{Platform: "forgejo", Org: "acme"}, context.Background()
	f.runners[7] = &forgeOne{name: "a", labels: []string{"linux"}}
	for _, step := range []struct {
		waits [][]string
		gone  bool
	}{{[][]string{{"linux"}}, false}, {[][]string{{"Linux"}, {"linux", "gpu"}}, true}} {
		f.waiting = step.waits
		if gone, err := f.client().Remove(ctx, c, 7); err != nil || gone != step.gone {
			t.Errorf("%v waits: %v %v", step.waits, gone, err)
		}
	}
	f.runners[8] = &forgeOne{name: "b", labels: []string{"linux"}, offline: true}
	f.waiting = [][]string{{"linux"}}
	if gone, err := f.client().Remove(ctx, c, 8); err != nil || !gone {
		t.Errorf("one that is not heard of any more: %v %v", gone, err)
	}
}

func TestOnlyAPrivatePlaceOfAForgeWithTheRightTokenIsUsed(t *testing.T) {
	for _, kind := range forges {
		t.Run(kind, func(t *testing.T) {
			f, ctx := newForge(t, kind, "org: acme", "labels: [linux], min: 0, max: 1"), context.Background()
			org, repo := Connection{Name: "a", Platform: kind, Org: "acme"}, Connection{Name: "a", Platform: kind, Repo: "acme/widgets"}
			says := func(c Connection, want string) {
				t.Helper()
				if err := f.client().Usable(ctx, c); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
					t.Errorf("%s: %v, wanted %q", c.Place(), err, want)
				}
			}
			says(org, "")
			says(repo, "")
			f.writes = false
			says(org, "write:organization")
			says(repo, "write:repository")
			f.writes, f.private = true, false
			says(repo, "") // only members of the organisation see it
			for _, v := range []string{"public", "limited", ""} {
				f.visibility = v
				says(org, "is not private")
				says(repo, "only a private repository")
			}
			f.private = true
			says(repo, "")
			says(Connection{Platform: kind, Repo: "acme/none"}, "cannot see it")

			f.few = 2 // a server may put fewer on a page than it is asked for
			for i := range 5 {
				f.runners[int64(i+1)] = &forgeOne{name: "r", labels: []string{"linux"}}
				f.waiting = append(f.waiting, []string{"linux", strconv.Itoa(i)})
			}
			list, err := f.client().Runners(ctx, org)
			if err != nil || len(list) != 5 || !slices.Equal(list[4].Labels, []string{"linux"}) || list[4].Status != "online" {
				t.Errorf("%+v %v", list, err)
			}
			jobs, _, err := f.client().Queued(ctx, org)
			if err != nil || len(jobs) != 5 || !slices.Equal(jobs[4], []string{"linux", "4"}) {
				t.Errorf("%v %v", jobs, err)
			}
			if repos, err := f.client().Repos(ctx, org); err != nil || !slices.Equal(repos, []string{"acme/widgets", "acme/more"}) {
				t.Errorf("%v %v", repos, err)
			}
			if gone, err := f.client().Remove(ctx, org, 99); !gone || err != nil {
				t.Errorf("one that is gone: %v %v", gone, err)
			}
			bad := f.client()
			bad.Token = testutil.Hex(t, 21)
			if _, err := bad.Runners(ctx, org); err == nil || !strings.Contains(err.Error(), "not accepted") || strings.Contains(err.Error(), bad.Token) {
				t.Errorf("%v", err)
			}
		})
	}
}

func TestWhatAForgesConnectionAndPoolMayBe(t *testing.T) {
	for _, kind := range forges {
		good := Connection{Name: "a", Platform: kind, Repo: "acme_x/wid.gets", API: "https://git.example.com/sub/api/v1", Token: "env:SOME_NAME"}
		if err := good.check(); err != nil {
			t.Error(err)
		}
		for want, spoil := range map[string]func(*Connection){
			"either a repository":  func(c *Connection) { c.Org = "acme" },
			"not a repository":     func(c *Connection) { c.Repo = "a/b/c" },
			"is not a repository":  func(c *Connection) { c.Repo = "acme/.." },
			"name of an organisat": func(c *Connection) { c.Repo, c.Org = "", "a/b" },
			"where the token is":   func(c *Connection) { c.Token = "gh" },
			"https://HOST/api/v1":  func(c *Connection) { c.API = "" },
			"must be like":         func(c *Connection) { c.API = "http://git.example.com/api/v1" },
		} {
			c := good
			if spoil(&c); c.check() == nil || !strings.Contains(c.check().Error(), want) {
				t.Errorf("%s: %v, wanted %q", kind, c.check(), want)
			}
		}
		for want, p := range map[string]Pool{"in VMs only": {Backend: "container", Labels: []string{"linux"}}, "needs one": {Backend: "vm"}, "": {Backend: "vm", Labels: []string{"ubuntu-latest"}}} {
			if err := p.suits(good); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v, wanted %q", kind, err, want)
			}
		}
	}
}

// What runs in the clone: the runner reads what it starts with, and when it asks for a job
// that is in no file, no argument and no variable.
func TestTheTokenOfAForgesRunnerIsGoneBeforeTheJobBegins(t *testing.T) {
	for kind, script := range map[string]string{"gitea": inCloneGitea, "forgejo": inCloneForgejo} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			program, jit, token := filepath.Join(home, kind), filepath.Join(home, "probaci-jit"), testutil.Hex(t, 20)
			ours := strings.Replace(script, "/opt/probaci/runners/"+kind+"/"+kind, program, 1)
			ours = strings.Replace(ours, "/opt/probaci/runners/github", home, 1)
			ours = strings.ReplaceAll(ours, "/usr/local/bin", home+"/local")
			if ours == script {
				t.Fatal("the runner is somewhere else now")
			}
			sh := "/bin/sh"
			if exists("/bin/dash") { // as in Ubuntu
				sh = "/bin/dash"
			}
			// Tools that the script needs, and no Node.js.
			tools := filepath.Join(home, "tools")
			for _, tool := range []string{"cat", "rm", "mktemp", "mkfifo", "sleep", "env"} {
				at, err := exec.LookPath(tool)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(os.MkdirAll(tools, 0o700), os.Symlink(at, filepath.Join(tools, tool))); err != nil {
					t.Fatal(err)
				}
			}
			testutil.Write(t, home, map[string]string{"externals/node24/bin/node": "#!/bin/sh\necho node of GitHub\n"})
			if err := os.Chmod(filepath.Join(home, "externals/node24/bin/node"), 0o700); err != nil {
				t.Fatal(err)
			}
			run := func() (string, error) {
				t.Helper()
				if err := os.WriteFile(jit, []byte("token: "+token+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				c := exec.CommandContext(ctx, sh, "-c", ours)
				c.Env = []string{"HOME=" + home, "PATH=" + tools}
				c.WaitDelay = time.Second
				out, err := c.CombinedOutput()
				if errors.Is(err, exec.ErrWaitDelay) || ctx.Err() != nil {
					t.Errorf("something of it goes on when the runner has ended: %v", err)
				}
				return string(out), err
			}
			if out, err := run(); err == nil || !strings.Contains(out, "runner in it") || exists(jit) {
				t.Errorf("without a runner: %q %v", out, err)
			}
			started, pipe := `[ "$1 $2" = "daemon --config" ]`, `"$(cat "$3" >/dev/null; echo "${3%config.yaml}runner")"`
			if kind == "forgejo" {
				started, pipe = `[ "$1 $3 $4" = "--config one-job --wait" ]`, `"$2"`
			}
			fake := "#!" + sh + "\n" + started + ` || { echo "started with $*"; exit 1; }
p=` + pipe + `
[ -p "$p" ] || echo "its settings are in a file"
echo "read $(cat "$p")"
i=0; while [ -e "$p" ] && [ $i -lt 100 ]; do sleep 0.05; i=$((i+1)); done
[ ! -e "$p" ] || echo "its settings are still there"
[ "$SHLVL" -le 2 ] || echo "its settings: SHLVL is $SHLVL"
command -v node >/dev/null && node; env; echo "$*"; exit 7
`
			if err := os.WriteFile(program, []byte(fake), 0o700); err != nil {
				t.Fatal(err)
			}
			out, err := run()
			first, rest, _ := strings.Cut(out, "\n")
			if err == nil || !strings.Contains(err.Error(), "7") || !strings.Contains(first, token) || strings.Contains(rest, token) || strings.Contains(out, "its settings") {
				t.Errorf("%v %q", err, out)
			}
			if kind == "forgejo" && !strings.Contains(out, "node of GitHub") { // actions need one, and its runner has none
				t.Errorf("no Node.js: %q", out)
			}
			if err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
					return err
				}
				if !d.Type().IsRegular() {
					t.Errorf("%s is still there", p)
					return nil
				}
				raw, err := os.ReadFile(p)
				if strings.Contains(string(raw), token) {
					t.Errorf("%s holds the token", p)
				}
				return err
			}); err != nil {
				t.Error(err)
			}
		})
	}
	w := inWindowsGitea
	if start, read, gone := strings.Index(w, "Start-Process"), strings.Index(w, ".lock"), strings.Index(w, "Remove-Item -Force -ErrorAction SilentlyContinue $f"); start < 0 || read < start || gone < read {
		t.Error("in Windows the registration is removed too early, or never")
	}
}

func TestTheJobOfAGiteaRunnerIsFoundInItsLog(t *testing.T) {
	const line = `time="2026-12-26T09:11:24-05:00" level=info msg="task started" actions_url="https://github.com" address="https://h" job=%s job_id=1 repository=a/b` + "\n"
	for in, want := range map[string]string{`unit`: "unit", `"unit tests \"a\" (1, 2)"`: `unit tests "a" (1, 2)`} {
		if job, result := JobIn(strings.Replace(line, "%s", in, 1)); job != want || result != "" {
			t.Errorf("%s: %q %q", in, job, result)
		}
	}
	if job, _ := JobIn(`msg="task ended" job=unit job_id=1`); job != "" {
		t.Errorf("%q", job)
	}
}

func TestWorkflowsOfGiteaAndForgejoAreReadToo(t *testing.T) {
	const open = "on: [pull_request]\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps: [{run: make}]\n"
	root := t.TempDir()
	testutil.Write(t, root, map[string]string{".github/workflows/a.yml": open, ".gitea/workflows/b.yaml": open, ".forgejo/workflows/c.yml": open})
	rep, err := CheckWorkflows(root, []Pool{{Labels: []string{"linux"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, f := range rep.Findings {
		got[f.File+" "+f.Kind]++
	}
	if rep.Files != 3 || rep.Jobs != 2 || len(got) != 6 { // ubuntu-latest is a runner of GitHub's at GitHub only
		t.Errorf("%d files, %d jobs: %v", rep.Files, rep.Jobs, got)
	}
	for _, c := range []Connection{{Platform: "gitea"}, {Platform: "forgejo"}} {
		if text := Snippet(Pool{Labels: []string{"linux"}, Timeout: "30m"}, c); !strings.Contains(text, "https://github.com/actions/checkout@") || !strings.Contains(text, Guard) {
			t.Error(text)
		}
	}
}
