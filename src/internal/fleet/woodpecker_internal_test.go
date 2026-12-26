//go:build unix

package fleet

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"io/fs"
	"maps"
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

// woodWorld is a fake Woodpecker with the organisation acme, number 5, and its private
// repositories. The agents are there as the server keeps them.
type woodWorld struct {
	*world
	token   string // of the last agent it made
	admin   bool
	paused  bool
	public  string // the repository that is not private
	agents  map[int64]*woodAgent
	working map[int64]bool
	pending []map[string]string
	cut     []int64 // agents that were removed though they had work
	hasty   bool    // work is given out until an agent is turned off
}

func newWood(t *testing.T, place, pool string) *woodWorld {
	f := &woodWorld{world: vmWorld(t, "min: 0, max: 1"), admin: true, agents: map[int64]*woodAgent{}, working: map[int64]bool{}}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/api"
	file, err := File()
	f.ok(err)
	f.ok(os.WriteFile(file, []byte("connections:\n  - {name: widgets, platform: woodpecker, "+place+", api: 'https://ci.example.com/api', agent: 'grpc.example.com:443', token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: vm, cpus: 1, memory: 2g, timeout: 30m, "+pool+"}\n"), 0o600))
	testutil.Write(t, filepath.Join(filepath.Dir(file), "images"), map[string]string{BaseVM + ".json": `{"name":"` + BaseVM + `","processor":"arm64","parts":[{"kind":"runner","id":"woodpecker","version":"1.0.0"}]}`})

	reply := func(pattern string, needsAdmin bool, answer func(*http.Request) (int, any)) {
		mux.HandleFunc(pattern, func(rw http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			code, v := http.StatusUnauthorized, any(nil)
			switch {
			case r.Header.Get("Authorization") != "Bearer "+f.world.token:
			case needsAdmin && !f.admin:
				code = http.StatusForbidden
			default:
				code, v = answer(r)
			}
			rw.WriteHeader(code)
			if v != nil {
				_ = json.NewEncoder(rw).Encode(v)
			}
		})
	}
	page := func(r *http.Request, all []any) []any {
		n, _ := strconv.Atoi(r.URL.Query().Get("page"))
		return all[min(len(all), (n-1)*2):min(len(all), n*2)] // fewer than are asked for
	}
	repo := func(name string, org int64, active bool) any {
		return map[string]any{"id": 1, "full_name": name, "org_id": org, "private": f.public != name, "active": active}
	}
	reply("GET /api/repos/lookup/acme/widgets", false, func(*http.Request) (int, any) { return 200, repo("Acme/Widgets", 5, true) })
	reply("GET /api/orgs/lookup/acme", false, func(*http.Request) (int, any) { return 200, map[string]any{"id": 5} })
	reply("GET /api/repos", true, func(r *http.Request) (int, any) {
		return 200, page(r, []any{repo("Acme/Widgets", 5, true), repo("other/open", 6, true), repo("Acme/more", 5, true), repo("Acme/off", 5, false)})
	})
	reply("GET /api/queue/info", true, func(*http.Request) (int, any) {
		pending, running := []any{}, []any{}
		for _, l := range f.pending {
			pending = append(pending, map[string]any{"labels": l})
		}
		for id := range f.working {
			running = append(running, map[string]any{"labels": map[string]string{}, "agent_id": id})
		}
		return 200, map[string]any{"pending": pending, "running": running, "paused": f.paused}
	})
	reply("GET /api/orgs/5/agents", false, func(r *http.Request) (int, any) {
		all := []any{}
		for _, id := range slices.Sorted(maps.Keys(f.agents)) {
			all = append(all, f.agents[id])
		}
		return 200, page(r, all)
	})
	reply("POST /api/orgs/5/agents", false, func(r *http.Request) (int, any) {
		a := &woodAgent{}
		if json.NewDecoder(r.Body).Decode(a) != nil {
			return 400, nil
		}
		f.next++
		a.ID, f.agents[f.next] = f.next, a
		f.token = base32.StdEncoding.EncodeToString([]byte(testutil.Hex(t, 16)))
		return 200, map[string]any{"id": a.ID, "token": f.token}
	})
	one := func(answer func(*http.Request, *woodAgent) (int, any)) func(*http.Request) (int, any) {
		return func(r *http.Request) (int, any) {
			id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
			a := f.agents[id]
			if a == nil {
				return 404, nil
			}
			if f.hasty && !a.Off {
				f.working[id], f.pending = true, nil
			}
			return answer(r, a)
		}
	}
	reply("GET /api/agents/{id}", true, one(func(_ *http.Request, a *woodAgent) (int, any) { return 200, a }))
	reply("PATCH /api/agents/{id}", true, one(func(r *http.Request, a *woodAgent) (int, any) {
		var in woodAgent
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			return 400, nil
		}
		a.Name, a.Filters, a.Off = in.Name, in.Filters, in.Off // all three, as the server does
		return 200, a
	}))
	reply("DELETE /api/agents/{id}", true, one(func(_ *http.Request, a *woodAgent) (int, any) {
		if f.working[a.ID] {
			return 409, nil
		}
		if !a.Off { // work could have come in between
			f.cut = append(f.cut, a.ID)
		}
		delete(f.agents, a.ID)
		return 204, nil
	}))
	return f
}

func (f *woodWorld) client() Woodpecker { return Woodpecker{BaseURL: f.url, Token: f.world.token} }

func (f *woodWorld) openedWood() *Supervisor {
	s := f.openedVM()
	s.Client = func(Connection) (Platform, error) { return f.client(), nil }
	return s
}

// asks is a workflow of a repository, with the labels that the server adds.
func asks(repo, org string, labels ...string) map[string]string {
	out := map[string]string{"repo": repo, "org-id": org, "woodpecker-ci.org/branch": "main", "empty": ""}
	for _, l := range labels {
		k, v, _ := strings.Cut(l, "=")
		out[k] = v
	}
	return out
}

func (f *woodWorld) started(s *Supervisor) (string, *woodAgent) {
	f.t.Helper()
	f.step(s, false)
	f.until("a clone runs", func() bool { return len(f.clones()) == 1 && f.read("given") != "" })
	for _, a := range f.agents {
		a.Heard = time.Now().Unix()
		return f.clones()[0], a
	}
	f.t.Fatalf("no agent is registered; said: %v", f.events)
	return "", nil
}

func (f *woodWorld) gone(s *Supervisor, name string) {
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

func TestAWaitingWorkflowOfWoodpeckerGetsACloneWhichIsClearedUp(t *testing.T) {
	f := newWood(t, "repo: acme/widgets", "labels: [size=small, os=ubuntu], min: 0, max: 2")
	s := f.openedWood()
	f.pending = []map[string]string{
		asks("Acme/Widgets", "5", "size=large"), asks("Acme/Widgets", "5", "size=Small"), asks("Acme/Widgets", "5", "platform=linux/amd64"),
		asks("Acme/Widgets", "5", "backend=local"), asks("Acme/Widgets", "5", "hostname=office"), asks("Acme/more", "5"), asks("Acme/Widgets", "6"),
	}
	if f.step(s, false); len(f.agents) != 0 {
		t.Fatal("an agent was made for workflows it cannot take")
	}
	f.pending = []map[string]string{asks("Acme/Widgets", "5", "size=small", "platform=linux/arm64", "backend=docker")}
	name, a := f.started(s)
	if a.Name != name || !maps.Equal(a.Filters, map[string]string{"repo": "Acme/Widgets"}) {
		t.Errorf("registered as %+v", a)
	}
	if given, want := f.read("given"), strings.Join([]string{f.token, "grpc.example.com:443", name, "size=small,os=ubuntu"}, "\n"); !strings.Contains(given, want) {
		t.Error("the agent does not start with its token, the address, its name and its labels")
	}
	if argv := f.read("vmpal-argv"); strings.Contains(argv, f.token) || strings.Contains(argv, f.world.token) || !strings.Contains(argv, "runners/woodpecker/woodpecker-agent") {
		t.Error("a secret is in the arguments, or another runner is what starts")
	}
	f.working[a.ID], f.pending = true, nil
	if alive := f.step(s, false); len(alive) != 1 || len(f.agents) != 1 || s.busy[name].IsZero() {
		t.Fatalf("%v %v", alive, f.agents)
	}
	if jit, err := vmPath(name, "jit"); err != nil || exists(jit) {
		t.Errorf("the registration is still there: %v", err)
	}
	delete(f.working, a.ID)
	a.Worked = time.Now().Unix()
	if f.gone(s, name); len(f.agents) != 0 || len(f.cut) != 0 || f.said("problem") != "" { // the server keeps it until then
		t.Errorf("%v %v %s", f.agents, f.cut, f.said("problem"))
	}
}

func TestAWorkflowThatWoodpeckerGivesOutAtTheLastMomentIsNotCutOff(t *testing.T) {
	f := newWood(t, "org: acme", "min: 0, max: 1")
	s := f.openedWood()
	f.pending = []map[string]string{asks("Acme/more", "5")} // without labels it is for every agent
	name, a := f.started(s)
	if len(a.Filters) != 0 {
		t.Errorf("an agent for the organisation has filters: %v", a.Filters)
	}
	f.pending, f.hasty = nil, true
	if alive := f.step(s, true); len(alive) != 1 || len(f.cut) != 0 || len(f.agents) != 1 || !slices.Contains(f.clones(), name) {
		t.Errorf("%v, cut off: %v", alive, f.cut)
	}
	f.hasty = false
	delete(f.working, a.ID)
	f.gone(s, name)
}

func TestWoodpeckersIdleAgentGoesAndOneThatDidNothingIsAFailure(t *testing.T) {
	f := newWood(t, "repo: acme/widgets", "min: 1, max: 1")
	s := f.openedWood()
	name, _ := f.started(s)
	f.gone(s, name)
	if !strings.Contains(f.said("problem"), "ended without doing a job") || strings.Contains(f.said("problem"), f.token) {
		t.Errorf("%q", f.said("problem"))
	}
	if len(f.agents) != 0 {
		t.Errorf("still registered: %v", f.agents)
	}
	f.agents[70] = &woodAgent{ID: 70, Name: "probaci-fast-" + s.id + "-aaaaaa"}
	f.agents[71] = &woodAgent{ID: 71, Name: "probaci-fast-" + s.id + "-bbbbbb"}
	f.agents[72] = &woodAgent{ID: 72, Name: "office", Filters: map[string]string{"repo": "Acme/more"}}
	f.working[71] = true
	f.step(s, true)
	if f.agents[70] != nil || f.agents[71] == nil || f.agents[72] == nil || f.agents[72].Off {
		t.Errorf("%v", f.agents)
	}
}

func TestOnlyAPrivatePlaceOfWoodpeckerWithTheRightTokenIsUsed(t *testing.T) {
	f, ctx := newWood(t, "org: acme", "min: 0, max: 1"), context.Background()
	org, repo := Connection{Name: "a", Platform: "woodpecker", Org: "acme"}, Connection{Name: "a", Platform: "woodpecker", Repo: "acme/widgets"}
	says := func(c Connection, want string) {
		t.Helper()
		if err := f.client().Usable(ctx, c); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, wanted %q", c.Place(), err, want)
		}
	}
	says(org, "")
	says(repo, "")
	for _, name := range []string{"other/open", "Acme/off"} { // of someone else, and one that runs nothing
		f.public = name
		says(org, "")
	}
	f.public = "Acme/more"
	says(org, "Acme/more is not private")
	says(repo, "")
	f.public = "Acme/Widgets"
	says(repo, "only a private repository")
	f.public, f.admin = "", false
	says(org, "admin of the server")
	says(repo, "admin of the server")
	f.admin = true
	says(Connection{Platform: "woodpecker", Repo: "acme/none"}, "cannot see it")

	for i := range int64(5) {
		f.agents[i+1] = &woodAgent{ID: i + 1, Name: "r", Heard: time.Now().Unix(), Labels: map[string]string{"b": "2", "a": "1"}}
	}
	f.agents[2].Heard = time.Now().Add(-time.Hour).Unix()
	f.working[3] = true
	list, err := f.client().Runners(ctx, org)
	if err != nil || len(list) != 5 || !slices.Equal(list[4].Labels, []string{"a=1", "b=2"}) || list[4].Status != "online" || list[1].Status != "offline" || !list[2].Busy || list[4].Busy {
		t.Errorf("%+v %v", list, err)
	}
	f.pending = []map[string]string{asks("Acme/more", "5", "b=2", "a=1"), asks("x/y", "6")}
	if jobs, _, err := f.client().Queued(ctx, org); err != nil || len(jobs) != 1 || !slices.Equal(jobs[0], []string{"a=1", "b=2"}) {
		t.Errorf("%v %v", jobs, err)
	}
	f.paused = true
	if jobs, _, err := f.client().Queued(ctx, org); err != nil || len(jobs) != 0 {
		t.Errorf("a queue that is paused: %v %v", jobs, err)
	}
	if repos, err := f.client().Repos(ctx, org); err != nil || !slices.Equal(repos, []string{"Acme/Widgets", "Acme/more"}) {
		t.Errorf("%v %v", repos, err)
	}
	f.agents[3].Filters = map[string]string{"repo": "Acme/more"} // it works, so it stays, and for that repository only
	if gone, err := f.client().Remove(ctx, org, 3); gone || err != nil || !f.agents[3].Off || f.agents[3].Name != "r" || f.agents[3].Filters["repo"] != "Acme/more" {
		t.Errorf("one that works: %v %v %+v", gone, err, f.agents[3])
	}
	if gone, err := f.client().Remove(ctx, org, 99); !gone || err != nil {
		t.Errorf("one that is gone: %v %v", gone, err)
	}
	bad := f.client()
	bad.Token = testutil.Hex(t, 21)
	if _, err := bad.Runners(ctx, org); err == nil || !strings.Contains(err.Error(), "not accepted") || strings.Contains(err.Error(), bad.Token) {
		t.Errorf("%v", err)
	}
}

func TestWhatAWoodpeckerConnectionAndPoolMayBe(t *testing.T) {
	good := Connection{Name: "a", Platform: "woodpecker", Repo: "acme/widgets", API: "https://ci.example.com/api", Agent: "grpc.example.com:443", Token: "env:SOME_NAME"}
	if err := good.check(); err != nil {
		t.Error(err)
	}
	for want, spoil := range map[string]func(*Connection){
		"either a repository":  func(c *Connection) { c.Org = "acme" },
		"not a repository":     func(c *Connection) { c.Repo = "acme" },
		"name of an organisat": func(c *Connection) { c.Repo, c.Org = "", "../a" },
		"where the token is":   func(c *Connection) { c.Token = "gh" },
		"https://HOST/api":     func(c *Connection) { c.API = "http://ci.example.com/api" },
		"must be like https":   func(c *Connection) { c.API = "https://ci.example.com" },
		"HOST:PORT":            func(c *Connection) { c.Agent = "" },
		"like HOST:PORT":       func(c *Connection) { c.Agent = "https://grpc.example.com" },
		"must be like HOST":    func(c *Connection) { c.Agent = "a:1\nb" },
	} {
		c := good
		if spoil(&c); c.check() == nil || !strings.Contains(c.check().Error(), want) {
			t.Errorf("%v, wanted %q", c.check(), want)
		}
	}
	for want, p := range map[string]Pool{
		"in VMs only": {Backend: "container"}, "like KEY=VALUE": {Backend: "vm", Labels: []string{"linux"}}, "itself says its platform": {Backend: "vm", Labels: []string{"platform=linux/arm64"}}, "": {Backend: "vm", Labels: []string{"size=small"}},
	} {
		if err := p.suits(good); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%v, wanted %q", err, want)
		}
	}
	if err := (Pool{Backend: "vm", Labels: []string{"a=b"}}).suits(Connection{Platform: "github"}); err == nil || !strings.Contains(err.Error(), "equals sign") {
		t.Errorf("%v", err)
	}
}

func TestWoodpeckersJobsDoNotGoToWindows(t *testing.T) {
	newWood(t, "org: acme", "min: 0, max: 1")
	bin := filepath.Join(t.TempDir(), "vmpal")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho '{\"id\":\"X\",\"guest\":\"windows\",\"state\":\"stopped\"}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CheckBase(context.Background(), bin, "some-windows", "woodpecker"); err == nil || !strings.Contains(err.Error(), "Woodpecker's jobs yet") {
		t.Errorf("%v", err)
	}
}

// What runs in the clone: the agent reads its token, and after that it is in no file, no
// argument and no variable.
func TestTheTokenOfWoodpeckersAgentIsGoneBeforeTheJobBegins(t *testing.T) {
	for system, backend := range map[string]string{"Linux": "docker", "Darwin": "local"} {
		home, token := t.TempDir(), base32.StdEncoding.EncodeToString([]byte(testutil.Hex(t, 16)))
		program, jit := filepath.Join(home, "agent"), filepath.Join(home, "probaci-jit")
		ours := strings.Replace(inCloneWoodpecker, "/opt/probaci/runners/woodpecker/woodpecker-agent", program, 1)
		if ours == inCloneWoodpecker {
			t.Fatal("the agent is somewhere else now")
		}
		testutil.Write(t, home, map[string]string{"tools/uname": "#!/bin/sh\necho " + system + "\n"})
		if err := os.Chmod(filepath.Join(home, "tools/uname"), 0o700); err != nil {
			t.Fatal(err)
		}
		run := func() (string, error) {
			t.Helper()
			if err := os.WriteFile(jit, []byte(token+"\ngrpc.example.com:443\nprobaci-x\nsize=small,a=b"), 0o600); err != nil { // no line end, as in the real one
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			c := exec.CommandContext(ctx, "/bin/sh", "-c", ours)
			c.Env = []string{"HOME=" + home, "PATH=" + home + "/tools:/usr/bin:/bin"}
			c.WaitDelay = time.Second
			out, err := c.CombinedOutput()
			return string(out), err
		}
		if out, err := run(); err == nil || !strings.Contains(out, "no Woodpecker agent in it") || exists(jit) {
			t.Errorf("without an agent: %q %v", out, err)
		}
		const fake = `#!/bin/sh
p="$WOODPECKER_AGENT_SECRET_FILE"; [ -p "$p" ] || echo "its token is in a file"
echo "read $(cat "$p")"
i=0; while [ -e "$p" ] && [ $i -lt 100 ]; do sleep 0.05; i=$((i+1)); done
[ ! -e "$p" ] || echo "its token is still there"
env; echo "arguments: $*"; exit 7
`
		if err := os.WriteFile(program, []byte(fake), 0o700); err != nil {
			t.Fatal(err)
		}
		out, err := run()
		first, rest, _ := strings.Cut(out, "\n")
		if err == nil || !strings.Contains(err.Error(), "7") || first != "read "+token || strings.Contains(rest, token) || strings.Contains(out, "its token") {
			t.Errorf("%v %q", err, out)
		}
		for _, want := range []string{
			"SERVER=grpc.example.com:443", "HOSTNAME=probaci-x", "AGENT_LABELS=size=small,a=b", "GRPC_SECURE=true", "GRPC_SKIP_VERIFY=false",
			"BACKEND=" + backend, "AGENT_SINGLE_WORKFLOW=true", "AGENT_CONFIG_FILE=", "HEALTHCHECK=false",
		} {
			if !strings.Contains(rest, "\nWOODPECKER_"+want+"\n") {
				t.Errorf("%s: WOODPECKER_%s is not set", system, want)
			}
		}
		if err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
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
	}
}

func TestTheWorkflowOfWoodpeckersAgentIsFoundInItsLog(t *testing.T) {
	const log = `{"level":"debug","repo":"acme/widgets","pipeline":"12","workflow_id":"3","time":"2026-12-26T10:00:00Z","caller":"x.go:1","message":"received execution"}
not json {"message":"received execution","repo":"no"}
{"level":"debug","repo":"acme/widgets","pipeline":"12","image":"alpine","exit_code":0,"exited":false,"message":"update step status"}
{"level":"debug","repo":"acme/widgets","pipeline":"12","image":"alpine",%S"exited":true,"message":"update step status"}
{"level":"debug","repo":"acme/widgets","pipeline":"12","error":"%E","canceled":%C,"time":"2026-12-26T10:01:30Z","message":"workflow finished"}
`
	for in, want := range map[[3]string]string{
		{"", "false", `"exit_code":0,`}: "Succeeded", {"no such network", "false", `"exit_code":0,`}: "Failed", {"", "true", `"exit_code":137,`}: "Canceled",
		{"", "false", `"exit_code":3,`}: "Failed", {"", "false", `"error":"no image","exit_code":0,`}: "Failed", // as the real agent writes them
	} {
		text := strings.NewReplacer("%E", in[0], "%C", in[1], "%S", in[2]).Replace(log)
		if job, result := JobIn(text); job != "acme/widgets #12" || result != want {
			t.Errorf("%v: %q %q", in, job, result)
		}
		if took := stampIn(jobEndedRe, text).Sub(stampIn(jobBeganRe, text)); took != 90*time.Second {
			t.Errorf("it took %s", took)
		}
	}
	if job, result := JobIn(`{"message":"polling new workflow"}`); job != "" || result != "" {
		t.Errorf("%q %q", job, result)
	}
}
