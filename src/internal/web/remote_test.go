package web

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestHealthNeedsItsOwnToken(t *testing.T) {
	s := newServer(t, true, project(t, conf))
	for token, want := range map[string]int{"": 401, s.gate.token: 401, s.HealthToken(): 200} {
		r := httptest.NewRequest("GET", HealthPath, nil)
		r.Header.Set(HealthHeader, token)
		if w := s.send(r); w.Code != want || (want == 200) != (w.Body.String() == "local-ci\n") {
			t.Errorf("answered %d %q, want %d", w.Code, w.Body, want)
		}
	}
	if w := s.send(httptest.NewRequest("GET", "/?token="+s.HealthToken(), nil)); w.Code != http.StatusUnauthorized {
		t.Errorf("the health token signed someone in: %d", w.Code)
	}
	signIn(t, s) // and asking for health did not use up the link
}

func TestAServerForOtherMachines(t *testing.T) {
	testutil.RequireListen(t)
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ln, Options{Projects: []string{project(t, conf)}, Hosts: []string{"ci.example.test"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); ln.Close() })
	u, err := url.Parse(s.URL())
	if err != nil || u.Hostname() == "0.0.0.0" || !slices.Contains(s.hosts, u.Host) {
		t.Errorf("address %s, hosts %v", s.URL(), s.hosts)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	for host, want := range map[string]int{"ci.example.test": 401, "CI.example.test:" + port: 401, "evil.example.test": 421, "evil.example.test:" + port: 421} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		if w := s.send(r); w.Code != want {
			t.Errorf("%s: %d, want %d", host, w.Code, want)
		}
	}
	b := signIn(t, s)
	for origin, want := range map[string]int{"https://ci.example.test": 404, "https://evil.example.test": 403, "ftp://ci.example.test": 403} {
		r := b.form("/nothing", nil)
		r.Host = "ci.example.test"
		r.Header.Set("Origin", origin)
		if w := s.send(r); w.Code != want {
			t.Errorf("from %s: %d, want %d", origin, w.Code, want)
		}
	}
}

func TestReachableNamesTheBoundAddress(t *testing.T) {
	if got := reachable(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5}); got != "127.0.0.1:5" {
		t.Error(got)
	}
	if got := reachable(&net.TCPAddr{IP: net.IPv6unspecified, Port: 5}); strings.HasPrefix(got, "[::]") {
		t.Error(got)
	}
}
