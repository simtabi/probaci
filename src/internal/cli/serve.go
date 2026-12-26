package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/output"
	"github.com/simtabi/probaci/src/internal/web"
)

func cmdServe(g *globals) *cobra.Command {
	var addr string
	var port int
	var noOpen, readOnly, remote, manage bool
	var hosts []string
	c := &cobra.Command{
		Use:     "serve [path...]",
		Aliases: []string{"ui"},
		Short:   "Open the web UI: start runs, watch them, and read earlier ones",
		Long: `Open the web UI on this machine: start a run, watch it, and read earlier runs,
the configuration and the environment checks. It uses the same configuration and
the same records as "probaci run", and needs nothing from the network.

It listens on 127.0.0.1 only, on port 7844 or the next free one. The address it
prints signs in one browser, once. To use it on another machine, tunnel:

  ssh -L 7844:127.0.0.1:7844 <host>

--allow-remote lifts that: --addr can then be any address of this machine. Whoever
opens the printed address first can start this project's jobs, and what they see and
send crosses the network unencrypted, so prefer the tunnel or put a proxy with TLS in
front and name it with --allow-host.

GET /healthz answers "probaci" to a request that has the health_token of the --json
document in the header X-Probaci-Token, and 401 to any other.

A browser opens by itself when a person starts this in a terminal; --no-open or
PROBACI_NO_BROWSER=1 turns that off. With --json it prints the address as one
JSON document and then serves.`,
		Example: "  probaci serve\n  probaci serve ../api ../web --read-only",
		RunE: func(c *cobra.Command, args []string) error {
			chosen := c.Flags().Changed("port")
			if host, p, err := net.SplitHostPort(addr); err == nil {
				if chosen {
					return exitcode.New(exitcode.Usage, "--addr %s already has a port; leave --port out", addr)
				}
				if port, err = strconv.Atoi(p); err != nil {
					return exitcode.New(exitcode.Usage, "--addr %s: the port must be a number", addr)
				}
				addr, chosen = host, true
			}
			if !web.Loopback(addr) {
				if !remote {
					return exitcode.New(exitcode.Usage, "--addr %q can be reached from other machines; use 127.0.0.1 and an SSH tunnel, or --allow-remote to mean it (see --help)", addr)
				}
				fmt.Fprintln(c.ErrOrStderr(), "warning: other machines can reach this server, without encryption, and whoever opens its address first can run this project's jobs as you")
			}
			if len(hosts) > 0 && !remote {
				return exitcode.New(exitcode.Usage, "--allow-host needs --allow-remote")
			}
			if manage && (readOnly || remote) {
				return exitcode.New(exitcode.Usage, "--manage-runners does not go with --read-only or --allow-remote")
			}
			if port < 0 || port > 65535 {
				return exitcode.New(exitcode.Usage, "the port must be from 0 to 65535")
			}
			projects, err := projectRoots(args)
			if err != nil {
				return err
			}
			ln, err := web.Listen(addr, port, chosen)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			srv, err := web.New(ln, web.Options{Projects: projects, ReadOnly: readOnly, ManageRunners: manage, Hosts: hosts, Health: checkRunners})
			if err != nil {
				ln.Close()
				return err
			}
			out := c.OutOrStdout()
			if g.json {
				b, err := json.Marshal(map[string]any{"url": srv.URL(), "address": ln.Addr().String(), "port": ln.Addr().(*net.TCPAddr).Port, "projects": projects, "read_only": readOnly, "health_token": srv.HealthToken()})
				if err != nil {
					return err
				}
				fmt.Fprintln(out, string(b))
			} else {
				if at := ln.Addr().(*net.TCPAddr).Port; port != 0 && at != port {
					fmt.Fprintf(out, "port %d is in use, so this is on port %d\n", port, at)
				}
				fmt.Fprintf(out, "probaci is at %s\nThe address signs in one browser, once. Press Ctrl-C to stop.\n", srv.URL())
				if !noOpen && browserAllowed(os.Getenv, output.IsTerminal(os.Stdout), runtime.GOOS) {
					if err := openBrowser(srv.URL()); err != nil {
						fmt.Fprintln(c.ErrOrStderr(), "no browser could be opened; open the address yourself")
					}
				}
			}
			return srv.Serve(c.Context())
		},
	}
	c.Flags().StringVar(&addr, "addr", "127.0.0.1", "address of this machine to listen on, or address:port")
	c.Flags().IntVar(&port, "port", web.DefaultPort, "port to listen on; a port given here is not replaced when it is taken")
	c.Flags().BoolVar(&noOpen, "no-open", false, "do not open a browser")
	c.Flags().BoolVar(&remote, "allow-remote", false, "accept an --addr that other machines can reach (no encryption)")
	c.Flags().StringArrayVar(&hosts, "allow-host", nil, "with --allow-remote, another name the server is reached by, as a proxy's; repeat for more")
	c.Flags().BoolVar(&readOnly, "read-only", false, "show runs, but do not start or stop anything")
	c.Flags().BoolVar(&manage, "manage-runners", false, "let the pages pause, resize and add pools of your own runners")
	return c
}

// projectRoots turns the paths into project folders. One without a config is kept:
// the page says what is missing.
func projectRoots(args []string) ([]string, error) {
	if len(args) == 0 {
		args = []string{"."}
	}
	var out []string
	for _, a := range args {
		abs, err := filepath.Abs(a)
		if err != nil {
			return nil, exitcode.New(exitcode.Usage, "%v", err)
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return nil, exitcode.New(exitcode.Usage, "%s is not a folder", a)
		}
		if _, root, err := config.Find(abs); err == nil {
			abs = root
		}
		if !slices.Contains(out, abs) {
			out = append(out, abs)
		}
	}
	return out, nil
}

// browserAllowed says whether a person is there to look at a browser.
func browserAllowed(getenv func(string) string, tty bool, goos string) bool {
	if !tty || getenv("CI") != "" || getenv("PROBACI_NO_BROWSER") != "" {
		return false
	}
	if goos == "darwin" || goos == "windows" {
		return true
	}
	return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}

func openBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
	return exec.Command("xdg-open", url).Start()
}
