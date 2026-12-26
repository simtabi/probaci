package fleet_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func save(t *testing.T, change func(*fleet.Setup) error) error {
	t.Helper()
	return fleet.Update(context.Background(), change)
}

func TestConnectionsAndPoolsAreKept(t *testing.T) {
	testutil.Isolate(t)
	must(t, save(t, func(s *fleet.Setup) error {
		if err := s.Connect(fleet.Connection{Name: "widgets", Platform: "github", Repo: "acme/widgets", Token: "env:SOME_NAME"}); err != nil {
			return err
		}
		return s.AddPool(fleet.Pool{Name: "fast", On: "widgets", Backend: "vm", Labels: []string{"linux", "arm64"}, Max: 1, CPUs: 1})
	}))
	s, err := fleet.Load()
	must(t, err)
	if len(s.Connections) != 1 || len(s.Pools) != 1 {
		t.Fatalf("%+v", s)
	}
	if got := strings.Join(s.Pools[0].Labels, ","); got != "self-hosted,linux,arm64" {
		t.Errorf("labels are %s", got)
	}
	file, err := fleet.File()
	must(t, err)
	if fi, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", fi.Mode(), err)
	}
	if err := save(t, func(s *fleet.Setup) error { return s.Disconnect("widgets") }); err == nil || !strings.Contains(err.Error(), "pool fast uses widgets") {
		t.Errorf("a connection with a pool: %v", err)
	}
	must(t, save(t, func(s *fleet.Setup) error {
		if err := s.RemovePool("fast"); err != nil {
			return err
		}
		return s.Disconnect("widgets")
	}))
}

func TestWhatCannotBeAConnectionOrAPool(t *testing.T) {
	testutil.Isolate(t)
	good := fleet.Connection{Name: "widgets", Platform: "github", Repo: "acme/widgets", Token: "gh"}
	secret := fmt.Sprintf("ghp_%s", testutil.Hex(t, 18))
	for name, change := range map[string]func(*fleet.Connection){
		"a token itself":         func(c *fleet.Connection) { c.Token = secret },
		"a token after env":      func(c *fleet.Connection) { c.Token = fmt.Sprintf("env:%s=", secret) },
		"no place":               func(c *fleet.Connection) { c.Repo = "" },
		"two places":             func(c *fleet.Connection) { c.Org = "acme" },
		"a path as a repository": func(c *fleet.Connection) { c.Repo = "acme/.." },
		"a name with a slash":    func(c *fleet.Connection) { c.Name = "a/b" },
		"another platform":       func(c *fleet.Connection) { c.Platform = "jenkins" },
		"an address not https":   func(c *fleet.Connection) { c.API = "http://git.example.com/api/v3" },
	} {
		c := good
		change(&c)
		err := save(t, func(s *fleet.Setup) error { return s.Connect(c) })
		if err == nil {
			t.Errorf("%s was accepted", name)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error shows the token", name)
		}
	}
	must(t, save(t, func(s *fleet.Setup) error { return s.Connect(good) }))
	pool := fleet.Pool{Name: "fast", On: "widgets", Backend: "vm", Max: 1, CPUs: 1}
	for name, change := range map[string]func(*fleet.Pool){
		"no such connection": func(p *fleet.Pool) { p.On = "other" },
		"no such backend":    func(p *fleet.Pool) { p.Backend = "cloud" },
		"least over most":    func(p *fleet.Pool) { p.Min = 2 },
		"no runner at all":   func(p *fleet.Pool) { p.Max = 0 },
		"too many":           func(p *fleet.Pool) { p.Max = runtime.NumCPU() + 1 },
		"a label with space": func(p *fleet.Pool) { p.Labels = []string{"a b"} },
		"GitHub's own label": func(p *fleet.Pool) { p.Labels = []string{"Ubuntu-latest"} },
		"a memory of words":  func(p *fleet.Pool) { p.Memory = "lots" },
		"a time of words":    func(p *fleet.Pool) { p.Timeout = "long" },
	} {
		p := pool
		change(&p)
		if save(t, func(s *fleet.Setup) error { return s.AddPool(p) }) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	s, err := fleet.Load()
	must(t, err)
	if len(s.Pools) != 0 || len(s.Connections) != 1 {
		t.Errorf("a refused change was kept: %+v", s)
	}
}

func TestWhatCannotBeAConnectionOrAPoolOnGitLab(t *testing.T) {
	testutil.Isolate(t)
	good := fleet.Connection{Name: "widgets", Platform: "gitlab", Repo: "acme/apps/widgets", Token: "env:SOME_NAME"}
	secret := fmt.Sprintf("glpat-%s", testutil.Hex(t, 18))
	for name, change := range map[string]func(*fleet.Connection){
		"the GitHub CLI's token": func(c *fleet.Connection) { c.Token = "gh" },
		"a token itself":         func(c *fleet.Connection) { c.Token = secret },
		"no place":               func(c *fleet.Connection) { c.Repo = "" },
		"two places":             func(c *fleet.Connection) { c.Org = "acme" },
		"a group as a project":   func(c *fleet.Connection) { c.Repo = "acme" },
		"a way out":              func(c *fleet.Connection) { c.Repo = "acme/../other" },
		"a question":             func(c *fleet.Connection) { c.Repo = "acme/widgets?x=1" },
		"an address not https":   func(c *fleet.Connection) { c.API = "http://git.example.com/api/v4" },
		"an address of GitHub's": func(c *fleet.Connection) { c.API = "https://git.example.com/api/v3" },
		"an address with a name": func(c *fleet.Connection) { c.API = "https://someone@git.example.com/api/v4" },
	} {
		c := good
		change(&c)
		if err := save(t, func(s *fleet.Setup) error { return s.Connect(c) }); err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("%s was accepted, or the error shows the token: %v", name, err != nil)
		}
	}
	must(t, save(t, func(s *fleet.Setup) error { return s.Connect(good) }))
	again := good
	again.Name, again.API = "again", "https://GitLab.com/api/v4/"
	if save(t, func(s *fleet.Setup) error { return s.Connect(again) }) == nil {
		t.Error("the same project was connected twice")
	}
	// The same path elsewhere is another place.
	must(t, save(t, func(s *fleet.Setup) error {
		return errors.Join(
			s.Connect(fleet.Connection{Name: "small", Platform: "gitlab", Repo: "acme/widgets", Token: "env:SOME_NAME"}),
			s.Connect(fleet.Connection{Name: "hub", Platform: "github", Repo: "acme/widgets", Token: "gh"}),
			s.Connect(fleet.Connection{Name: "own", Platform: "gitlab", Repo: good.Repo, API: "https://git.example.com/api/v4", Token: "env:SOME_NAME"}))
	}))
	pool := fleet.Pool{Name: "fast", On: "widgets", Backend: "vm", Max: 1, CPUs: 1, Labels: []string{"ubuntu-latest"}} // nobody's there
	for _, backend := range []string{"container", "host"} {
		p := pool
		p.Backend = backend
		if err := save(t, func(s *fleet.Setup) error { return s.AddPool(p) }); err == nil || !strings.Contains(err.Error(), "in VMs only") {
			t.Errorf("%s: %v", backend, err)
		}
	}
	must(t, save(t, func(s *fleet.Setup) error { return s.AddPool(pool) }))
	s, err := fleet.Load()
	must(t, err)
	if got := strings.Join(s.Pools[0].Labels, ","); got != "ubuntu-latest" {
		t.Errorf("labels are %s", got)
	}
	if len(s.PoolsOn("gitlab")) != 1 || len(s.PoolsOn("github")) != 0 {
		t.Error("the pool is not on GitLab")
	}
	c, _ := s.Connection("widgets")
	p := s.Pools[0]
	with := fleet.Snippet(p, c)
	p.Labels = nil
	for text, want := range map[string]string{with: "  tags: [ubuntu-latest]\n  timeout: 180 minutes\n", fleet.Snippet(p, c): "test:\n  timeout: 180 minutes\n"} {
		var job map[string]any
		if err := yaml.Unmarshal([]byte(text), &job); err != nil || !strings.Contains(text, want) || !strings.Contains(text, fleet.GitLabFork+"\n      when: never") {
			t.Errorf("%v %s", err, text)
		}
	}
}

func TestAFileWithAnUnknownKeyIsRefused(t *testing.T) {
	testutil.Isolate(t)
	file, err := fleet.File()
	must(t, err)
	must(t, os.MkdirAll(filepath.Dir(file), 0o700))
	must(t, os.WriteFile(file, []byte("connections:\n  - {name: a, platform: github, repo: a/b, token: gh, tokne: x}\n"), 0o600))
	if _, err := fleet.Load(); err == nil {
		t.Error("an unknown key was accepted")
	}
}

func TestATokenIsReadFromWhereItIsKept(t *testing.T) {
	want := testutil.Hex(t, 20)
	t.Setenv("PBC_TEST_RUNNERS", want)
	c := fleet.Connection{Name: "a", Platform: "github", Repo: "a/b", Token: "env:PBC_TEST_RUNNERS"}
	if got, err := c.Secret(); err != nil || got != want {
		t.Errorf("%v", err)
	}
	c.Token = "env:PBC_TEST_NOT_SET"
	if _, err := c.Secret(); err == nil || !strings.Contains(err.Error(), "PBC_TEST_NOT_SET") {
		t.Errorf("%v", err)
	}
}

// github is a server with one private and one public repository and an organisation.
func github(t *testing.T, token string) string {
	testutil.RequireListen(t)
	mux := http.NewServeMux()
	answer := func(pattern string, code int, v any) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	runner := map[string]any{"id": 7, "name": "probaci-fast-1", "os": "linux", "status": "online", "busy": true, "labels": []any{map[string]any{"name": "linux"}}}
	other := map[string]any{"id": 8, "name": "office-mac", "os": "macOS", "status": "offline", "busy": false}
	answer("GET /repos/acme/widgets", 200, map[string]any{"private": true})
	mux.HandleFunc("GET /repos/acme/widgets/actions/runners", func(w http.ResponseWriter, r *http.Request) {
		list := []any{runner}
		if r.URL.Query().Get("page") == "2" {
			list = []any{other}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": 2, "runners": list})
	})
	answer("GET /repos/acme/site", 200, map[string]any{"private": false})
	answer("GET /repos/acme/locked", 200, map[string]any{"private": true})
	answer("GET /repos/acme/locked/actions/runners", 403, map[string]any{"message": "Must have admin rights"})
	answer("GET /orgs/acme/actions/runner-groups/1", 200, map[string]any{"allows_public_repositories": false})
	answer("GET /orgs/acme/actions/runners", 200, map[string]any{"total_count": 1, "runners": []any{other}})
	answer("GET /orgs/open/actions/runner-groups/1", 200, map[string]any{"allows_public_repositories": true})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestTheRunnersOfAPlaceAreListed(t *testing.T) {
	token := testutil.Hex(t, 20)
	gh := fleet.GitHub{BaseURL: github(t, token), Token: token}
	got, err := gh.Runners(context.Background(), fleet.Connection{Repo: "acme/widgets"})
	must(t, err)
	if len(got) != 2 || !got[0].Ours || !got[0].Busy || got[1].Ours || got[1].Status != "offline" {
		t.Errorf("%+v", got)
	}
	if _, err := gh.Runners(context.Background(), fleet.Connection{Org: "acme"}); err != nil {
		t.Error(err)
	}
}

func TestAPublicRepositoryIsRefused(t *testing.T) {
	token := testutil.Hex(t, 20)
	gh := fleet.GitHub{BaseURL: github(t, token), Token: token}
	for _, c := range []struct {
		c    fleet.Connection
		want string
	}{
		{fleet.Connection{Repo: "acme/widgets"}, ""},
		{fleet.Connection{Org: "acme"}, ""},
		{fleet.Connection{Repo: "acme/site"}, "public"},
		{fleet.Connection{Org: "open"}, "public"},
		{fleet.Connection{Repo: "acme/locked"}, "admin"},
		{fleet.Connection{Repo: "acme/none"}, "404"},
	} {
		err := gh.Usable(context.Background(), c.c)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s%s: %v", c.c.Repo, c.c.Org, err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheBrowserCannotGoOverTheLimitOfTheTerminal(t *testing.T) {
	s := &fleet.Setup{Connections: []fleet.Connection{{Name: "w", Platform: "github", Repo: "a/b", Token: "gh"}}}
	must(t, s.AddPool(fleet.Pool{Name: "p", On: "w", Backend: "container", Max: 2, CPUs: 1}))
	runners := func() [3]int { return [3]int{s.Pools[0].Min, s.Pools[0].Max, s.Pools[0].Most()} }
	must(t, s.ScaleWithin("p", 0, 1))
	if runners() != [3]int{0, 1, 2} {
		t.Fatalf("%v", runners())
	}
	must(t, s.ScaleWithin("p", 1, 2)) // back to what was allowed
	if s.ScaleWithin("p", 0, 3) == nil {
		t.Error("more than the terminal allowed")
	}
	must(t, s.Scale("p", 0, 1)) // the terminal lowers it for both
	if s.ScaleWithin("p", 0, 2) == nil || s.Pause("other", true) == nil {
		t.Error("an old limit, or a pool that is not there, was taken")
	}
}
