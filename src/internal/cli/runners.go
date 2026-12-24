package cli

import (
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
)

func cmdRunners(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use: "runners", Short: "Your own runners for GitHub Actions: where they serve, their pools, and safe workflows",
		Long: `runners keeps the places your own CI runners serve and the pools of runners for them,
starts them when jobs wait, and checks workflows for jobs a stranger could send to your
computer.

What it keeps is yours, not the project's: a cloned repository cannot change it.`,
	}
	c.AddCommand(runnersConnect(g), runnersConnections(g), runnersDisconnect(g), runnersPool(g), runnersPools(g), runnersVM(g), runnersImport(g), runnersPause(g), runnersResume(g), runnersScale(g), runnersUp(g), runnersStatus(g), runnersList(g), runnersLogs(g), runnersEvents(g), runnersClean(g), runnersCheck(g), runnersDoctor(g), runnersSnippet(g))
	return c
}

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// connectionName is what a place is called when nobody says: the last part of its name.
func connectionName(place string) string {
	return strings.Trim(notName.ReplaceAllString(strings.ToLower(place[strings.LastIndex(place, "/")+1:]), "-"), "-")
}

func runnersConnect(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "connect", Short: "Add a place that hands out jobs"}
	var conn fleet.Connection
	var org, dry bool
	gh := &cobra.Command{
		Use: "github <OWNER/NAME>", Short: "Add a private GitHub repository, or an organisation with --org",
		Long: `github adds a private repository, or an organisation, after asking GitHub whether the
token may manage its runners. A public repository is refused, because anyone could
run code on this computer with a pull request.

Only where the token is gets kept, never the token.`,
		Example: "  probaci runners connect github acme/widgets\n  probaci runners connect github acme --org --token-from keychain:acme-runners",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			conn.Platform = "github"
			if org {
				conn.Org = args[0]
			} else {
				conn.Repo = args[0]
			}
			if conn.Name == "" {
				conn.Name = connectionName(args[0])
			}
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			if err := s.Connect(conn); err != nil { // before anything is asked of GitHub
				return exitcode.New(exitcode.Usage, "%v", err)
			}
			client, err := fleet.OnGitHub(conn)
			if err != nil {
				return err
			}
			if err := client.Usable(cc.Context(), conn); err != nil {
				return err
			}
			if !dry {
				if err := fleet.Update(cc.Context(), func(s *fleet.Setup) error { return s.Connect(conn) }); err != nil {
					return err
				}
			}
			return printer(g).Emit(map[string]any{"connection": conn, "dry_run": dry}, func(w io.Writer) {
				fmt.Fprintf(w, "%s %s as %s; its token stays in %s\n", did(dry, "connect", "connected"), conn.Place(), conn.Name, conn.Token)
			})
		},
	}
	gh.Flags().StringVar(&conn.Token, "token-from", "gh", "where the token is: gh, env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD")
	gh.Flags().StringVar(&conn.Name, "name", "", "what to call it (default: the last part of its name)")
	gh.Flags().StringVar(&conn.API, "api-url", "", "API address of a GitHub Enterprise server (https://HOST/api/v3)")
	gh.Flags().BoolVar(&org, "org", false, "it is an organisation, not a repository")
	gh.Flags().BoolVar(&dry, "dry-run", false, "ask GitHub, but keep nothing")
	c.AddCommand(gh)
	return c
}

func did(dry bool, would, done string) string {
	if dry {
		return "would " + would
	}
	return done
}

func columns(w io.Writer, rows func(io.Writer)) {
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	rows(t)
	_ = t.Flush()
}

func runnersConnections(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "connections", Short: "List the places, and whether each token still works",
		Example: "  probaci runners connections --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			type row struct {
				fleet.Connection
				Usable  bool   `json:"usable"`
				Problem string `json:"problem,omitempty"`
			}
			rows := []row{}
			for _, conn := range s.Connections {
				client, err := fleet.OnGitHub(conn)
				if err == nil {
					err = client.Usable(c.Context(), conn)
				}
				one := row{Connection: conn, Usable: err == nil}
				if err != nil {
					one.Problem = err.Error()
				}
				rows = append(rows, one)
			}
			bad := 0
			err = printer(g).Emit(map[string]any{"connections": rows}, func(w io.Writer) {
				if len(rows) == 0 {
					fmt.Fprintln(w, "none yet; probaci runners connect github OWNER/NAME adds one")
				}
				columns(w, func(w io.Writer) {
					for _, r := range rows {
						state := "ok"
						if !r.Usable {
							state = r.Problem
						}
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Name, r.Place(), r.Token, state)
					}
				})
			})
			for _, r := range rows {
				if !r.Usable {
					bad++
				}
			}
			if err == nil && bad > 0 {
				return codeErr{code: exitcode.CheckFailed}
			}
			return err
		},
	}
}

func runnersDisconnect(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "disconnect <name>", Short: "Remove a place that has no pool; nothing changes at GitHub",
		Example: "  probaci runners disconnect widgets",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if err := fleet.Update(c.Context(), func(s *fleet.Setup) error { return s.Disconnect(args[0]) }); err != nil {
				return err
			}
			return printer(g).Emit(map[string]string{"disconnected": args[0]}, func(w io.Writer) { fmt.Fprintln(w, "disconnected", args[0]) })
		},
	}
}

func runnersPool(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "pool", Short: "Add or remove a pool of runners"}
	var p fleet.Pool
	var dry, understood bool
	add := &cobra.Command{
		Use: "add <name>", Short: "Describe a pool: where jobs run, how many at once, and their limits",
		Long: `add describes a pool of equal runners. Each job gets a new VM or container; a VM keeps a
job further from this computer than a container does. Without --backend it is a VM
where vmpal is installed, else a container.`,
		Example: "  probaci runners pool add fast --on widgets --max 2\n  probaci runners pool add big --on widgets --backend vm --cpus 4 --memory 16g --labels linux,arm64,big",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			p.Name = args[0]
			if p.Backend == "" {
				p.Backend = "container"
				if _, err := exec.LookPath("vmpal"); err == nil {
					p.Backend = "vm"
				}
			}
			if p.Backend == "host" && !understood {
				return exitcode.New(exitcode.Usage, "with --backend host a job runs as you, with your files and keys; add --i-understand if that is what you want")
			}
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			if err := s.AddPool(p); err != nil {
				return exitcode.New(exitcode.Usage, "%v", err)
			}
			if !dry {
				if err := fleet.Update(cc.Context(), func(s *fleet.Setup) error { return s.AddPool(p) }); err != nil {
					return err
				}
			}
			made := s.Pools[len(s.Pools)-1]
			return printer(g).Emit(map[string]any{"pool": made, "dry_run": dry}, func(w io.Writer) {
				fmt.Fprintf(w, "%s %s: %d to %d runners in a %s for %s, labels %s\n", did(dry, "add", "added"), made.Name, made.Min, made.Max, made.Backend, made.On, strings.Join(made.Labels, ", "))
			})
		},
	}
	f := add.Flags()
	f.StringVar(&p.On, "on", "", "the connection it serves")
	f.StringVar(&p.Backend, "backend", "", "where jobs run: vm, container or host")
	f.StringSliceVar(&p.Labels, "labels", nil, "labels a job asks for (self-hosted is always one)")
	f.IntVar(&p.Min, "min", 0, "how many wait for work")
	f.IntVar(&p.Max, "max", 1, "how many run at once")
	f.IntVar(&p.CPUs, "cpus", 2, "processors for each")
	f.StringVar(&p.Memory, "memory", "8g", "memory for each")
	f.StringVar(&p.Image, "image", "", "container image with GitHub's runner, as NAME@sha256:… (default: GitHub's own)")
	f.StringVar(&p.VM, "vm", "", "the VM to clone for each job (default: "+fleet.BaseVM+")")
	f.StringVar(&p.Timeout, "timeout", "3h", "the longest a job may take")
	f.BoolVar(&understood, "i-understand", false, "jobs may run directly on this computer (--backend host)")
	f.BoolVar(&dry, "dry-run", false, "say what would be added")
	_ = add.MarkFlagRequired("on")
	remove := &cobra.Command{
		Use: "remove <name>", Short: "Remove a pool",
		Example: "  probaci runners pool remove fast",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if err := fleet.Update(cc.Context(), func(s *fleet.Setup) error { return s.RemovePool(args[0]) }); err != nil {
				return err
			}
			return printer(g).Emit(map[string]string{"removed": args[0]}, func(w io.Writer) { fmt.Fprintln(w, "removed", args[0]) })
		},
	}
	c.AddCommand(add, remove)
	return c
}

func runnersPools(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "pools", Short: "List the pools",
		Example: "  probaci runners pools",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			pools := append([]fleet.Pool{}, s.Pools...)
			return printer(g).Emit(map[string]any{"pools": pools}, func(w io.Writer) {
				if len(pools) == 0 {
					fmt.Fprintln(w, "none yet; probaci runners pool add NAME --on CONNECTION adds one")
				}
				columns(w, func(w io.Writer) {
					for _, p := range pools {
						state := "on"
						if p.Paused {
							state = "paused"
						}
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d to %d\t%d cpus, %s, %s\t%s\n", p.Name, p.On, p.Backend, state, p.Min, p.Max, p.CPUs, p.Memory, p.Timeout, strings.Join(p.Labels, ","))
					}
				})
			})
		},
	}
}

func runnersList(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "list [connection]", Short: "List every runner registered at your places, probaci's and others",
		Example: "  probaci runners list widgets --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			from := s.Connections
			if len(args) == 1 {
				one, ok := s.Connection(args[0])
				if !ok {
					return exitcode.New(exitcode.Usage, "there is no connection %q", args[0])
				}
				from = []fleet.Connection{one}
			}
			type row struct {
				On string `json:"on"`
				fleet.Runner
			}
			rows := []row{}
			for _, conn := range from {
				client, err := fleet.OnGitHub(conn)
				if err != nil {
					return err
				}
				got, err := client.Runners(c.Context(), conn)
				if err != nil {
					return err
				}
				for _, r := range got {
					rows = append(rows, row{On: conn.Name, Runner: r})
				}
			}
			return printer(g).Emit(map[string]any{"runners": rows}, func(w io.Writer) {
				if len(rows) == 0 {
					fmt.Fprintln(w, "no runners are registered")
				}
				columns(w, func(w io.Writer) {
					for _, r := range rows {
						state, whose := r.Status, "not probaci's"
						if r.Busy {
							state = "busy"
						}
						if r.Ours {
							whose = "probaci's"
						}
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.On, state, r.OS, whose, strings.Join(r.Labels, ","))
					}
				})
			})
		},
	}
}

func runnersCheck(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "check [path]", Short: "Check workflows for jobs a fork could send to your own runners",
		Long: `check reads .github/workflows and reports, for each job that can reach a runner of your
own: no condition that keeps a fork's pull request away, labels no pool of yours has,
no time limit, and calls to workflows elsewhere. It knows the usual forms of the condition and reports any other.
The first two make it exit 1.`,
		Example: "  probaci runners check\n  probaci runners check ../widgets --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			rep, err := fleet.CheckWorkflows(pathArg(args), s.Pools)
			if err != nil {
				return err
			}
			problems := 0
			for _, f := range rep.Findings {
				if f.Problem {
					problems++
				}
			}
			err = printer(g).Emit(rep, func(w io.Writer) {
				for _, f := range rep.Findings {
					word := "warning"
					if f.Problem {
						word = "PROBLEM"
					}
					fmt.Fprintf(w, "%s  %s:%d  job %s: %s\n", word, f.File, f.Line, f.Job, f.Text)
				}
				fmt.Fprintf(w, "read %d workflow file(s); %d job(s) can reach a runner of your own; %d problem(s)\n", rep.Files, rep.Jobs, problems)
			})
			if err == nil && problems > 0 {
				return codeErr{code: exitcode.CheckFailed}
			}
			return err
		},
	}
}

func runnersSnippet(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "snippet <pool>", Short: "Print a workflow job that uses a pool and keeps forks away",
		Example: "  probaci runners snippet fast",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			for _, p := range s.Pools {
				if p.Name == args[0] {
					text := fleet.Snippet(p)
					return printer(g).Emit(map[string]string{"workflow": text}, func(w io.Writer) { fmt.Fprint(w, text) })
				}
			}
			return exitcode.New(exitcode.Usage, "there is no pool %q", args[0])
		},
	}
}
