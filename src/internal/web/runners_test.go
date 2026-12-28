package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const (
	oneConnection = "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\n"
	onePool       = "pools:\n  - {name: fast, on: widgets, backend: container, labels: [self-hosted, linux], min: 0, max: 1, limit: 2, cpus: 1, memory: 2g, timeout: 30m}\n"
	aRunner       = "probaci-fast-0a1b2c3d-4e5f60"
)

func setup(t *testing.T, text string) {
	t.Helper()
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": text})
}

// saw writes down what a supervisor would have.
func saw(t *testing.T, st fleet.Status) {
	t.Helper()
	dir, err := fleet.Dir()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(st)
	testutil.Write(t, dir, map[string]string{"status.json": string(raw)})
}

func running() fleet.Status {
	now := time.Now().UTC().Format(time.RFC3339)
	return fleet.Status{Time: now, Started: now, PID: os.Getpid(), Runners: []fleet.Seen{{Name: aRunner, Pool: "fast", On: "widgets", Stage: "busy", Started: now}}}
}

func managing(t *testing.T) *browser {
	t.Helper()
	s := newServer(t, false, project(t, conf))
	s.opts.ManageRunners = true
	s.handler = s.protect(s.routes())
	return signIn(t, s)
}

func TestEveryStateOfTheRunnersIsDrawn(t *testing.T) {
	testutil.Isolate(t)
	b := signIn(t, newServer(t, false, project(t, conf)))
	shows := func(what, path string, words ...string) {
		t.Helper()
		w := b.get(path)
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, "style=") || strings.Contains(body, "/runners/pools/fast/") {
			t.Errorf("%s: %d, or inline code, or a change is offered", what, w.Code)
		}
		for _, word := range words {
			if !strings.Contains(body, word) {
				t.Errorf("%s: %q is missing", what, word)
			}
		}
	}
	shows("nothing yet", "/runners", "No connection yet", "probaci runners connect github")
	shows("no connection", "/runners/connections", "No connection yet")
	setup(t, oneConnection)
	shows("no pool", "/runners", "No pool yet", "probaci runners pool add")
	setup(t, oneConnection+onePool)
	shows("not running", "/runners", "No runner is started now", "probaci runners up", "not served")
	saw(t, running())
	shows("busy", "/runners", aRunner, "busy", "working", "1 of 1")
	shows("the pool", "/runners/pools/fast", "acme/widgets", "runs-on: [self-hosted, linux]", "probaci runners scale fast", "--manage-runners")
	shows("the runner", "/runners/"+aRunner, "busy", "probaci runners logs "+aRunner)
	st := running()
	st.Time = "2026-01-01T00:00:00Z"
	saw(t, st)
	shows("quiet", "/runners", "Nothing new since")
	st = running()
	st.Draining = true
	saw(t, st)
	shows("draining", "/runners", "draining")
	st = running()
	st.Problems = map[string]string{"fast": "<b>no space\x1b[31m left"}
	saw(t, st)
	shows("failing", "/runners", "failing", "&lt;b&gt;no space")
	st.Unread = map[string]string{"widgets": "the token has expired"}
	saw(t, st)
	shows("token", "/runners", "GitHub not asked", "the token has expired")
	shows("token", "/runners/connections", "the token has expired")
	st = running()
	st.PID = 1 << 30
	saw(t, st)
	shows("killed", "/runners", "Runners may be left", "probaci runners clean")
	setup(t, oneConnection+strings.Replace(onePool, "backend: container", "backend: host", 1))
	shows("cannot", "/runners", "cannot be served")
	setup(t, "nonsense: 1\n")
	shows("unreadable", "/runners", "Your runners cannot be read")
	shows("unreadable", "/runners/connections", "Your connections cannot be read")
	shows("unreadable", "/runners/check", "The workflows cannot be checked")
	for _, path := range []string{"/runners/pools/other", "/runners/probaci-fast-0a1b2c3d-000000", "/runners/..%2f..%2fetc%2fpasswd"} {
		if w := b.get(path); w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestTheLogOfAnEndedRunnerIsShownAsText(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	dir, err := fleet.Dir()
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{aRunner + ".log": "<script>alert(1)</script>\n"})
	b := signIn(t, newServer(t, false, project(t, conf)))
	body := b.get("/runners/" + aRunner).Body.String()
	if !strings.Contains(body, "&lt;script&gt;alert(1)") || strings.Contains(body, "<script>alert") || !strings.Contains(body, "ended") {
		t.Error("the log is missing, or is not text")
	}
}

func TestTheWorkflowCheckIsOnAPage(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	root := project(t, conf)
	b := signIn(t, newServer(t, false, root))
	if body := b.get("/runners/check").Body.String(); !strings.Contains(body, "No workflows") {
		t.Error("no workflow reads as a clean result")
	}
	testutil.Write(t, root, map[string]string{".github/workflows/ci.yml": "on: pull_request\njobs: {a: {runs-on: [self-hosted, linux], timeout-minutes: 5}}\n"})
	if body := b.get("/runners/check").Body.String(); !strings.Contains(body, "1 problem<") || !strings.Contains(body, ".github/workflows/ci.yml:") {
		t.Error("the open job is not shown")
	}
}

func TestChangesNeedTheFlag(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	both := newServer(t, true, project(t, conf))
	both.opts.ManageRunners = true // the command line refuses this; the routes do too
	both.handler = both.protect(both.routes())
	changes := []string{"/runners/new-pool", "/runners/pools/fast/pause", "/runners/pools/fast/resume", "/runners/pools/fast/scale", "/runners/" + aRunner + "/drain", "/runners/" + aRunner + "/remove", "/runners/images", "/runners/images/probaci-base/refresh", "/runners/images/probaci-base/remove"}
	for what, s := range map[string]*Server{"without the flag": newServer(t, false, project(t, conf)), "read-only": newServer(t, true, project(t, conf)), "both": both} {
		b := signIn(t, s)
		for _, path := range changes {
			if w := b.post(path, url.Values{}); w.Code != 404 && w.Code != 405 {
				t.Errorf("%s: %s answers %d", what, path, w.Code)
			}
		}
		if body := b.get("/runners").Body.String(); strings.Contains(body, `action="/runners`) || strings.Contains(body, "/runners/new-pool") {
			t.Errorf("%s: the page offers a change", what)
		}
	}
	b := managing(t)
	for _, path := range changes {
		r := b.form(path, nil)
		r.Header.Set("Origin", "https://example.com")
		if w := b.s.send(r); w.Code != 403 {
			t.Errorf("%s from another site: %d", path, w.Code)
		}
		if w := b.post(path, url.Values{csrfField: {"x"}}); w.Code != 403 {
			t.Errorf("%s without the token: %d", path, w.Code)
		}
	}
}

func pools(t *testing.T) []fleet.Pool {
	t.Helper()
	s, err := fleet.Load()
	if err != nil {
		t.Fatal(err)
	}
	return s.Pools
}

func TestPoolsAreChangedFromThePages(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	b := managing(t)
	post := func(path string, code int, form url.Values) string {
		t.Helper()
		w := b.post(path, form)
		if w.Code != code {
			t.Errorf("%s %v: %d, want %d", path, form, w.Code, code)
		}
		return w.Body.String()
	}
	post("/runners/pools/fast/pause", 303, nil)
	if !pools(t)[0].Paused || !strings.Contains(b.get("/runners").Body.String(), "/runners/pools/fast/resume") {
		t.Error("not paused, or resume is not offered")
	}
	post("/runners/pools/fast/resume", 303, nil)
	post("/runners/pools/fast/scale", 303, url.Values{"min": {"1"}, "max": {"2"}, "was_min": {"0"}, "was_max": {"1"}})
	if p := pools(t)[0]; p.Paused || p.Min != 1 || p.Max != 2 {
		t.Errorf("%+v", p)
	}
	before := pools(t)
	for _, form := range []url.Values{{"min": {"0"}, "max": {"3"}}, {"min": {"x"}, "max": {"1"}}, {"min": {"-1"}, "max": {"1"}}, {"max": {"1"}}} {
		form.Set("was_min", "1")
		form.Set("was_max", "2")
		post("/runners/pools/fast/scale", 400, form)
	}
	post("/runners/pools/other/pause", 400, nil)

	form := url.Values{"name": {"second"}, "on": {"widgets"}, "labels": {"linux, arm"}, "min": {"0"}, "max": {"1"}, "cpus": {"1"}, "memory": {"2"}, "minutes": {"30"}, "backend": {"container"}}
	with := func(name, value string) url.Values {
		f := url.Values{}
		for k, v := range form {
			f[k] = v
		}
		f.Set(name, value)
		return f
	}
	for name, value := range map[string]string{"name": "../x", "on": "elsewhere", "labels": "ubuntu-latest", "max": "0", "cpus": "9999", "memory": "0", "minutes": "0", "backend": "host"} {
		if body := post("/runners/new-pool", 400, with(name, value)); !strings.Contains(body, "The pool was not added") {
			t.Errorf("%s: no reason is shown", name)
		} else if name == "backend" && !strings.Contains(body, "choose a container or a VM") {
			t.Error("jobs directly on this computer are refused only because they cannot be started yet")
		}
	}
	if got := pools(t); len(got) != len(before) || got[0].Max != before[0].Max {
		t.Fatalf("a refused change was kept: %+v", got)
	}
	post("/runners/new-pool", 303, form)
	got := pools(t)
	if len(got) != 2 || got[1].Backend != "container" || got[1].Memory != "2g" || got[1].Timeout != "30m" || !slices.Equal(got[1].Labels, []string{"self-hosted", "linux", "arm"}) {
		t.Fatalf("%+v", got)
	}
	form.Set("name", "third")
	post("/runners/new-pool", 303, with("backend", "vm"))
	if got = pools(t); len(got) != 3 || got[2].Backend != "vm" || !strings.Contains(b.get("/runners/pools/third").Body.String(), "clone of the VM probaci-base") {
		t.Fatalf("%+v", got)
	}
}

// The forms are the whole of what the browser may set. A field that is not in this list
// is refused by every route, so one added to a pool later cannot slip in.
func TestTheBrowserMaySetNothingElse(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	b := managing(t)
	allowed := map[string][]string{
		"/runners/new-pool":          {"backend", "cpus", "labels", "max", "memory", "min", "minutes", "name", "on", "vm"},
		"/runners/pools/fast/pause":  nil,
		"/runners/pools/fast/resume": nil,
		"/runners/pools/fast/scale":  {"max", "min", "was_max", "was_min"},

		"/runners/" + aRunner + "/drain":  nil,
		"/runners/" + aRunner + "/remove": nil,

		"/runners/images":                      {"languages", "name", "system", "with-azure", "with-buildkite", "with-circleci", "with-forgejo", "with-gitea", "with-github", "with-gitlab", "with-woodpecker"},
		"/runners/images/probaci-base/refresh": nil,
		"/runners/images/probaci-base/remove":  nil,
	}
	good := map[string]string{"name": "second", "on": "widgets", "labels": "linux", "min": "0", "max": "1", "was_min": "0", "was_max": "1", "cpus": "1", "memory": "2", "minutes": "30", "backend": "container", "system": "ubuntu-arm64"}
	tried := 0
	for path, fields := range allowed {
		for _, extra := range []string{"image", "backend", "token", "api", "repo", "org", "limit", "paused", "timeout", "system", "vm", "command", "path", "reuse", "min", "max", "name", "on"} {
			if slices.Contains(fields, extra) {
				continue
			}
			form := url.Values{extra: {"1"}}
			for _, f := range fields {
				form.Set(f, good[f])
			}
			tried++
			if w := b.post(path, form); w.Code != 400 {
				t.Errorf("%s takes %s: %d", path, extra, w.Code)
			}
		}
		if len(fields) > 0 {
			form := url.Values{}
			for _, f := range fields {
				form.Set(f, good[f])
			}
			form.Add(fields[0], good[fields[0]])
			if w := b.post(path, form); w.Code != 400 {
				t.Errorf("%s takes %s twice: %d", path, fields[0], w.Code)
			}
		}
	}
	if tried < 50 {
		t.Errorf("only %d fields were tried", tried)
	}
	if p := pools(t); len(p) != 1 || p[0].Paused {
		t.Errorf("something was changed: %+v", p)
	}
	// What the pages send is exactly that list.
	field := regexp.MustCompile(`<(?:input|select)[^>]* name="([^"]+)"`)
	vmpalSays(t, "")
	for page, path := range map[string]string{"/runners/images": "/runners/images", "/runners/new-pool": "/runners/new-pool", "/runners/pools/fast": "/runners/pools/fast/scale"} {
		_, form, _ := strings.Cut(b.get(page).Body.String(), `action="`+path+`"`)
		form, _, _ = strings.Cut(form, "</form>")
		var names []string
		for _, m := range field.FindAllStringSubmatch(form, -1) {
			if m[1] != csrfField {
				names = append(names, m[1])
			}
		}
		slices.Sort(names)
		if names = slices.Compact(names); !slices.Equal(names, allowed[path]) {
			t.Errorf("%s sends %v, not %v", page, names, allowed[path])
		}
	}
}

func TestAChangeOfTheRunnersReachesTheBrowser(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	b := signIn(t, newServer(t, false, project(t, conf)))
	srv := httptest.NewServer(b.s.handler)
	defer srv.Close()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/runners/events", nil)
	r.Host = b.s.ln.Addr().String()
	r.AddCookie(b.cookie)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	stream := bufio.NewReader(resp.Body)
	next := func() string {
		buf := make([]byte, 4096)
		n, _ := stream.Read(buf)
		return string(buf[:n])
	}
	if first := next(); !strings.Contains(first, "watching") {
		t.Fatalf("%q", first)
	}
	saw(t, running())
	if got := next(); !strings.Contains(got, "event: changed") {
		t.Errorf("a new runner: %q", got)
	}
	// Another look that saw the same is no news.
	st := running()
	again, _ := fleet.Last()
	st.Started, st.Runners = again.Started, again.Runners
	st.Time = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	saw(t, st)
	heard := make(chan string, 1)
	go func() { heard <- next() }()
	select {
	case got := <-heard:
		t.Errorf("said without a change: %q", got)
	case <-time.After(2500 * time.Millisecond):
	}
	b.s.cancel() // stopping the server ends the stream
	select {
	case <-heard:
	case <-ctx.Done():
		t.Error("the stream outlives the server")
	}
}

func TestAPoolOnGiteaOrForgejoIsDrawn(t *testing.T) {
	for platform, site := range map[string]string{"gitea": "Gitea", "forgejo": "Forgejo"} {
		testutil.Isolate(t)
		t.Setenv("PBC_TEST_RUNNERS", testutil.Hex(t, 20))
		on := strings.NewReplacer("platform: github", "platform: "+platform, "token:", "api: 'https://127.0.0.1:1/api/v1', token:").Replace(oneConnection)
		setup(t, on+strings.NewReplacer("backend: container", "backend: vm", "self-hosted, ", "").Replace(onePool))
		saw(t, running())
		b := managing(t)
		for path, want := range map[string]string{
			"/runners/pools/fast":        "acme/widgets at " + site,
			"/runners/connections":       site + ": acme/widgets",
			"/runners/connections?ask=1": site + " cannot be reached",
			"/runners/new-pool":          "acme/widgets (" + site + ")",
		} {
			if !strings.Contains(b.get(path).Body.String(), want) {
				t.Errorf("%s: %q is missing", path, want)
			}
		}
	}
}

func TestAPoolOnWoodpeckerIsDrawn(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("PBC_TEST_RUNNERS", testutil.Hex(t, 20))
	on := strings.NewReplacer("platform: github", "platform: woodpecker", "token:", "api: 'https://127.0.0.1:1/api', agent: '127.0.0.1:1', token:").Replace(oneConnection)
	setup(t, on+strings.NewReplacer("backend: container", "backend: vm", "self-hosted, linux", "size=small").Replace(onePool))
	saw(t, running())
	b := managing(t)
	for path, want := range map[string][]string{
		"/runners/pools/fast":        {"acme/widgets at Woodpecker", ".woodpecker", "size: &#34;small&#34;"},
		"/runners/connections":       {"Woodpecker: acme/widgets", "--agent-address"},
		"/runners/connections?ask=1": {"Woodpecker cannot be reached"},
		"/runners/new-pool":          {"acme/widgets (Woodpecker)", "key=value"},
	} {
		for _, w := range want {
			if !strings.Contains(b.get(path).Body.String(), w) {
				t.Errorf("%s: %q is missing", path, w)
			}
		}
	}
}

func TestAPoolOnGitLabIsDrawnAndMade(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("PBC_TEST_RUNNERS", testutil.Hex(t, 20))
	lab := strings.NewReplacer("platform: github", "platform: gitlab", "acme/widgets", "acme/apps/widgets", "token:", "api: 'https://127.0.0.1:1/api/v4', token:").Replace(oneConnection)
	pool := strings.NewReplacer("backend: container", "backend: vm", "self-hosted, ", "").Replace(onePool)
	setup(t, lab+pool)
	st := running()
	st.Unread = map[string]string{"widgets": "the token has expired"}
	saw(t, st)
	b := managing(t)
	for path, want := range map[string][]string{
		"/runners":                   {"GitLab not asked"},
		"/runners/pools/fast":        {"acme/apps/widgets at GitLab", ".gitlab-ci.yml", "tags: [linux]"},
		"/runners/connections":       {"GitLab: acme/apps/widgets"},
		"/runners/connections?ask=1": {"GitLab cannot be reached"},
		"/runners/new-pool":          {"acme/apps/widgets (GitLab)"},
	} {
		body := b.get(path).Body.String()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: %q is missing", path, w)
			}
		}
	}
	form := url.Values{"name": {"more"}, "on": {"widgets"}, "labels": {""}, "min": {"0"}, "max": {"1"}, "cpus": {"1"}, "memory": {"1"}, "minutes": {"60"}, "vm": {""}, "backend": {"container"}}
	if w := b.post("/runners/new-pool", form); w.Code != 400 || !strings.Contains(w.Body.String(), "in VMs only") {
		t.Errorf("a container: %d", w.Code)
	}
	form.Set("backend", "vm")
	if w := b.post("/runners/new-pool", form); w.Code != 303 {
		t.Errorf("a VM: %d %s", w.Code, w.Body.String())
	}
	got, err := fleet.Load()
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := got.Pool("more"); !ok || len(p.Labels) != 0 {
		t.Errorf("%+v %v", p, ok)
	}
}

func TestConnectionsAskOnlyWhenTold(t *testing.T) {
	testutil.Isolate(t)
	secret := testutil.Hex(t, 20)
	t.Setenv("PBC_TEST_RUNNERS", secret)
	setup(t, strings.Replace(oneConnection, "token:", "api: 'https://127.0.0.1:1/api/v3', token:", 1))
	b := signIn(t, newServer(t, false, project(t, conf)))
	quiet, asked := b.get("/runners/connections").Body.String(), b.get("/runners/connections?ask=1").Body.String()
	if !strings.Contains(quiet, "not asked") || !strings.Contains(asked, "status-red") || strings.Contains(asked, "not asked") {
		t.Error("it asks by itself, or does not ask")
	}
	if strings.Contains(quiet+asked, secret) {
		t.Error("the token is on the page")
	}
}

func TestOneRunnerIsEndedFromItsPage(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	b := managing(t)
	path := "/runners/" + aRunner
	saw(t, running())
	dir, err := fleet.Dir()
	if err != nil {
		t.Fatal(err)
	}
	wanted := func() string {
		raw, _ := os.ReadFile(filepath.Join(dir, "ask-"+aRunner))
		return string(raw)
	}
	if body := b.get(path).Body.String(); !strings.Contains(body, path+"/drain") || !strings.Contains(body, path+"/remove") || !strings.Contains(body, "Its job is cut off") {
		t.Error("the buttons are missing, or do not say what they do")
	}
	if w := b.post(path+"/drain", nil); w.Code != 303 || wanted() != "when idle" {
		t.Errorf("%d %q", w.Code, wanted())
	}
	if w := b.post(path+"/remove", nil); w.Code != 303 || wanted() != "at once" {
		t.Errorf("%d %q", w.Code, wanted())
	}
	if w := b.post("/runners/probaci-fast-0a1b2c3d-000000/remove", nil); w.Code != 400 {
		t.Errorf("one that is not there: %d", w.Code)
	}
	idle := running()
	idle.Runners[0].Stage = "idle"
	saw(t, idle)
	if body := b.get(path).Body.String(); !strings.Contains(body, path+"/drain") || strings.Contains(body, path+"/remove") {
		t.Error("an idle runner needs one button")
	}
	ended := running()
	ended.Ended = true
	saw(t, ended)
	if w := b.post(path+"/drain", nil); w.Code != 400 || !strings.Contains(w.Body.String(), "not running") {
		t.Errorf("without a supervisor: %d", w.Code)
	}
}
