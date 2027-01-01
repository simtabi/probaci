//go:build unix

package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// labRunner is one of the fake GitLab's.
type labRunner struct {
	name, tags, status string
	job                string // the state of its job, or ""
	paused             bool
	untagged, locked   bool
}

// lab is a fake GitLab with the group acme/apps and two projects in it.
type lab struct {
	*world
	token      string // of the last runner it made
	visibility string
	scopes     []string
	runners    map[int64]*labRunner
	pending    map[string][][]string // the tags of each waiting job, by project
	cut        []int64               // runners that were deleted in the middle of a job
	hasty      bool                  // a job arrives just before a runner is paused
}

// newLab is a world whose pool is on GitLab and runs jobs in clones of a VM.
func newLab(t *testing.T, place, pool string) *lab {
	l := &lab{world: vmWorld(t, "min: 0, max: 1"), visibility: "private", scopes: []string{"api"}, runners: map[int64]*labRunner{}, pending: map[string][][]string{}}
	file, err := File()
	l.ok(err)
	l.ok(os.WriteFile(file, []byte("connections:\n  - {name: widgets, platform: gitlab, "+place+", token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: vm, cpus: 1, memory: 2g, timeout: 30m, "+pool+"}\n"), 0o600))
	testutil.Write(t, filepath.Join(filepath.Dir(file), "images"), map[string]string{BaseVM + ".json": `{"name":"` + BaseVM + `","processor":"arm64","parts":[{"kind":"runner","id":"gitlab","version":"1.0.0"}]}`})

	mux := http.NewServeMux()
	reply := func(pattern string, f func(*http.Request) (int, any)) {
		mux.HandleFunc(pattern, func(rw http.ResponseWriter, r *http.Request) {
			l.mu.Lock()
			defer l.mu.Unlock()
			code, v := http.StatusUnauthorized, any(nil)
			if r.Header.Get("Authorization") == "Bearer "+l.world.token {
				if code, v = f(r); l.down {
					code = http.StatusBadGateway
				}
			}
			rw.WriteHeader(code)
			if v != nil {
				_ = json.NewEncoder(rw).Encode(v)
			}
		})
	}
	// The path is one part of the address, so a mistake in its escaping is not found here.
	there := func(kind, path string) bool {
		return kind == "groups" && path == "acme/apps" || kind == "projects" && (path == "acme/apps/one" || path == "acme/apps/two")
	}
	for _, kind := range []string{"groups", "projects"} {
		reply("GET /api/v4/"+kind+"/{path}", func(r *http.Request) (int, any) {
			if !there(kind, r.PathValue("path")) {
				return 404, nil
			}
			return 200, map[string]any{"id": 5, "visibility": l.visibility}
		})
		reply("GET /api/v4/"+kind+"/{path}/runners", func(r *http.Request) (int, any) {
			if !there(kind, r.PathValue("path")) || r.URL.Query().Get("type") != strings.TrimSuffix(kind, "s")+"_type" {
				return 400, nil
			}
			list := []any{}
			for id, one := range l.runners {
				state := "idle"
				if one.job == "running" {
					state = "active"
				}
				list = append(list, map[string]any{"id": id, "description": one.name, "status": one.status, "online": one.status == "online", "paused": one.paused, "job_execution_status": state})
			}
			return 200, list
		})
	}
	reply("GET /api/v4/groups/{path}/projects", func(r *http.Request) (int, any) {
		if r.URL.Query().Get("include_subgroups") != "true" || r.URL.Query().Get("archived") != "false" {
			return 400, nil
		}
		return 200, []any{map[string]any{"path_with_namespace": "acme/apps/one"}, map[string]any{"path_with_namespace": "acme/apps/no-ci"}, map[string]any{"path_with_namespace": "acme/apps/two"}, map[string]any{"path_with_namespace": "../evil"}}
	})
	reply("GET /api/v4/projects/{path}/jobs", func(r *http.Request) (int, any) {
		if r.URL.Query().Get("scope[]") != "pending" {
			return 400, nil
		}
		if !there("projects", r.PathValue("path")) {
			return 403, nil
		}
		jobs, page := []any{}, 1
		for _, tags := range l.pending[r.PathValue("path")] {
			jobs = append(jobs, map[string]any{"tag_list": tags})
		}
		_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
		return 200, jobs[min(len(jobs), (page-1)*100):min(len(jobs), page*100)]
	})
	reply("GET /api/v4/personal_access_tokens/self", func(*http.Request) (int, any) { return 200, map[string]any{"scopes": l.scopes} })
	reply("POST /api/v4/user/runners", func(r *http.Request) (int, any) {
		var in struct {
			Type        string `json:"runner_type"`
			Project     int    `json:"project_id"`
			Group       int    `json:"group_id"`
			Description string `json:"description"`
			Tags        string `json:"tag_list"`
			Untagged    bool   `json:"run_untagged"`
			Locked      bool   `json:"locked"`
		}
		read := r.Header.Get("Content-Type") == "application/json" && json.NewDecoder(r.Body).Decode(&in) == nil
		mine := in.Type == "project_type" && in.Project == 5 && in.Group == 0 || in.Type == "group_type" && in.Group == 5 && in.Project == 0
		if !read || !mine {
			return 400, nil
		}
		l.next++
		l.token = "glrt-" + testutil.Hex(t, 12)
		l.runners[l.next] = &labRunner{name: in.Description, tags: in.Tags, status: "never_contacted", untagged: in.Untagged, locked: in.Locked}
		return 201, map[string]any{"id": l.next, "token": l.token}
	})
	one := func(r *http.Request) (int64, *labRunner) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		return id, l.runners[id]
	}
	reply("PUT /api/v4/runners/{id}", func(r *http.Request) (int, any) {
		var in struct {
			Paused bool `json:"paused"`
		}
		_, got := one(r)
		if got == nil {
			return 404, nil
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || !in.Paused {
			return 400, nil
		}
		if l.hasty {
			got.job = "running"
		}
		got.paused = true
		return 200, map[string]any{}
	})
	reply("GET /api/v4/runners/{id}/jobs", func(r *http.Request) (int, any) {
		_, got := one(r)
		if got == nil {
			return 404, nil
		}
		if got.job == "" {
			return 200, []any{}
		}
		return 200, []any{map[string]any{"status": got.job, "queued_duration": 41.6}}
	})
	reply("DELETE /api/v4/runners/{id}", func(r *http.Request) (int, any) {
		id, got := one(r)
		if got == nil {
			return 404, nil
		}
		if got.job == "running" { // as GitLab does
			l.cut = append(l.cut, id)
		}
		delete(l.runners, id)
		return 204, nil
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	l.url = srv.URL + "/api/v4"
	return l
}

func (l *lab) client() GitLab { return GitLab{BaseURL: l.url, Token: l.world.token} }

func (l *lab) openedLab() *Supervisor {
	s := l.openedVM()
	s.Client = func(Connection) (Platform, error) { return l.client(), nil }
	return s
}

func (l *lab) only() (int64, *labRunner) {
	l.t.Helper()
	if len(l.runners) != 1 {
		l.t.Fatalf("%d runners are registered, not 1; said: %v", len(l.runners), l.events)
	}
	for id, r := range l.runners {
		return id, r
	}
	return 0, nil
}

func (l *lab) started(s *Supervisor) (string, *labRunner) {
	l.t.Helper()
	l.step(s, false)
	l.until("a clone runs", func() bool { return len(l.clones()) == 1 && l.read("given") != "" })
	_, r := l.only()
	return l.clones()[0], r
}

// gone looks until the ended runner is cleared up.
func (l *lab) gone(s *Supervisor, name string) {
	l.t.Helper()
	l.ends(name, "0")
	file, err := vmPath(name, "exit")
	l.ok(err)
	lock, err := vmPath(name, "lock")
	l.ok(err)
	l.until("the clone ends", func() bool { return exists(file) && !locked(lock) })
	if alive := l.step(s, false); len(alive) != 0 {
		l.t.Errorf("left: %v", alive)
	}
}

func TestAWaitingGitLabJobGetsACloneWhichIsClearedUp(t *testing.T) {
	l := newLab(t, "repo: acme/apps/one", "labels: [linux, arm64], min: 0, max: 2")
	s := l.openedLab()
	l.pending["acme/apps/one"] = [][]string{{"linux", "gpu"}, {"Linux"}, {}} // tags are told apart by case
	if l.step(s, false); len(l.runners) != 0 {
		t.Fatal("a runner was made for jobs it cannot take")
	}
	l.pending["acme/apps/one"] = [][]string{{"linux"}}
	name, r := l.started(s)
	if r.tags != "linux,arm64" || r.untagged || !r.locked || r.name != name {
		t.Errorf("registered as %+v", r)
	}
	given := l.read("given")
	for _, want := range []string{"[[runners]]", `name = "probaci"`, `url = "` + strings.TrimSuffix(l.url, "/api/v4") + `"`, `token = "` + l.token + `"`, `executor = "shell"`} {
		if !strings.Contains(given, want) {
			t.Errorf("%q is missing from the settings: %s", want, given)
		}
	}
	if argv := l.read("vmpal-argv"); strings.Contains(argv, l.token) || strings.Contains(argv, l.world.token) || !strings.Contains(argv, "run-single") {
		t.Error("a secret is in the arguments, or GitLab's runner is not what starts")
	}
	r.status, r.job, l.pending = "online", "running", map[string][][]string{}
	if alive := l.step(s, false); len(alive) != 1 || len(l.runners) != 1 {
		t.Fatalf("%v %v", alive, l.runners)
	}
	if jit, err := vmPath(name, "jit"); err != nil || exists(jit) {
		t.Errorf("the registration is still there: %v", err)
	}
	r.job = "success" // and it stays listed
	l.gone(s, name)
	if len(l.runners) != 0 || len(l.cut) != 0 || l.said("problem") != "" {
		t.Errorf("%v %v %s", l.runners, l.cut, l.said("problem"))
	}
	if jobs, err := Jobs(); err != nil || len(jobs) != 1 || jobs[0].Waited == nil || *jobs[0].Waited != 42 {
		t.Errorf("how long the job was pending is not kept: %+v %v", jobs, err)
	}
	dir, err := Dir()
	l.ok(err)
	files := 0
	l.ok(filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		if raw, err := os.ReadFile(p); err != nil || strings.Contains(string(raw), l.token) {
			t.Errorf("%s holds the runner's token: %v", d.Name(), err)
		}
		return nil
	}))
	if files < 3 {
		t.Errorf("only %d files were read", files)
	}
}

func TestAQuickGitLabJobIsNotAFailureAndNoJobIs(t *testing.T) {
	for job, want := range map[string]string{"failed": "", "": "ended without doing a job"} {
		l := newLab(t, "repo: acme/apps/one", "labels: [linux], min: 0, max: 1")
		s := l.openedLab()
		l.pending["acme/apps/one"] = [][]string{{"linux"}}
		name, r := l.started(s)
		r.status, r.job, l.pending = "online", job, map[string][][]string{} // no look saw it busy
		l.gone(s, name)
		if got := l.said("problem"); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%q: %q", job, got)
		}
		if len(l.runners) != 0 {
			t.Errorf("%q: it is still registered", job)
		}
	}
}

func TestAGitLabJobThatArrivesAtTheLastMomentIsNotCutOff(t *testing.T) {
	l := newLab(t, "repo: acme/apps/one", "labels: [linux], min: 0, max: 1")
	s := l.openedLab()
	l.pending["acme/apps/one"] = [][]string{{"linux"}}
	name, r := l.started(s)
	r.status, l.hasty, l.pending = "online", true, map[string][][]string{}
	if alive := l.step(s, true); len(alive) != 1 || len(l.cut) != 0 || len(l.runners) != 1 || !slices.Contains(l.clones(), name) {
		t.Errorf("%v, cut off: %v", alive, l.cut)
	}
	r.job, l.hasty = "success", false
	l.gone(s, name)
	if len(l.runners) != 0 {
		t.Error("it is still registered")
	}
}

func TestWhatIsLeftAtGitLabIsRemoved(t *testing.T) {
	l := newLab(t, "repo: acme/apps/one", "labels: [linux], min: 0, max: 1")
	s := l.openedLab()
	name := func(id, end string) string { return "probaci-fast-" + id + "-" + end }
	l.runners[1] = &labRunner{name: name(s.id, "aaaaaa"), status: "online"} // GitLab says so for two hours
	l.runners[2] = &labRunner{name: name(s.id, "bbbbbb"), status: "online", job: "running"}
	l.runners[3] = &labRunner{name: name("00000000", "cccccc"), status: "offline"} // of another computer
	l.runners[4] = &labRunner{name: "office", status: "offline"}
	l.step(s, false)
	if l.runners[1] != nil || l.runners[2] == nil || l.runners[3] == nil || l.runners[4] == nil {
		t.Errorf("%v", l.runners)
	}
}

func TestARunnerThatWasLeftPausedIsReplaced(t *testing.T) {
	l := newLab(t, "repo: acme/apps/one", "labels: [linux], min: 1, max: 1")
	s := l.openedLab()
	name, r := l.started(s)
	r.status, r.paused = "online", true
	l.step(s, false)
	l.until("the clone goes", func() bool { return !slices.Contains(l.clones(), name) })
	if !strings.Contains(l.said("stopped"), "paused at GitLab") || len(l.runners) != 0 {
		t.Errorf("%s %v", l.said("stopped"), l.runners)
	}
}

func TestAGroupsPoolWithoutLabelsTakesJobsWithoutTags(t *testing.T) {
	l := newLab(t, "org: acme/apps", "min: 0, max: 1")
	s := l.openedLab()
	l.pending["acme/apps/one"] = [][]string{{"linux"}}
	if l.step(s, false); len(l.runners) != 0 {
		t.Fatal("a runner was made for a job with a tag")
	}
	l.pending["acme/apps/two"] = [][]string{{}}
	name, r := l.started(s)
	if r.tags != "" || !r.untagged {
		t.Errorf("registered as %+v", r)
	}
	r.job = "success"
	l.pending = map[string][][]string{}
	l.gone(s, name)
}

func TestOnlyAPrivateGitLabPlaceWithTheRightTokenIsUsed(t *testing.T) {
	l := newLab(t, "org: acme/apps", "min: 0, max: 1")
	ctx := context.Background()
	group, project := Connection{Name: "a", Platform: "gitlab", Org: "acme/apps"}, Connection{Name: "a", Platform: "gitlab", Repo: "acme/apps/one"}
	says := func(c Connection, want string) {
		t.Helper()
		if err := l.client().Usable(ctx, c); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, wanted %q", c.Place(), err, want)
		}
	}
	says(group, "")
	says(project, "")
	says(Connection{Platform: "gitlab", Repo: "acme/none"}, "cannot see it")
	l.scopes = []string{"read_api", "create_runner"}
	says(project, "lacks the scope manage_runner")
	l.scopes = append(l.scopes, "manage_runner")
	says(project, "")
	for _, v := range []string{"public", "internal", ""} {
		l.visibility = v
		says(group, "only a private group")
		says(project, "only a private project")
	}
	l.visibility = "private"
	many := make([][]string, 101)
	for i := range many {
		many[i] = []string{"linux"}
	}
	l.pending = map[string][][]string{"acme/apps/one": many, "acme/apps/two": {{"arm64"}}}
	q, err := l.client().Queued(ctx, group)
	if err != nil || len(q.Jobs) != 102 || q.Asked != 5 { // the list, two pages, one refused, one page
		t.Errorf("%d jobs, %d requests, %v", len(q.Jobs), q.Asked, err)
	}
	if gone, err := l.client().Remove(ctx, group, 99); !gone || err != nil {
		t.Errorf("one that is gone: %v %v", gone, err)
	}
	l.world.token = testutil.Hex(t, 20)
	bad := l.client()
	bad.Token = testutil.Hex(t, 21)
	if _, err := bad.Runners(ctx, group); err == nil || !strings.Contains(err.Error(), "not accepted") || strings.Contains(err.Error(), bad.Token) {
		t.Errorf("%v", err)
	}
}

func TestAnImageNeedsTheRunnerOfItsPlatform(t *testing.T) {
	l := newLab(t, "repo: acme/apps/one", "min: 0, max: 1")
	bin := filepath.Join(l.dir, "vmpal")
	if err := CheckBase(context.Background(), bin, BaseVM, "gitlab"); err != nil {
		t.Error(err)
	}
	if err := CheckBase(context.Background(), bin, BaseVM, "github"); err == nil || !strings.Contains(err.Error(), "GitHub's runner is not in") {
		t.Errorf("%v", err)
	}
	// A VM that probaci never readied is not cloned for any service, GitHub included.
	for _, platform := range []string{"gitlab", "github"} {
		if err := CheckBase(context.Background(), bin, "bare", platform); err == nil || !strings.Contains(err.Error(), `vm prepare "bare"`) {
			t.Errorf("%s: %v", platform, err)
		}
	}
}

// What runs in the clone: the runner reads its settings, and when it asks for a job they
// are in no file, no argument and no variable.
func TestGitLabsTokenIsGoneBeforeTheJobBegins(t *testing.T) {
	home := t.TempDir()
	program, jit, token := filepath.Join(home, "gitlab"), filepath.Join(home, "probaci-jit"), testutil.Hex(t, 20)
	script := strings.Replace(inCloneGitLab, "/opt/probaci/runners/gitlab/gitlab", program, 1)
	if script == inCloneGitLab {
		t.Fatal("the runner is somewhere else now")
	}
	// Ubuntu's own, which fails where nobody is signed in at the screen, and with it each job.
	if err := os.WriteFile(filepath.Join(home, ".bash_logout"), []byte("if [ \"$SHLVL\" = 1 ]; then\n    [ -x /bin/sh ] && false\nfi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh := "/bin/sh"
	if exists("/bin/dash") { // as in Ubuntu: a sh that is bash counts in SHLVL too, which hides the failure
		sh = "/bin/dash"
	}
	run := func() (string, error) {
		t.Helper()
		if err := os.WriteFile(jit, []byte("token = \""+token+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, sh, "-c", script)
		c.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		c.WaitDelay = time.Second
		out, err := c.CombinedOutput()
		if errors.Is(err, exec.ErrWaitDelay) || ctx.Err() != nil {
			t.Errorf("something of it goes on when the runner has ended: %v", err)
		}
		return string(out), err
	}
	if out, err := run(); err == nil || !strings.Contains(out, "no GitLab runner") || exists(jit) {
		t.Errorf("without a runner: %q %v", out, err)
	}
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil { // it ends before it reads
		t.Fatal(err)
	}
	if out, err := run(); err != nil {
		t.Errorf("%q %v", out, err)
	}
	pipes, err := filepath.Glob(filepath.Join(home, "probaci-*", "config.toml"))
	if err != nil || len(pipes) != 1 {
		t.Fatalf("%v %v", pipes, err)
	}
	if _, err := os.ReadFile(pipes[0]); err != nil { // so that what writes to it ends
		t.Error(err)
	}
	fake := "#!" + sh + `
[ "$1 $2 $4 $5 $6 $7" = "run-single --config --runner probaci --max-builds 1" ] || { echo "started with $*"; exit 1; }
[ -p "$3" ] || echo "its settings are in a file"
echo "read $(cat "$3")"
i=0; while [ -e "$3" ] && [ $i -lt 100 ]; do sleep 0.05; i=$((i+1)); done
[ ! -e "$3" ] || echo "its settings are still there"
echo "set -e; exit 0" | bash --login || echo "its settings: the shell of a job fails"
env; echo "$*"; pwd; exit 7
`
	if err := os.WriteFile(program, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := run()
	first, rest, _ := strings.Cut(out, "\n")
	if err == nil || !strings.Contains(err.Error(), "7") || !strings.Contains(first, token) || strings.Contains(rest, token) || strings.Contains(out, "its settings") {
		t.Errorf("%v %q", err, out)
	}
	left := 0
	if err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		left++
		if !d.Type().IsRegular() {
			t.Errorf("%s is still there", p) // reading it would wait for ever
			return nil
		}
		raw, err := os.ReadFile(p)
		if strings.Contains(string(raw), token) {
			t.Errorf("%s holds the token", p)
		}
		return err
	}); err != nil || left != 2 {
		t.Errorf("%d files, %v", left, err)
	}
	w := inWindowsGitLab
	if start, read, gone := strings.Index(w, "Start-Process"), strings.Index(w, ".runner_system_id"), strings.Index(w, "Remove-Item -Force $c"); start < 0 || read < start || gone < read {
		t.Error("in Windows the settings are removed too early, or never")
	}
}

func TestTheJobOfAGitLabRunnerIsFoundInItsLog(t *testing.T) {
	const got = "Checking for jobs... received   correlation_id=1 job=7 job_name=unit tests: [1, 2] job_url=http://h/g/a/-/jobs/7 repo_url=x\n"
	for log, want := range map[string][2]string{
		got: {"unit tests: [1, 2]", ""},
		got + "Job succeeded    duration_s=0.4 job=7\n":                       {"unit tests: [1, 2]", "Succeeded"},
		got + "WARNING: Job failed: exit status 3    duration_s=0.4 job=7\n":  {"unit tests: [1, 2]", "Failed"},
		"Checking for jobs... failed   correlation_id=1\nJob succeeded job=7": {"", ""},
	} {
		if job, result := JobIn(log); job != want[0] || result != want[1] {
			t.Errorf("%q: %q %q", log, job, result)
		}
	}
}
