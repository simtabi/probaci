package web

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
)

// DefaultPort is where serve listens unless told otherwise.
const DefaultPort = 7844

const portAttempts = 20

// Listen binds host:port. When the user did not choose the port and it is taken,
// it tries the next ones; a chosen port that is taken is an error, because
// something else would answer where the user is told to look.
func Listen(host string, port int, chosen bool) (net.Listener, error) {
	last := port
	if !chosen && port != 0 {
		last = port + portAttempts - 1
	}
	for p := port; ; p++ {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		switch {
		case err == nil:
			return ln, nil
		case !inUse(err):
			return nil, err
		case chosen:
			return nil, fmt.Errorf("port %d is in use; choose another with --port, or leave --port out to take a free one", p)
		case p == last:
			return nil, fmt.Errorf("ports %d to %d are all in use; choose one with --port", port, last)
		}
	}
}

func inUse(err error) bool {
	// Windows reports WSAEADDRINUSE, which is not EADDRINUSE.
	return errors.Is(err, syscall.EADDRINUSE) || strings.Contains(strings.ToLower(err.Error()), "only one usage of each socket address")
}

// Loopback reports whether host can be reached from this machine only.
func Loopback(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// reachable is the address to open: a server on every address names one of them.
func reachable(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsUnspecified() {
		return addr.String()
	}
	for _, own := range ownAddresses() {
		if !own.IsLoopback() {
			return net.JoinHostPort(own.String(), port)
		}
	}
	return net.JoinHostPort("127.0.0.1", port)
}

func ownAddresses() []net.IP {
	all, _ := net.InterfaceAddrs()
	var out []net.IP
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.IP)
		}
	}
	return out
}

// allowedHosts are the Host headers answered: this machine's names at the bound
// port, and the names someone gave, with that port or their own. A page elsewhere that points its own name at 127.0.0.1 still sends that
// name, and is refused.
func allowedHosts(addr net.Addr, more []string) []string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return nil
	}
	hosts := []string{net.JoinHostPort("127.0.0.1", port), net.JoinHostPort("localhost", port), net.JoinHostPort("::1", port), net.JoinHostPort(host, port)}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		for _, own := range ownAddresses() {
			hosts = append(hosts, net.JoinHostPort(own.String(), port))
		}
	}
	for _, m := range more {
		hosts = append(hosts, m)
		if _, _, err := net.SplitHostPort(m); err != nil {
			hosts = append(hosts, net.JoinHostPort(m, port))
		}
	}
	if port == "80" { // browsers leave out the usual port
		hosts = append(hosts, "127.0.0.1", "localhost", "[::1]")
	}
	return hosts
}
