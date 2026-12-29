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
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/simtabi/probaci/src/internal/listen"
	"github.com/simtabi/probaci/src/internal/report"
)

// Policy decides per host.
type Policy struct {
	// Allow is the registry allowlist. "*" allows everything else too (network: open)
	// except this machine itself and its link-local addresses, which must be named.
	Allow []string
	Paid  []string // paid API hosts; always recorded
	// Deprecated: nothing sets it. An eval job reaches its provider through the AI
	// proxy, which counts what it spends.
	AllowPaid bool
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

// named reports whether a pattern other than "*" allows host.
func (p Policy) named(host string) bool {
	return Match(host, slices.DeleteFunc(slices.Clone(p.Allow), func(a string) bool { return a == "*" }))
}

// errInward is a connection that would reach the machine the proxy runs on.
var errInward = errors.New("this address is the machine that runs probaci, or link-local; a job reaches it only if runner.registry_allowlist names it")

// outward refuses a connection to this machine once the name is resolved, so a name
// that stands for a local address gains nothing.
func outward(_, addr string, _ syscall.RawConn) error {
	at, err := netip.ParseAddrPort(addr)
	if err != nil {
		return err
	}
	if ip := at.Addr().Unmap(); ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
		return errInward
	}
	return nil
}

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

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
	Dial    dialFunc
	plain   *http.Transport
	// The same for a host that only "*" allows.
	dialOut  dialFunc
	plainOut *http.Transport
	tunnels  map[net.Conn]bool // both ends of each; nil once the proxy is closed
}

// Start listens on addr ("127.0.0.1:0" for an ephemeral port).
func Start(addr string) (*Proxy, error) {
	lns, err := listen.Open(addr)
	if err != nil {
		return nil, err
	}
	p := &Proxy{ln: lns[0], policies: map[string]Policy{}, tunnels: map[net.Conn]bool{}}
	d := &net.Dialer{Timeout: 15 * time.Second}
	p.Dial = d.DialContext
	p.dialOut = (&net.Dialer{Timeout: d.Timeout, Control: outward}).DialContext
	transport := func(dial dialFunc) *http.Transport {
		// Without compression of its own, what the server sent is what the job gets.
		return &http.Transport{DialContext: dial, DisableCompression: true, IdleConnTimeout: time.Minute}
	}
	p.plain = transport(func(ctx context.Context, network, addr string) (net.Conn, error) { return p.Dial(ctx, network, addr) })
	p.plainOut = transport(p.dialOut)
	p.srv = &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
	for _, ln := range lns {
		go func() { _ = p.srv.Serve(ln) }()
	}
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

// Close stops the proxy and ends the tunnels through it, which the server no longer knows.
func (p *Proxy) Close() error {
	err := p.srv.Close()
	p.plain.CloseIdleConnections()
	p.plainOut.CloseIdleConnections()
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.tunnels {
		c.Close()
	}
	p.tunnels = nil
	return err
}

// hold remembers the ends of a tunnel for Close, or says that it has been.
func (p *Proxy) hold(ends ...net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tunnels == nil {
		return false
	}
	for _, c := range ends {
		p.tunnels[c] = true
	}
	return true
}

func (p *Proxy) release(ends ...net.Conn) {
	for _, c := range ends {
		c.Close()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range ends {
		delete(p.tunnels, c)
	}
}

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
	// An Authorization header is for the server the request goes to.
	token, _, _ := parseProxyAuth(r.Header.Get("Proxy-Authorization"))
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
		// git and .NET send their name only once they are asked for it this way.
		w.Header().Set("Proxy-Authenticate", `Basic realm="probaci"`)
		http.Error(w, "probaci egress: unknown job token", http.StatusProxyAuthRequired)
		return
	}
	target := r.URL.Host
	if r.Method == http.MethodConnect {
		target = r.Host
	}
	if addr, ok := pol.Local[target]; ok {
		p.pass(w, r, addr, true)
		return
	}
	allowed, paid := pol.Decide(host)
	ev := report.EgressEvent{Job: token, Host: host, Allowed: allowed, Paid: paid}
	if !allowed {
		ev.Reason = "not on the registry allowlist"
		if paid {
			ev.Reason = "paid API host; tests must use recordings, mocks or the local model (probaci explain egress)"
		}
		p.record(ev)
		http.Error(w, "probaci egress blocked: "+host+": "+ev.Reason, http.StatusForbidden)
		return
	}
	p.record(ev)
	p.pass(w, r, target, pol.named(host))
}

// refused answers a request whose connection was not made.
func refused(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	if errors.Is(err, errInward) {
		code = http.StatusForbidden
	}
	http.Error(w, "probaci egress: "+err.Error(), code)
}

// pass sends an allowed request on to addr, which may be this machine if it is named.
func (p *Proxy) pass(w http.ResponseWriter, r *http.Request, addr string, named bool) {
	dial, plain := p.Dial, p.plain
	if !named {
		dial, plain = p.dialOut, p.plainOut
	}
	if r.Method == http.MethodConnect {
		p.tunnel(w, r, addr, dial)
		return
	}
	r.URL.Host = addr
	r.RequestURI = ""
	r.Header.Del("Proxy-Authorization")
	resp, err := plain.RoundTrip(r)
	if err != nil {
		refused(w, err)
		return
	}
	defer resp.Body.Close()
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, addr string, dial dialFunc) {
	up, err := dial(r.Context(), "tcp", addr)
	if err != nil {
		refused(w, err)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		up.Close()
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	client, early, err := hj.Hijack()
	if err != nil {
		up.Close()
		return
	}
	if !p.hold(up, client) {
		up.Close()
		client.Close()
		return
	}
	go func() {
		defer p.release(up, client)
		var both sync.WaitGroup
		both.Go(func() { oneWay(up, early.Reader) }) // which has what came with the request
		both.Go(func() { oneWay(client, up) })
		both.Wait()
	}()
}

// oneWay copies until from has nothing more, and tells to so. The other direction goes on.
func oneWay(to net.Conn, from io.Reader) {
	_, _ = io.Copy(to, from)
	if half, ok := to.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
		return
	}
	to.Close()
}

func parseProxyAuth(h string) (user, pass string, ok bool) {
	const prefix = "Basic "
	if !strings.HasPrefix(h, prefix) {
		return "", "", false
	}
	r := &http.Request{Header: http.Header{"Authorization": {h}}}
	return r.BasicAuth()
}
