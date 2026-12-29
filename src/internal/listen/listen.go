// Package listen opens the ports of the servers that jobs talk to.
package listen

import "net"

// anyPort asks for a free port on every address.
const anyPort = "0.0.0.0:0"

// Open listens on addr. For a free port on every address it holds the same port on
// the loopback address as well: macOS lets another program take that one from under a
// listener on every address, and what is on this machine would then talk to it.
func Open(addr string) ([]net.Listener, error) {
	if addr == anyPort {
		if loop, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
			_, port, _ := net.SplitHostPort(loop.Addr().String())
			if every, err := net.Listen("tcp", net.JoinHostPort("0.0.0.0", port)); err == nil {
				return []net.Listener{every, loop}, nil
			}
			// Linux refuses the second listener, and every other program's too.
			_ = loop.Close()
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return []net.Listener{ln}, nil
}
