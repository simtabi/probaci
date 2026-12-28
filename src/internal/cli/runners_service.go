package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/service"
)

// serviceHere is what starts programs on this computer; a test puts another in its place.
var serviceHere = func() (service.Manager, error) {
	file, err := fleet.File()
	if err != nil {
		return service.Manager{}, err
	}
	m, err := service.Here(runtime.GOOS, filepath.Dir(file))
	if err != nil {
		return m, exitcode.New(exitcode.Environment, "%v", err)
	}
	return m, nil
}

// serviceStart is how long a service that was installed may take to say that it runs.
var serviceStart = 15 * time.Second

func runnersService(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use: "service", Short: "Have this computer keep probaci runners up running, also after a restart",
		Long: `service has this computer start probaci runners up when you log in, and again a minute
after it fails. macOS does that with launchd, Linux with systemd, Windows with the Task
Scheduler. It is yours alone and needs no more rights than you have.`,
		Example: "  probaci runners service install\n  probaci runners service status",
	}
	c.AddCommand(serviceInstall(g), serviceUninstall(g), serviceStatus(g))
	return c
}

// serviceEnv are the variables that decide what probaci finds and reaches. Others may hold a
// secret, and a description of a service is a file that other programs read.
var serviceEnv = []string{"PATH", "PROBACI_CONFIG_DIR", "PROBACI_LOG_DIR", "PROBACI_CACHE_DIR", "PROBACI_RUNTIME", "DOCKER_HOST", "DOCKER_CONTEXT", "GH_CONFIG_DIR", "SSL_CERT_FILE", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY"}

// serviceUnit is what is to be started, or why that would not work.
func serviceUnit(goos string) (service.Unit, []string, error) {
	u := service.Unit{Env: map[string]string{}}
	setup, err := fleet.Load()
	if err != nil {
		return u, nil, err
	}
	if len(setup.Pools) == 0 {
		return u, nil, exitcode.New(exitcode.Usage, "there is no pool yet, so there is nothing to keep running; probaci runners pool add NAME --on CONNECTION adds one")
	}
	notes := []string{}
	for _, p := range setup.Pools {
		if why := setup.Obstacle(p); why != "" {
			return u, nil, exitcode.New(exitcode.Usage, "pool %s cannot be served: %s", p.Name, why)
		}
	}
	for _, c := range setup.Connections {
		switch {
		case !slices.ContainsFunc(setup.Pools, func(p fleet.Pool) bool { return p.On == c.Name }): // its token is not used
		case strings.HasPrefix(c.Token, "env:"):
			return u, nil, exitcode.New(exitcode.Usage, "the token of %s is in the variable %s, which only your terminal has; keep it elsewhere, then disconnect %s and connect it again with --token-from keychain:NAME or op://VAULT/ITEM/FIELD", c.Name, strings.TrimPrefix(c.Token, "env:"), c.Name)
		case strings.HasPrefix(c.Token, "op://"):
			notes = append(notes, "1Password has to be unlocked for the token of "+c.Name)
		}
	}
	if u.Program, err = os.Executable(); err != nil {
		return u, nil, exitcode.New(exitcode.Environment, "find this program: %v", err)
	}
	for _, name := range serviceEnv {
		value, ok := os.LookupEnv(name)
		if !ok || value == "" {
			continue
		}
		if strings.HasSuffix(name, "_PROXY") && strings.Contains(value, "@") && name != "NO_PROXY" {
			return u, nil, exitcode.New(exitcode.Usage, "%s names an account, and the description of a service is a file that other programs can read, so its password would be there too", name)
		}
		if goos == "windows" {
			if strings.HasPrefix(name, "PROBACI_") {
				notes = append(notes, name+" counts for the service only if it is set for your account, not just in this terminal")
			}
			continue
		}
		u.Env[name] = value
	}
	dir, err := fleet.Dir()
	if err != nil {
		return u, nil, err
	}
	u.Log = filepath.Join(dir, "service.log")
	return u, notes, os.MkdirAll(dir, 0o700)
}

// endService asks the probaci runners up of the service to end, and waits for its jobs.
func endService(cc *cobra.Command, st fleet.Status) error {
	if !st.Running() || !st.Service {
		return nil
	}
	busy := 0
	for _, r := range st.Runners {
		if r.Stage == "busy" {
			busy++
		}
	}
	if err := fleet.AskDown(); err != nil {
		return err
	}
	fmt.Fprintf(cc.ErrOrStderr(), "waiting for the probaci runners up of the service to end; %d job(s) are running\n", busy)
	ctx, stop := signal.NotifyContext(cc.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := untilEnded(ctx)
	if err == nil && st.Running() {
		return exitcode.New(exitcode.Cancelled, "it ends when its jobs are done; run this again then")
	}
	return err
}

func serviceInstall(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "install", Short: "Start probaci runners up now and whenever you log in",
		Long: `install starts probaci runners up now, whenever you log in, and again a minute after it
fails. Run it again after an update of probaci, after you moved the program, or to start
it after probaci runners down; running jobs finish first.

The service gets the PATH of this terminal and a few variables, never a token. A token
kept in a variable (--token-from env:NAME) is therefore refused.`,
		Example: "  probaci runners service install\n  probaci runners service install --dry-run",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			m, err := serviceHere()
			if err != nil {
				return err
			}
			u, notes, err := serviceUnit(m.OS)
			if err != nil {
				return err
			}
			if dry {
				return printer(g).Emit(map[string]any{"dry_run": true, "file": m.File, "text": m.Text(u), "notes": notes}, func(w io.Writer) {
					fmt.Fprintf(w, "would write %s:\n\n%s", m.File, m.Text(u))
				})
			}
			st, err := fleet.Last()
			if err != nil {
				return err
			}
			if st.Running() && !st.Service {
				return exitcode.New(exitcode.Usage, "probaci runners up is running in a terminal; end it there, or with probaci runners down, then run this again")
			}
			if err := endService(cc, st); err != nil {
				return err
			}
			if err := m.Install(cc.Context(), u); err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			st = fleet.Status{} // of the one that has ended
			for end := time.Now().Add(serviceStart); time.Now().Before(end) && (!st.Running() || !st.Service); {
				time.Sleep(200 * time.Millisecond)
				if st, err = fleet.Last(); err != nil {
					return err
				}
			}
			up := st.Running() && st.Service
			why := ""
			if events, _ := fleet.Events(1); !up && len(events) == 1 && events[0].Kind == "problem" {
				why = events[0].Text
			}
			err = printer(g).Emit(map[string]any{"installed": true, "running": up, "file": m.File, "problem": why, "notes": notes}, func(w io.Writer) {
				fmt.Fprintf(w, "installed %s\n", m.File)
				if up {
					fmt.Fprintln(w, "probaci runners up is running, and starts whenever you log in")
				}
				for _, n := range notes {
					fmt.Fprintln(w, "note: "+n)
				}
				if m.OS == "linux" {
					fmt.Fprintln(w, "note: to have it run before you log in and after you log out: sudo loginctl enable-linger $USER")
				}
			})
			if err == nil && !up {
				return exitcode.New(exitcode.Environment, "it is installed but does not run yet, and is tried again every minute%s", strings.TrimSuffix(": "+why, ": "))
			}
			return err
		},
	}
	dryRun(c, &dry)
	return c
}

func serviceUninstall(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "uninstall", Short: "Stop starting probaci runners up by itself, once its running jobs are done",
		Example: "  probaci runners service uninstall",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			m, err := serviceHere()
			if err != nil {
				return err
			}
			there := m.Installed() || m.Loaded(cc.Context())
			if there && !dry {
				st, err := fleet.Last()
				if err != nil {
					return err
				}
				if err := endService(cc, st); err != nil {
					return err
				}
				if err := m.Remove(cc.Context()); err != nil {
					return exitcode.New(exitcode.Environment, "%v", err)
				}
			}
			return printer(g).Emit(map[string]any{"was_installed": there, "dry_run": dry}, func(w io.Writer) {
				switch {
				case !there:
					fmt.Fprintln(w, "the service is not installed")
				case dry:
					fmt.Fprintf(w, "would remove %s, after the running jobs\n", m.File)
				default:
					fmt.Fprintf(w, "removed %s\n", m.File)
				}
			})
		},
	}
	dryRun(c, &dry)
	return c
}

func serviceStatus(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Say whether the service is installed, and whether its probaci runners up runs",
		Long: `status says whether the service is installed and running. It exits 4 when it is installed
and something keeps it from running.`,
		Example: "  probaci runners service status --json",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			c, err := serviceCheck(cc.Context())
			if err != nil {
				return err
			}
			m, err := serviceHere()
			if err != nil {
				return err
			}
			st, err := fleet.Last()
			if err != nil {
				return err
			}
			err = printer(g).Emit(map[string]any{"installed": m.Installed(), "running": st.Running() && st.Service, "file": m.File, "detail": c.Detail, "fix": c.Fix}, func(w io.Writer) {
				fmt.Fprintln(w, c.Detail)
				if c.Fix != "" {
					fmt.Fprintln(w, "fix: "+c.Fix)
				}
			})
			if err == nil && c.Status == "fail" {
				return codeErr{code: exitcode.Environment}
			}
			return err
		},
	}
}

// serviceCheck says how the service is doing.
func serviceCheck(ctx context.Context) (doctor.Check, error) {
	const again = "probaci runners service install"
	c := doctor.Check{Name: "service", Status: "ok"}
	m, err := serviceHere()
	if err != nil {
		return c, err
	}
	st, err := fleet.Last()
	if err != nil {
		return c, err
	}
	program := m.Program()
	_, missing := os.Stat(program)
	switch {
	case !m.Installed():
		c.Detail = "not installed, so probaci runners up does not start by itself; " + again + " changes that"
	case program == "" || errors.Is(missing, os.ErrNotExist):
		c.Status, c.Detail, c.Fix = "fail", "installed, but the program it starts is gone: "+program, again
	case !m.Loaded(ctx):
		c.Status, c.Detail, c.Fix = "fail", "installed, but this computer does not start it", again
	case st.Running() && st.Service:
		c.Detail = "installed and running since " + st.Started
	case st.Running():
		c.Detail = "installed; a probaci runners up in a terminal does its work now"
	default:
		c.Status, c.Detail, c.Fix = "warn", "installed, but not running; it starts at the next login", again
		if events, _ := fleet.Events(1); len(events) == 1 && events[0].Kind == "problem" {
			c.Status, c.Detail, c.Fix = "fail", "installed, but it fails, and is tried again every minute: "+events[0].Text, "put that right; it then starts by itself"
		}
	}
	return c, nil
}

func runnersUsage(g *globals) *cobra.Command {
	var days int
	c := &cobra.Command{
		Use: "usage", Short: "Add up the jobs your runners did, and what GitHub's would have cost",
		Long: `usage adds up the jobs that ended in the last days: how many, how long they took, how many
failed and how long they waited for a runner, by pool and by day. For jobs of github.com it adds what GitHub's own standard
runners would have cost, before the minutes that your plan includes.

The runners of Gitea and Forgejo do not say how a job ended, so those are counted apart.
How long a job waited is known for GitHub and GitLab only, and at GitHub only when up
looked while the job, or another of the same run, was running.`,
		Example: "  probaci runners usage\n  probaci runners usage --days 7 --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if days < 1 || days > 366 {
				return exitcode.New(exitcode.Usage, "--days needs a number from 1 to 366")
			}
			all, err := fleet.Jobs()
			if err != nil {
				return err
			}
			u := fleet.UsageOf(all, days, time.Now())
			return printer(g).Emit(u, func(w io.Writer) {
				if u.Total.Jobs == 0 {
					fmt.Fprintf(w, "no job in the last %d days\n", days)
					return
				}
				columns(w, func(w io.Writer) {
					fmt.Fprintln(w, "pool\tjobs\tfailed\tunknown\tminutes\twaited\tlongest\tat GitHub")
					total := u.Total
					total.Name = "all"
					for _, s := range append(slices.Clone(u.Pools), total) {
						price := "-"
						if s.Priced > 0 {
							price = fmt.Sprintf("$%.2f", s.Dollars())
						}
						waited, longest := "-", "-"
						if s.Timed > 0 {
							waited, longest = s.MeanWait().String(), s.LongestWait().String()
						}
						fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t%s\t%s\t%s\n", s.Name, s.Jobs, s.Failed, s.Unsaid, s.Minutes(), waited, longest, price)
					}
				})
				if u.Total.Timed > 0 {
					fmt.Fprintf(w, "waited is the average time until a runner took the job, known for %d of the jobs\n", u.Total.Timed)
				}
				if u.Total.Priced > 0 {
					fmt.Fprintf(w, "prices of GitHub's standard runners on %s, for %d of the jobs\n", u.RatesOf, u.Total.Priced)
				}
			})
		},
	}
	c.Flags().IntVar(&days, "days", 30, "how many days, today included")
	return c
}
