package egress_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/egress"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// The proxy runs on the computer, so "any host" must not mean the computer's own services.
func TestAnyHostIsNotThisMachine(t *testing.T) {
	testutil.RequireListen(t)
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "own") }))
	defer own.Close()
	port := own.URL[strings.LastIndex(own.URL, ":"):]
	p, err := egress.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	p.Register("open", egress.Policy{Allow: []string{"*"}})
	p.Register("named", egress.Policy{Allow: []string{"localhost", "127.0.0.1", "*"}})
	for _, c := range []struct {
		job, host string
		code      int
	}{
		{"open", "127.0.0.1", http.StatusForbidden}, {"open", "localhost", http.StatusForbidden},
		{"open", "0.0.0.0", http.StatusForbidden}, {"open", "[::ffff:127.0.0.1]", http.StatusForbidden},
		{"open", "169.254.169.254", http.StatusForbidden},
		{"named", "127.0.0.1", http.StatusOK}, {"named", "localhost", http.StatusOK},
	} {
		via, _ := url.Parse("http://" + c.job + ":x@" + p.Addr())
		client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(via), DisableKeepAlives: true}}
		resp, err := client.Get("http://" + c.host + port)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != c.code || (string(b) == "own") != (c.code == http.StatusOK) {
			t.Errorf("%s to %s: %d %s", c.job, c.host, resp.StatusCode, b)
		}
		tunnel, err := client.Get("https://" + c.host + port)
		if err == nil {
			_ = tunnel.Body.Close()
		}
		if c.code == http.StatusForbidden && (err == nil || !strings.Contains(err.Error(), "Forbidden")) {
			t.Errorf("a tunnel from %s to %s: %v", c.job, c.host, err)
		}
	}
}
