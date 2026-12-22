// Package egress is a small forward proxy that every job's HTTP(S) traffic is
// routed through (HTTP_PROXY / HTTPS_PROXY). It allows the package-registry
// allowlist, refuses everything else, and records any attempt to reach a paid API
// host so the run fails even when the request was blocked.
//
// Enforcement depends on the job's network mode. With network: none (the default
// for checks) the container has no network at all and the proxy is not offered.
// With network: registry the proxy is the only sanctioned route; a program that
// ignores proxy variables can still reach the network in a bridged container,
// which is why paid hosts are also checked by the AI replay server and why the
// agent image runs with egress off at the container level (docs/sandbox.md).
package egress

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/local-ci/src/internal/report"
)

// Policy decides per host.
type Policy struct {
	Allow     []string // registry allowlist; "*" allows everything (network: open)
	Paid      []string // paid API hosts; always recorded
	AllowPaid bool     // true only inside an enabled eval job
	// Local maps a host:port the job uses to where the proxy dials instead: the AI
	// replay server, which the job knows by the host's name inside a container.
	// Nothing else on that host is reachable through it.
	Local map[string]string
}

// Match reports whether host matches a pattern list. A pattern may start with
// "*." or contain one "*" segment (bedrock-runtime.*.amazonaws.com).
func Match(host string, patterns []string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, p := range patterns {
		p = strings.ToLower(p)
		switch {
		case p == "*" || p == host:
			return true
		case strings.HasPrefix(p, "*."):
			if strings.HasSuffix(host, p[1:]) {
				return true
			}
		case strings.Contains(p, "*"):
			pre, suf, _ := strings.Cut(p, "*")
			if strings.HasPrefix(host, pre) && strings.HasSuffix(host, suf) && len(host) > len(pre)+len(suf) {
				return true
			}
		}
	}
	return false
}

// Decide returns whether host may be reached and whether it is a paid host.
func (p Policy) Decide(host string) (allowed, paid bool) {
	paid = Match(host, p.Paid)
	if paid {
		return p.AllowPaid, true
	}
	return Match(host, p.Allow), false
}

// Proxy is a CONNECT + plain-HTTP forward proxy with per-job policies.
type Proxy struct {
	mu       sync.Mutex
	events   []report.EgressEvent
	policies map[string]Policy // keyed by proxy username (the job token)
	ln       net.Listener
	// Default applies to requests with no or unknown token; nil refuses them.
	// The sandbox proxy uses it, since its only client is the sandbox network.
	Default *Policy
	srv     *http.Server
	Dial    func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Start listens on addr ("127.0.0.1:0" for an ephemeral port).
func Start(addr string) (*Proxy, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	p := &Proxy{ln: ln, policies: map[string]Policy{}}
	d := &net.Dialer{Timeout: 15 * time.Second}
	p.Dial = d.DialContext
	p.srv = &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = p.srv.Serve(ln) }()
	return p, nil
}

// Addr is the listen address.
func (p *Proxy) Addr() string { return p.ln.Addr().String() }

// Register sets the policy for a job token; jobs authenticate with the token as
// proxy username so one proxy serves concurrent jobs with different policies.
func (p *Proxy) Register(token string, pol Policy) {
	p.mu.Lock()
	p.policies[token] = pol
	p.mu.Unlock()
}

// Events returns recorded events for job (all when job is "").
func (p *Proxy) Events(job string) []report.EgressEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []report.EgressEvent
	for _, e := range p.events {
		if job == "" || e.Job == job {
			out = append(out, e)
		}
	}
	return out
}

// Close stops the proxy.
func (p *Proxy) Close() error { return p.srv.Close() }

func (p *Proxy) record(e report.EgressEvent) {
	p.mu.Lock()
	// Keep one event per (job, host, allowed) so a retry loop cannot bloat the record.
	for _, x := range p.events {
		if x.Job == e.Job && x.Host == e.Host && x.Allowed == e.Allowed {
			p.mu.Unlock()
			return
		}
	}
	p.events = append(p.events, e)
	p.mu.Unlock()
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, _, _ := r.BasicAuth()
	if token == "" {
		if u, _, ok := parseProxyAuth(r.Header.Get("Proxy-Authorization")); ok {
			token = u
		}
	}
	p.mu.Lock()
	pol, known := p.policies[token]
	if !known && p.Default != nil {
		pol, known = *p.Default, true
		if token == "" {
			token = "sandbox"
		}
	}
	p.mu.Unlock()
	host := r.URL.Hostname()
	if r.Method == http.MethodConnect {
		host, _, _ = net.SplitHostPort(r.Host)
	}
	if !known {
		http.Error(w, "local-ci egress: unknown job token", http.StatusProxyAuthRequired)
		return
	}
	target := r.URL.Host
	if r.Method == http.MethodConnect {
		target = r.Host
	}
	if addr, ok := pol.Local[target]; ok {
		p.pass(w, r, addr)
		return
	}
	allowed, paid := pol.Decide(host)
	ev := report.EgressEvent{Job: token, Host: host, Allowed: allowed, Paid: paid}
	if !allowed {
		ev.Reason = "not on the registry allowlist"
		if paid {
			ev.Reason = "paid API host; tests must use recordings, mocks or the local model (local-ci explain egress)"
		}
		p.record(ev)
		http.Error(w, "local-ci egress blocked: "+host+": "+ev.Reason, http.StatusForbidden)
		return
	}
	p.record(ev)
	p.pass(w, r, target)
}

// pass sends an allowed request on to addr.
func (p *Proxy) pass(w http.ResponseWriter, r *http.Request, addr string) {
	if r.Method == http.MethodConnect {
		p.tunnel(w, r, addr)
		return
	}
	r.URL.Host = addr
	r.RequestURI = ""
	r.Header.Del("Proxy-Authorization")
	tr := &http.Transport{DialContext: p.Dial}
	resp, err := tr.RoundTrip(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, addr string) {
	up, err := p.Dial(r.Context(), "tcp", addr)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		up.Close()
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	client, _, err := hj.Hijack()
	if err != nil {
		up.Close()
		return
	}
	go func() { _, _ = io.Copy(up, client); up.Close() }()
	go func() { _, _ = io.Copy(client, up); client.Close() }()
}

func parseProxyAuth(h string) (user, pass string, ok bool) {
	const prefix = "Basic "
	if !strings.HasPrefix(h, prefix) {
		return "", "", false
	}
	r := &http.Request{Header: http.Header{"Authorization": {h}}}
	return r.BasicAuth()
}
