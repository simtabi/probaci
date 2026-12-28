//go:build unix

package fleet

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// hoster stands for Hetzner's API: https://docs.hetzner.cloud/reference/cloud#servers
type hoster struct {
	mu      sync.Mutex
	token   string
	down    bool
	full    bool
	next    int64
	servers map[int64]map[string]any
	made    []map[string]any // what was asked for
	off     []int64
}

func (h *hoster) serve(t *testing.T) {
	h.token, h.next, h.servers = testutil.Hex(t, 32), 7, map[int64]map[string]any{}
	t.Setenv("PBC_TEST_HETZNER", h.token)
	mux := http.NewServeMux()
	reply := func(pattern string, f func(*http.Request) (int, any)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			h.mu.Lock()
			defer h.mu.Unlock()
			code, v := http.StatusUnauthorized, any(map[string]any{"error": map[string]any{"message": "unable to authenticate"}})
			if h.down {
				code, v = http.StatusServiceUnavailable, nil
			} else if r.Header.Get("Authorization") == "Bearer "+h.token {
				code, v = f(r)
			}
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	id := func(r *http.Request) int64 {
		n, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		return n
	}
	reply("GET /servers", func(r *http.Request) (int, any) {
		key, value, _ := strings.Cut(r.URL.Query().Get("label_selector"), "=")
		list := []any{}
		for _, id := range slices.Sorted(maps.Keys(h.servers)) { // always in one order, or a page repeats a server
			s := h.servers[id]
			if labels, _ := s["labels"].(map[string]any); labels[key] == value {
				list = append(list, s)
			}
		}
		// One on each page, so that the pages are followed.
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		next := any(nil)
		if page < len(list) {
			next = page + 1
		}
		if page > len(list) {
			list = nil
		} else {
			list = list[page-1 : page]
		}
		return 200, map[string]any{"servers": list, "meta": map[string]any{"pagination": map[string]any{"next_page": next}}}
	})
	reply("POST /servers", func(r *http.Request) (int, any) {
		if h.full {
			return 422, map[string]any{"error": map[string]any{"message": "server limit reached"}}
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.next++
		h.made = append(h.made, in)
		h.servers[h.next] = map[string]any{"id": h.next, "name": in["name"], "labels": in["labels"], "status": "initializing"}
		return 201, map[string]any{"server": h.servers[h.next], "root_password": "shown-once"}
	})
	reply("POST /servers/{id}/actions/poweroff", func(r *http.Request) (int, any) {
		h.off = append(h.off, id(r))
		h.servers[id(r)]["status"] = "off"
		return 201, nil
	})
	reply("DELETE /servers/{id}", func(r *http.Request) (int, any) {
		delete(h.servers, id(r))
		return 200, nil
	})
	reply("GET /server_types", func(r *http.Request) (int, any) {
		list := []any{}
		if r.URL.Query().Get("name") == "cx33" {
			price := func(at, net string) any {
				return map[string]any{"location": at, "price_hourly": map[string]any{"net": net, "gross": "9"}}
			}
			list = append(list, map[string]any{"prices": []any{price("nbg1", "0.0104000000"), price("sin", "0.0300000000")}})
		}
		return 200, map[string]any{"server_types": list}
	})
	reply("GET /pricing", func(*http.Request) (int, any) {
		return 200, map[string]any{"pricing": map[string]any{"currency": "EUR"}}
	})
	srv := httptest.NewServer(mux)
	was := serverAPI
	serverAPI = srv.URL
	t.Cleanup(func() { serverAPI = was; srv.Close() })
}

// one is the only server there is.
func (h *hoster) one(t *testing.T) (int64, map[string]any) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.servers) != 1 {
		t.Fatalf("%d servers are rented, not 1", len(h.servers))
	}
	for id, s := range h.servers {
		return id, s
	}
	return 0, nil
}

func rentingWorld(t *testing.T, more string) (*world, *hoster) {
	h := &hoster{}
	w := newWorld(t, "min: 0, max: 1")
	h.serve(t)
	file, err := File()
	w.ok(err)
	w.ok(os.WriteFile(file, []byte("connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: server, labels: [self-hosted, linux], cpus: 2, memory: 8g, timeout: 30m, "+more+", server: {type: cx33, region: nbg1, token: 'env:PBC_TEST_HETZNER'}}\n"), 0o600))
	return w, h
}

func TestAJobGetsAServerWhichIsDeletedAfterIt(t *testing.T) {
	w, h := rentingWorld(t, "min: 0, max: 1")
	s := w.opened()
	w.step(s, false)
	if len(h.servers) != 0 {
		t.Fatal("a server was rented though no job waits")
	}
	w.waiting = [][]string{{"self-hosted", "linux"}, {"self-hosted", "linux"}}
	w.now = w.now.Add(time.Hour)
	w.step(s, false)
	w.now = w.now.Add(time.Minute)
	w.step(s, false)
	id, server := h.one(t) // two jobs wait, and the pool rents one at most
	ask := h.made[0]
	if ask["server_type"] != "cx33" || ask["location"] != "nbg1" || ask["image"] != ServerImage {
		t.Errorf("%v", ask)
	}
	if data, _ := ask["user_data"].(string); strings.Contains(data, w.token) || strings.Contains(data, h.token) {
		t.Error("the server was given a token of this computer")
	}
	r := w.runner()
	r.Status, r.Busy, server["status"] = "online", true, "running"
	w.waiting = nil
	if alive := w.step(s, false); len(alive) != 1 {
		t.Fatalf("%v", alive)
	}
	// The job ends, GitHub forgets the runner, and the server switches itself off.
	server["status"] = "off"
	delete(w.runners, r.ID)
	if alive := w.step(s, false); len(alive) != 0 || len(h.servers) != 0 {
		t.Errorf("server %d is still rented: %v", id, h.servers)
	}
	if dir, _ := Dir(); len(glob(t, filepath.Join(dir, "*.server"))) != 0 {
		t.Error("its note is still there")
	}
	if raw, _ := os.ReadFile(func() string { d, _ := Dir(); return filepath.Join(d, "events.jsonl") }()); strings.Contains(string(raw), "shown-once") {
		t.Error("the password of the server was written down")
	}
}

func glob(t *testing.T, pattern string) []string {
	t.Helper()
	found, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestAServerWhoseNoteWasLostIsStillDeleted(t *testing.T) {
	w, h := rentingWorld(t, "min: 1, max: 1")
	w.step(w.opened(), false)
	_, server := h.one(t)
	server["status"] = "off"
	dir, err := Dir()
	w.ok(err)
	for _, f := range glob(t, filepath.Join(dir, "*.server")) {
		w.ok(os.Remove(f))
	}
	// Someone else's server that carries the label is left alone.
	h.servers[1] = map[string]any{"id": 1, "name": "web", "labels": server["labels"], "status": "off"}
	w.step(w.opened(), true)
	if len(h.servers) != 1 || h.servers[1] == nil {
		t.Errorf("%v", h.servers)
	}
}

func TestWhileHetznerIsAwayNoOtherServerIsRented(t *testing.T) {
	w, h := rentingWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	h.one(t)
	h.down = true
	if alive := w.step(s, false); len(alive) != 1 {
		t.Errorf("%d runners are counted, not the known one", len(alive))
	}
	if said := w.said("problem"); !strings.Contains(said, "may still cost money") {
		t.Errorf("said %q", said)
	}
	h.down = false
	w.step(s, false)
	if len(h.made) != 1 {
		t.Errorf("%d servers were rented", len(h.made))
	}
}

func TestAServerThatCannotBeRentedLeavesNoRunner(t *testing.T) {
	w, h := rentingWorld(t, "min: 1, max: 1")
	h.full = true
	w.step(w.opened(), false)
	if len(w.runners) != 0 {
		t.Error("its registration is still at GitHub")
	}
	if said := w.said("problem"); !strings.Contains(said, "server limit reached") {
		t.Errorf("said %q", said)
	}
}

func TestAnIdleServerIsReplacedBeforeItSwitchesOff(t *testing.T) {
	w, h := rentingWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	id, server := h.one(t)
	server["status"] = "running"
	w.runner().Status = "online"
	w.now = w.now.Add(idleServer + time.Minute)
	w.step(s, false)
	if len(h.off) != 1 || h.off[0] != id {
		t.Errorf("switched off: %v", h.off)
	}
}

func TestWhatAServerRunsAtItsStart(t *testing.T) {
	registration := testutil.Hex(t, 40)
	script := ServerScript("arm64", registration, 90*time.Minute)
	cmd := exec.Command("/bin/sh", "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{
		"disable --now ssh", "shutdown -h +405\n", "trap 'shutdown -h now' EXIT\n", "sha256sum --check",
		"linux-arm64", "runuser -u runner -- env -i ", "ACTIONS_RUNNER_INPUT_JITCONFIG='" + registration + "'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("it lacks %q", want)
		}
	}
	if (Server{Type: "cax21"}).processor() != "arm64" || (Server{Type: "cx33"}).processor() != "x64" {
		t.Error("the runner is for another processor")
	}
}

func TestAPoolOfServersIsChecked(t *testing.T) {
	c := Connection{Name: "widgets", Platform: "github", Repo: "acme/widgets", Token: "gh"}
	good := Pool{Name: "fast", On: "widgets", Backend: "server", Labels: []string{"rented"}, Max: 50, CPUs: 16, Memory: "64g", Timeout: "1h", Server: &Server{Type: "cx33", Token: "env:HCLOUD_TOKEN"}}
	if err := (&Setup{Connections: []Connection{c}, Pools: []Pool{good}}).check(); err != nil {
		t.Fatalf("a rented server need not fit in this computer: %v", err)
	}
	for name, change := range map[string]func(*Pool){
		"no server":          func(p *Pool) { p.Server = nil },
		"another backend":    func(p *Pool) { p.Backend, p.CPUs, p.Max = "container", 1, 1 },
		"a type with a flag": func(p *Pool) { p.Server.Type = "cx33;reboot" },
		"a pasted token":     func(p *Pool) { p.Server.Token = testutil.Hex(t, 32) },
		"a strange region":   func(p *Pool) { p.Server.Region = "../x" },
		"a strange image":    func(p *Pool) { p.Server.Image = "a b" },
	} {
		p, server := good, *good.Server
		p.Server = &server
		change(&p)
		if (&Setup{Connections: []Connection{c}, Pools: []Pool{p}}).check() == nil {
			t.Errorf("%s is accepted", name)
		}
	}
	gitlab := Connection{Name: "widgets", Platform: "gitlab", Repo: "acme/widgets", Token: "env:X", API: "https://gitlab.example.com"}
	if err := good.suits(gitlab); err == nil {
		t.Error("jobs of GitLab run in VMs only")
	}
}

func TestThePriceOfAServerIsAsked(t *testing.T) {
	_, h := rentingWorld(t, "min: 0, max: 1")
	for name, c := range map[string]struct {
		server Server
		want   string
	}{
		"a region":     {Server{Type: "cx33", Region: "nbg1"}, "0.0104 EUR an hour in nbg1, without tax"},
		"the dearest":  {Server{Type: "cx33"}, "0.0300 EUR an hour in sin, without tax"},
		"not there":    {Server{Type: "cx33", Region: "hel1"}, "Hetzner has no cx33 in hel1"},
		"no such type": {Server{Type: "cx99"}, "Hetzner has no type of server called cx99"},
	} {
		c.server.Token = "env:PBC_TEST_HETZNER"
		got, err := c.server.Price(t.Context())
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	h.token = "changed"
	if _, err := (Server{Type: "cx33", Token: "env:PBC_TEST_HETZNER"}).Price(t.Context()); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Errorf("%v", err)
	}
}
