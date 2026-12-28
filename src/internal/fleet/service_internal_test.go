//go:build unix

package fleet

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// serviceWorld is a stand-in for a CI service whose agents register themselves. The forms
// of its answers are those of the service's own documentation; no account was used.
type serviceWorld struct {
	*world
	c       Connection
	agents  []map[string]any // as the service lists them
	waiting []any            // what waits, in the service's own form
	place   map[string]any   // the pipeline or project
	late    func()           // happens while an agent is being told to stop
	did     []string         // the requests that change something
	refuse  int              // answers everything with this status
	made    map[string]any   // the last thing that was made
	secret  string           // what it was given
	running int
}

func newService(t *testing.T, platform, org, pool string) *serviceWorld {
	f := &serviceWorld{world: vmWorld(t, "min: 0, max: 1"), secret: testutil.Hex(t, 20)}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	f.c = Connection{Name: "widgets", Platform: platform, Org: org, API: "https://ci.example.com", Token: "env:PBC_TEST_RUNNERS"}
	runner := ""
	if platform == "circleci" {
		f.c.Runner = "env:PBC_TEST_CLASS"
		runner = ", runner_token: 'env:PBC_TEST_CLASS'"
	}
	file, err := File()
	f.ok(err)
	f.ok(os.WriteFile(file, []byte("connections:\n  - {name: widgets, platform: "+platform+", org: '"+org+"', api: 'https://ci.example.com', token: 'env:PBC_TEST_RUNNERS'"+runner+"}\npools:\n  - {name: fast, on: widgets, backend: vm, cpus: 1, memory: 2g, timeout: 30m, "+pool+"}\n"), 0o600))
	testutil.Write(t, filepath.Join(filepath.Dir(file), "images"), map[string]string{BaseVM + ".json": `{"name":"` + BaseVM + `","processor":"arm64","parts":[{"kind":"runner","id":"` + platform + `","version":"1.0.0"}]}`})

	want := map[string]string{"buildkite": "Bearer " + f.token, "azure": basic("", f.token), "circleci": basic(f.token, "")}[platform]
	reply := func(pattern string, answer func(*http.Request) (int, any)) {
		mux.HandleFunc(pattern, func(rw http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			code, v := f.refuse, any(nil)
			switch {
			case r.Header.Get("Authorization") != want:
				code = http.StatusUnauthorized
			case code == 0:
				if r.Method != http.MethodGet {
					f.did = append(f.did, r.Method+" "+r.URL.Path)
				}
				code, v = answer(r)
			}
			rw.WriteHeader(code)
			if v != nil {
				_ = json.NewEncoder(rw).Encode(v)
			}
		})
	}
	list := func(v ...any) func(*http.Request) (int, any) {
		return func(*http.Request) (int, any) { return 200, v }
	}
	at := func(r *http.Request) map[string]any {
		for _, a := range f.agents {
			if num, _ := a["id"].(int); r.PathValue("id") == a["id"] || num != 0 && r.PathValue("id") == itoa(num) {
				return a
			}
		}
		return nil
	}
	switch platform {
	case "buildkite":
		f.place = map[string]any{"slug": "shop", "cluster_id": "c-1", "visibility": "private", "provider": map[string]any{"settings": map[string]any{"build_pull_request_forks": false}}}
		const base = "/organizations/acme"
		reply("GET "+base+"/clusters", list(map[string]any{"id": "c-0", "name": "Other"}, map[string]any{"id": "c-1", "name": "Main cluster", "default_queue_id": "q-1"}))
		reply("GET "+base+"/clusters/c-1/queues", list(map[string]any{"id": "q-1", "key": "usual"}, map[string]any{"id": "q-2", "key": "linux"}))
		reply("GET "+base+"/clusters/c-1/queues/q-1", func(*http.Request) (int, any) { return 200, map[string]any{"id": "q-1", "key": "usual"} })
		reply("GET "+base+"/pipelines", func(*http.Request) (int, any) {
			return 200, []any{f.place, map[string]any{"slug": "open", "cluster_id": "c-0", "visibility": "public"}}
		})
		reply("GET "+base+"/agents", func(*http.Request) (int, any) { return 200, f.agents })
		reply("GET "+base+"/builds", func(*http.Request) (int, any) { return 200, []any{map[string]any{"jobs": f.waiting}} })
		reply("GET "+base+"/clusters/c-1/tokens", func(*http.Request) (int, any) {
			if f.made == nil {
				return 200, []any{}
			}
			return 200, []any{map[string]any{"id": "t-0", "description": "office"}, map[string]any{"id": "t-1", "description": f.made["description"]}}
		})
		reply("POST "+base+"/clusters/c-1/tokens", func(r *http.Request) (int, any) {
			f.made = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&f.made)
			return 201, map[string]any{"id": "t-1", "token": f.secret}
		})
		reply("DELETE "+base+"/clusters/c-1/tokens/{id}", func(*http.Request) (int, any) { return 204, nil })
		reply("PUT "+base+"/agents/{id}/stop", func(r *http.Request) (int, any) {
			var in struct {
				Force *bool `json:"force"`
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Force == nil || *in.Force { // it is true if it is not said
				t.Error("a running job would be cancelled")
			}
			f.happens()
			return 204, nil
		})
		reply("GET "+base+"/agents/{id}", func(r *http.Request) (int, any) { return 200, at(r) })
	case "azure":
		f.place = map[string]any{"id": "p-1", "name": "Shop", "visibility": "private"}
		values := func(v any) map[string]any { return map[string]any{"count": 1, "value": v} }
		const base = "/acme/_apis/distributedtask/pools"
		reply("GET "+base, func(*http.Request) (int, any) {
			return 200, values([]any{map[string]any{"id": 9, "name": "Azure Pipelines", "isHosted": true}, map[string]any{"id": 7, "name": "The Office"}})
		})
		reply("GET /acme/_apis/projects", func(*http.Request) (int, any) { return 200, values([]any{f.place}) })
		reply("GET /acme/p-1/_apis/build/definitions", func(r *http.Request) (int, any) {
			if r.URL.Query().Get("includeAllProperties") != "true" {
				return 200, values([]any{map[string]any{"name": "ci"}}) // no triggers without it
			}
			return 200, values([]any{map[string]any{"name": "ci", "triggers": []any{map[string]any{"triggerType": "pullRequest", "forks": map[string]any{"enabled": f.place["forks"] == true}}}}})
		})
		reply("GET "+base+"/7/agents", func(*http.Request) (int, any) { return 200, values(f.agents) })
		reply("GET "+base+"/7/jobrequests", func(*http.Request) (int, any) { return 200, values(f.waiting) })
		reply("PATCH "+base+"/7/agents/{id}", func(r *http.Request) (int, any) {
			f.happens()
			_ = json.NewDecoder(r.Body).Decode(&f.made)
			return 200, at(r)
		})
		reply("DELETE "+base+"/7/agents/{id}", func(r *http.Request) (int, any) {
			f.agents = slices.DeleteFunc(f.agents, func(a map[string]any) bool { return a["id"] == at(r)["id"] })
			return 204, nil
		})
	case "circleci":
		class := func(r *http.Request) bool { return r.URL.Query().Get("resource-class") == "acme/office" }
		reply("GET /runner", func(r *http.Request) (int, any) {
			if !class(r) {
				return 400, nil
			}
			return 200, map[string]any{"items": f.agents}
		})
		reply("GET /runner/tasks", func(*http.Request) (int, any) { return 200, map[string]any{"unclaimed_task_count": len(f.waiting)} })
		reply("GET /runner/tasks/running", func(*http.Request) (int, any) { return 200, map[string]any{"running_runner_tasks": f.running} })
	}
	return f
}

func itoa(n int) string { raw, _ := json.Marshal(n); return string(raw) }

func (f *serviceWorld) happens() {
	if f.late != nil {
		f.late()
	}
}

func (f *serviceWorld) client() Platform {
	c := f.c
	c.API = f.url
	switch c.Platform {
	case "buildkite":
		return newBuildkite(c, f.token)
	case "azure":
		return newAzure(c, f.token)
	}
	return newCircleCI(c, f.token, f.secret)
}

func (f *serviceWorld) openedService() *Supervisor {
	s := f.openedVM()
	s.Client = func(Connection) (Platform, error) { return f.client(), nil }
	return s
}

// listed is an agent as each service lists one that is connected.
func (f *serviceWorld) listed(name string, busy bool) map[string]any {
	a := map[string]any{"name": name}
	job := map[string]any{"id": "j"}
	switch f.c.Platform {
	case "buildkite":
		a["id"], a["connection_state"], a["os_id"], a["arch"], a["meta_data"], a["job"] = "a-"+name, "connected", "linux", "arm64", []string{"queue=linux"}, nil
		if busy {
			a["job"] = job
		}
	case "azure":
		a["id"], a["status"], a["enabled"], a["version"], a["osDescription"] = len(f.agents)+40, "online", true, "5.0.0", "Linux 7"
		if busy {
			a["assignedRequest"] = job
		}
	case "circleci":
		now := time.Now().UTC()
		a["first_connected"], a["last_connected"], a["last_used"] = now.Add(-time.Minute), now, nil
		if busy {
			a["last_used"] = now
		}
	}
	return a
}

var services = map[string]struct {
	org, pool     string
	takes, leaves any // a job for the pool, and one that is not
	given         func(f *serviceWorld, name string) []string
	starts        string
}{
	"buildkite": {
		"acme/Main cluster", "labels: [queue=linux, docker=yes], min: 0, max: 2",
		map[string]any{"type": "script", "state": "scheduled", "cluster_id": "c-1", "agent_query_rules": []string{"queue=linux", "docker=*"}},
		map[string]any{"type": "script", "state": "scheduled", "cluster_id": "c-1", "agent_query_rules": []string{"docker=yes"}},
		func(f *serviceWorld, name string) []string {
			return []string{f.secret, name, "queue=linux,docker=yes"}
		}, "runners/buildkite/buildkite-agent",
	},
	"azure": {
		"acme/the office", "labels: [docker, SIZE=big], min: 0, max: 2",
		map[string]any{"result": nil, "demands": []string{"Docker", "SIZE -equals big", "agent.os -equals linux", "Agent.Version -gtVersion 2.163.1"}},
		map[string]any{"result": nil, "demands": []string{"xcode"}},
		func(f *serviceWorld, name string) []string {
			return []string{f.url + "/acme", f.token, "the office", name, "docker,SIZE=big"}
		}, "runners/azure",
	},
	"circleci": {
		"acme/office", "min: 0, max: 2", 1, nil,
		func(f *serviceWorld, name string) []string { return []string{f.secret, f.url, name} }, "runners/circleci/circleci-runner",
	},
}

func TestAWaitingJobOfAServiceGetsACloneWhichIsClearedUp(t *testing.T) {
	for platform, one := range services {
		t.Run(platform, func(t *testing.T) {
			f := newService(t, platform, one.org, one.pool)
			s := f.openedService()
			if one.leaves != nil {
				f.waiting = []any{one.leaves}
				if f.step(s, false); len(f.clones()) != 0 {
					t.Fatal("a clone was made for a job that it cannot take")
				}
			}
			f.waiting = []any{one.takes}
			f.step(s, false)
			f.until("a clone runs", func() bool { return len(f.clones()) == 1 && f.read("given") != "" })
			name := f.clones()[0]
			if want := strings.Join(one.given(f, name), "\n"); !strings.Contains(f.read("given"), want) {
				t.Errorf("it does not start with %d lines of its own", strings.Count(want, "\n")+1)
			}
			if argv := f.read("vmpal-argv"); strings.Contains(argv, f.token) || strings.Contains(argv, f.secret) || !strings.Contains(argv, one.starts) {
				t.Error("a secret is in the arguments, or another runner is what starts")
			}
			if platform == "buildkite" {
				at, err := time.Parse(time.RFC3339, f.made["expires_at"].(string))
				if err != nil || time.Until(at) > agentTokenLife || f.made["allow_all_queues"] != false || !slices.Equal(f.made["allowed_queue_ids"].([]any), []any{"q-2"}) {
					t.Errorf("the token is for more than it needs: %v", f.made)
				}
			}
			f.agents, f.waiting, f.running = []map[string]any{f.listed(name, true)}, nil, 1
			if alive := f.step(s, false); len(alive) != 1 || s.busy[name].IsZero() {
				t.Fatalf("%v", alive)
			}
			if jit, err := vmPath(name, "jit"); err != nil || exists(jit) {
				t.Errorf("the registration is still there: %v", err)
			}
			if platform == "azure" { // which keeps it until it is removed
				delete(f.agents[0], "assignedRequest")
				f.agents[0]["lastCompletedRequest"], f.agents[0]["status"] = map[string]any{}, "offline"
			} else {
				f.agents = nil
			}
			f.running = 0
			f.ends(name, "0")
			file, err := vmPath(name, "exit")
			f.ok(err)
			lock, err := vmPath(name, "lock")
			f.ok(err)
			f.until("the clone ends", func() bool { return exists(file) && !locked(lock) })
			if alive := f.step(s, false); len(alive) != 0 || len(f.agents) != 0 || f.said("problem") != "" {
				t.Errorf("left: %v %v; %s", alive, f.agents, f.said("problem"))
			}
			if platform == "buildkite" && !slices.Contains(f.did, "DELETE /organizations/acme/clusters/c-1/tokens/t-1") {
				t.Errorf("its token was not revoked: %v", f.did)
			}
			if slices.ContainsFunc(f.did, func(d string) bool { return strings.HasSuffix(d, "/t-0") }) {
				t.Error("a token of someone else was revoked")
			}
		})
	}
}

func TestAnAgentIsKeptWhenItGotAJobAtTheLastMoment(t *testing.T) {
	for platform, one := range services {
		t.Run(platform, func(t *testing.T) {
			f, ctx := newService(t, platform, one.org, one.pool), context.Background()
			f.agents = []map[string]any{f.listed("office", false), f.listed("probaci-fast-x-1", false)}
			id := nameID("probaci-fast-x-1")
			if unused, err := f.client().Unused(ctx, id); !unused || err != nil {
				t.Errorf("one that did nothing: %v %v", unused, err)
			}
			busy := func() { f.agents[1], f.running = f.listed("probaci-fast-x-1", true), 1 }
			if platform == "circleci" { // it cannot be told to stop
				busy()
			}
			f.late = func() {
				busy()
				f.agents[1]["id"] = map[string]any{"azure": 41, "buildkite": "a-probaci-fast-x-1"}[platform]
			}
			if gone, err := f.client().Remove(ctx, f.c, id); gone || err != nil || len(f.agents) != 2 {
				t.Errorf("cut off: %v %v", gone, err)
			}
			if gone, err := f.client().Remove(ctx, f.c, id); gone || err != nil {
				t.Errorf("one that works: %v %v", gone, err)
			}
			if unused, err := f.client().Unused(ctx, id); unused || err != nil {
				t.Errorf("one that works is unused: %v %v", unused, err)
			}
			f.late, f.running = nil, 0
			f.agents[1] = f.listed("probaci-fast-x-1", false)
			if gone, err := f.client().Remove(ctx, f.c, id); !gone || err != nil {
				t.Errorf("an idle one: %v %v", gone, err)
			}
			if gone, err := f.client().Remove(ctx, f.c, 5); !gone || err != nil {
				t.Errorf("one that is not there: %v %v", gone, err)
			}
			if platform == "azure" && (len(f.agents) != 1 || f.made["enabled"] != false) {
				t.Errorf("%v %v", f.agents, f.made)
			}
		})
	}
}

func TestAServiceIsAskedWhetherStrangersCanSendJobs(t *testing.T) {
	ctx := context.Background()
	says := func(f *serviceWorld, want string) {
		t.Helper()
		if err := f.client().Usable(ctx, f.c); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, wanted %q", f.c.Platform, err, want)
		}
	}
	for platform, one := range services {
		f := newService(t, platform, one.org, one.pool)
		f.agents = []map[string]any{f.listed("office", true), f.listed("probaci-fast-x-1", false)}
		says(f, "")
		list, err := f.client().Runners(ctx, f.c)
		if err != nil || len(list) != 2 || !list[0].Busy || list[0].Ours || list[1].Busy || !list[1].Ours || list[1].Status != "online" {
			t.Errorf("%s: %+v %v", platform, list, err)
		}
		for code, want := range map[int]string{203: "not accepted", 401: "not accepted", 429: "too many requests"} {
			f.refuse = code
			says(f, want)
		}
		if f.refuse = 403; platform != "circleci" {
			says(f, "the token needs the scopes")
		}
		if f.refuse = 0; platform == "circleci" {
			f.agents[1]["last_connected"] = time.Now().Add(-time.Hour)
			if list, err := f.client().Runners(ctx, f.c); err != nil || len(list) != 1 {
				t.Errorf("one that has long ended is listed: %v %v", list, err)
			}
			f.secret = "with a space"
			says(f, "the token of the resource class")
			continue
		}
		f.place["visibility"] = "public"
		says(f, "is public")
		f.place["visibility"], f.place["forks"] = "private", true
		if platform == "buildkite" {
			f.place["provider"] = map[string]any{"settings": map[string]any{"build_pull_request_forks": true}}
		}
		says(f, "builds pull requests from forks")
		f.c.Org = "acme/none"
		if err := f.client().Usable(ctx, f.c); err == nil || !strings.Contains(err.Error(), "none") {
			if platform == "buildkite" {
				t.Errorf("a cluster that is not there: %v", err)
			}
		}
	}
	f := newService(t, "azure", "acme/azure pipelines", services["azure"].pool)
	says(f, "Microsoft's own machines")
	b := newService(t, "buildkite", "acme/c-1", services["buildkite"].pool) // by its ID
	says(b, "")
	if _, _, err := b.client().Register(ctx, b.c, "probaci-a", []string{"queue=mac"}); err == nil || !strings.Contains(err.Error(), `no queue "mac"`) || len(b.did) != 0 {
		t.Errorf("%v %v", err, b.did)
	}
	b.waiting = []any{
		map[string]any{"type": "script", "state": "scheduled", "agent_query_rules": []string{"*"}}, map[string]any{"type": "waiter", "state": "scheduled"},
		map[string]any{"type": "script", "state": "running"}, map[string]any{"type": "script", "state": "scheduled", "cluster_id": "c-0"},
	}
	if q, err := b.client().Queued(ctx, b.c); err != nil || len(q.Jobs) != 1 || !slices.Equal(q.Jobs[0], []string{"queue=usual"}) {
		t.Errorf("%v %v", q, err)
	}
}

func TestWhatAConnectionAndAPoolOfAServiceMayBe(t *testing.T) {
	for platform, one := range services {
		good := Connection{Name: "a", Platform: platform, Org: one.org, API: "https://ci.example.com/x", Token: "env:SOME_NAME", Runner: "keychain:class"}
		if err := good.check(); err != nil {
			t.Error(err)
		}
		for want, spoil := range map[string]func(*Connection){
			"is not a":           func(c *Connection) { c.Org = "acme" },
			"acme/x is not":      func(c *Connection) { c.Repo, c.Org = "acme/x", "" },
			"where the token is": func(c *Connection) { c.Token = "abc" },
			"https://HOST":       func(c *Connection) { c.API = "http://ci.example.com" },
		} {
			c := good
			spoil(&c)
			if err := c.check(); err == nil || !strings.Contains(strings.ReplaceAll(err.Error(), `"`, ""), want) || strings.Contains(err.Error(), "abc") {
				t.Errorf("%s, %q: %v", platform, want, err)
			}
		}
		if good.Runner = ""; (good.check() != nil) != (platform == "circleci") {
			t.Errorf("%s without the token of its class: %v", platform, good.check())
		}
		pool := func(labels ...string) string {
			if err := (Pool{Name: "p", Backend: "vm", Labels: labels}).suits(good); err != nil {
				return err.Error()
			}
			return ""
		}
		for labels, want := range map[string]map[string]string{
			"queue=a b=c": {"circleci": "no labels"},
			"":            {"buildkite": "queue=NAME"},
			"a-b":         {"buildkite": "queue=NAME", "azure": "capability", "circleci": "no labels"},
		} {
			if got := pool(strings.Fields(labels)...); want[platform] == "" && got != "" || !strings.Contains(got, want[platform]) {
				t.Errorf("%s with %q: %q", platform, labels, got)
			}
		}
		snippet := Snippet(Pool{Labels: []string{"queue=a", "B=c"}, Timeout: "30m"}, good)
		if want := map[string]string{"buildkite": `queue: "a"`, "azure": "- queue -equals a", "circleci": "resource_class: acme/office"}[platform]; !strings.Contains(snippet, want) || !strings.Contains(snippet, "make test") {
			t.Errorf("%s: %s", platform, snippet)
		}
	}
	if job, _ := JobIn("2026-12-28 10:00:00 INFO   a Starting job at https://buildkite.com/acme/shop/builds/12#018-a\n"); job != "acme/shop #12" {
		t.Errorf("%q", job)
	}
}
