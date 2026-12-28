package egress_test

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/egress"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestMatch(t *testing.T) {
	pats := []string{"registry.npmjs.org", "*.openai.azure.com", "bedrock-runtime.*.amazonaws.com"}
	for host, want := range map[string]bool{
		"registry.npmjs.org": true, "REGISTRY.npmjs.org.": true, "evil-registry.npmjs.org": false,
		"x.openai.azure.com": true, "openai.azure.com": false,
		"bedrock-runtime.us-east-1.amazonaws.com": true, "bedrock-runtime..amazonaws.com": false,
	} {
		if got := egress.Match(host, pats); got != want {
			t.Errorf("%s: %v want %v", host, got, want)
		}
	}
}

func TestProxyAllowsBlocksAndRecords(t *testing.T) {
	testutil.RequireListen(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "pkg") }))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	p, err := egress.Start("127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen locally: %v", err)
	}
	defer p.Close()
	p.Register("job1", egress.Policy{Allow: []string{u.Hostname()}, Paid: []string{"api.openai.com"}})
	client := func(tok string) *http.Client {
		pu, _ := url.Parse("http://" + tok + "@" + p.Addr())
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
	}
	resp, err := client("job1").Get(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "pkg" {
		t.Fatalf("allowlisted host: %d %s", resp.StatusCode, body)
	}
	resp, err = client("job1").Get("http://api.openai.com/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "paid API host") {
		t.Fatalf("paid host must be refused: %d %s", resp.StatusCode, body)
	}
	resp, err = client("stranger").Get(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("unknown token must be refused, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Proxy-Authenticate"); !strings.HasPrefix(got, "Basic ") {
		t.Errorf("git and .NET wait for this before they send the token: %q", got)
	}
	evs := p.Events("job1")
	paid := 0
	for _, e := range evs {
		if e.Paid && !e.Allowed {
			paid++
		}
	}
	if len(evs) != 2 || paid != 1 {
		t.Fatalf("events: %+v", evs)
	}
}

// proxied starts a proxy that lets the job "j" reach host.
func proxied(t *testing.T, host string) *egress.Proxy {
	t.Helper()
	testutil.RequireListen(t)
	p, err := egress.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.Register("j", egress.Policy{Allow: []string{host}})
	return p
}

// connect opens a tunnel to addr, sending first in the same packet as the request.
func connect(t *testing.T, p *egress.Proxy, addr, first string) (*net.TCPConn, *bufio.Reader) {
	t.Helper()
	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	auth := base64.StdEncoding.EncodeToString([]byte("j:"))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n\r\n%s", addr, addr, auth, first)
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close() // CONNECT has none
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	return c.(*net.TCPConn), r
}

// answering listens and gives each connection to serve.
func answering(t *testing.T, serve func(*net.TCPConn)) string {
	t.Helper()
	testutil.RequireListen(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); serve(c.(*net.TCPConn)) }()
		}
	}()
	return ln.Addr().String()
}

func TestTheRequestsOwnAuthorizationIsNotTheProxys(t *testing.T) {
	testutil.RequireListen(t)
	got := make(chan string, 1)
	up := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get("Authorization") + "|" + r.Header.Get("Proxy-Authorization")
	}))
	defer up.Close()
	p := proxied(t, "127.0.0.1")
	proxy, _ := url.Parse("http://j@" + p.Addr())
	tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequest("GET", up.URL, nil)
	req.SetBasicAuth("me", "")
	want := req.Header.Get("Authorization") + "|"
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("refused with %d", resp.StatusCode)
	}
	if g := <-got; g != want {
		t.Errorf("the server got %q, want %q", g, want)
	}
}

func TestATunnelKeepsEarlyBytesAndEachDirection(t *testing.T) {
	// It answers only when the other side has said all it has to say.
	addr := answering(t, func(c *net.TCPConn) {
		all, _ := io.ReadAll(c)
		fmt.Fprintf(c, "got %s", all)
	})
	c, r := connect(t, proxied(t, "127.0.0.1"), addr, "early ")
	fmt.Fprint(c, "late")
	if err := c.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(r); string(b) != "got early late" {
		t.Errorf("%q %v", b, err)
	}
}

func TestCloseEndsTheTunnels(t *testing.T) {
	ended := make(chan struct{})
	addr := answering(t, func(c *net.TCPConn) { _, _ = io.Copy(c, c); close(ended) })
	p := proxied(t, "127.0.0.1")
	c, r := connect(t, p, addr, "")
	fmt.Fprint(c, "x")
	if b, err := r.ReadByte(); b != 'x' {
		t.Fatal(b, err)
	}
	_ = p.Close()
	if _, err := r.ReadByte(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the tunnel is still open: %v", err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the other side is still open")
	}
}

func TestPlainRequestsShareTheirConnections(t *testing.T) {
	testutil.RequireListen(t)
	var opened atomic.Int32
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
	up.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	up.Start()
	defer up.Close()
	p := proxied(t, "127.0.0.1")
	proxy, _ := url.Parse("http://j@" + p.Addr())
	tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
	defer tr.CloseIdleConnections()
	for range 5 {
		resp, err := (&http.Client{Transport: tr}).Get(up.URL)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if n := opened.Load(); n != 1 {
		t.Errorf("5 requests opened %d connections", n)
	}
}
