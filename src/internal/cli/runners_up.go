package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/settings"
)

// supervisor is one that uses this person's container runtime and VMPal, where they are.
func supervisor(say func(fleet.Event)) (*fleet.Supervisor, error) {
	mine, err := settings.Load()
	if err != nil {
		return nil, err
	}
	setup, err := fleet.Load()
	if err != nil {
		return nil, err
	}
	vmpal, _ := exec.LookPath("vmpal")
	bin, err := runner.DetectRuntime(cmp.Or(os.Getenv("PROBACI_RUNTIME"), mine.Runtime)) // as for a run
	if err != nil && !setup.OnlyVMs() {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	return &fleet.Supervisor{Bin: bin, VMPal: vmpal, Client: fleet.On, Now: time.Now, Say: say, Awake: awake}, nil
}

// awake keeps this Mac from going to sleep by itself until what it returns is called, or
// this program ends.
func awake() func() {
	if runtime.GOOS != "darwin" {
		return func() {}
	}
	c := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := c.Start(); err != nil {
		diag.Log().Warn("runners", "awake", err)
		return func() {}
	}
	return func() {
		_ = c.Process.Kill()
		_ = c.Wait()
	}
}

func eventLine(w io.Writer, e fleet.Event) {
	at := e.Time
	if t, err := time.Parse(time.RFC3339, e.Time); err == nil {
		at = t.Local().Format(time.DateTime)
	}
	about := e.Runner
	if about == "" {
		about = e.Pool
	}
	fmt.Fprintln(w, strings.Join(strings.Fields(strings.Join([]string{at, e.Kind, about, e.Text}, " ")), " "))
}

// eventPrinter prints each event as it comes: a line, or with --json an object on one line.
func eventPrinter(g *globals) func(fleet.Event) {
	out := printer(g)
	return func(e fleet.Event) {
		if out.JSON {
			_ = json.NewEncoder(out.Out).Encode(e)
			return
		}
		eventLine(out.Out, e)
	}
}

func runnersUp(g *globals) *cobra.Command {
	var pool string
	var once, dry, service bool
	c := &cobra.Command{
		Use: "up", Short: "Start runners when jobs wait, until Ctrl-C",
		Long: `up looks every 30 seconds for jobs that wait for one of your pools, starts a container or
a clone of a VM for each, and removes it when its job is over. A runner takes one job.

To keep it running without a terminal, and after a restart: probaci runners service install.

Ctrl-C stops idle runners and waits for running jobs. A second Ctrl-C leaves those
running; the next up finds them. probaci runners down does the same from elsewhere.
With --json each event is one line.`,
		Example: "  probaci runners up\n  probaci runners up --pool fast --once\n  probaci runners up --dry-run",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			if service {
				return upAsService(cc.Context())
			}
			s, err := supervisor(eventPrinter(g))
			if err != nil {
				return err
			}
			s.Only, s.Once = pool, once
			if dry {
				return s.Preview(cc.Context())
			}
			return s.Up(cc.Context(), hurry)
		},
	}
	c.Flags().StringVar(&pool, "pool", "", "serve only this pool")
	c.Flags().BoolVar(&once, "once", false, "start one runner, wait until it has done a job, and end")
	c.Flags().BoolVar(&service, "service", false, "started by this computer")
	_ = c.Flags().MarkHidden("service")
	c.Flags().BoolVar(&dry, "dry-run", false, "look once, say what would be started and removed, and end")
	return c
}

// hurry ends at the next signal.
func hurry() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// upAsService is up without anyone to read what it prints: the events have it all, and why
// it ended. Its exit code tells the computer whether to start it again.
func upAsService(ctx context.Context) error {
	if runtime.GOOS == "windows" && os.Getenv(watched) == "" {
		self, err := os.Executable()
		if err != nil {
			return exitcode.New(exitcode.Environment, "find this program: %v", err)
		}
		return watch(ctx, time.Minute, func() error {
			c := exec.CommandContext(ctx, self, "runners", "up", "--service")
			c.Env = append(os.Environ(), watched+"=1")
			return c.Run()
		})
	}
	s, err := supervisor(nil)
	if err == nil {
		s.Service = true
		err = s.Up(ctx, hurry)
	}
	if err == nil {
		return nil
	}
	if last, _ := fleet.Last(); !last.Running() { // else one in a terminal does the work, until it ends
		(&fleet.Supervisor{Now: time.Now}).Failed(err)
	}
	return codeErr{code: exitcode.Environment}
}

// watched is set for the probaci runners up that another probaci watches.
const watched = "PROBACI_WATCHED"

// watch runs up again, some time after it failed, until it ends well. launchd and systemd
// do that themselves; the Task Scheduler does not for a program that crashed.
func watch(ctx context.Context, wait time.Duration, up func() error) error {
	for {
		if err := up(); err == nil || ctx.Err() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

func runnersLogs(g *globals) *cobra.Command {
	var follow bool
	c := &cobra.Command{
		Use: "logs <runner>", Short: "Print what a runner of probaci's printed",
		Example: "  probaci runners events\n  probaci runners logs probaci-fast-0a1b2c3d-4e5f60 --follow",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			bin := "" // the log of an ended runner needs no runtime
			if s, err := supervisor(nil); err == nil {
				bin = s.Bin
			}
			if follow {
				if g.json {
					return exitcode.New(exitcode.Usage, "--follow prints text as it comes; leave out --json")
				}
				ctx, stop := signal.NotifyContext(c.Context(), os.Interrupt, syscall.SIGTERM)
				defer stop()
				return fleet.FollowLog(ctx, bin, args[0], printer(g).Out)
			}
			text, err := fleet.Log(c.Context(), bin, args[0])
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]string{"runner": args[0], "log": text}, func(w io.Writer) { fmt.Fprint(w, text) })
		},
	}
	c.Flags().BoolVar(&follow, "follow", false, "go on printing until the runner ends")
	return c
}

func runnersEvents(g *globals) *cobra.Command {
	var n int
	var follow bool
	c := &cobra.Command{
		Use: "events", Short: "Show what probaci runners up did, and why",
		Long: `events shows the last things probaci runners up did. With --follow it goes on until
Ctrl-C, and --json then prints one line for each.`,
		Example: "  probaci runners events --last 50 --json\n  probaci runners events --follow",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if n < 1 {
				return exitcode.New(exitcode.Usage, "--last needs a number of 1 or more")
			}
			if follow {
				ctx, stop := signal.NotifyContext(c.Context(), os.Interrupt, syscall.SIGTERM)
				defer stop()
				return fleet.FollowEvents(ctx, n, eventPrinter(g))
			}
			events, err := fleet.Events(n)
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"events": events}, func(w io.Writer) {
				if len(events) == 0 {
					fmt.Fprintln(w, "nothing has happened yet; probaci runners up starts runners")
				}
				for _, e := range events {
					eventLine(w, e)
				}
			})
		},
	}
	c.Flags().IntVar(&n, "last", 20, "how many to show")
	c.Flags().BoolVar(&follow, "follow", false, "go on showing each as it happens")
	return c
}

func runnersClean(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "clean", Short: "Remove what a killed probaci runners up left behind",
		Long: `clean removes ended containers and clones, idle runners, and registrations without either.
It touches only what probaci started for you on this computer, and leaves a runner that has
a job. probaci runners up does the same when it starts.`,
		Example: "  probaci runners clean --dry-run",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			events := []fleet.Event{}
			s, err := supervisor(func(e fleet.Event) { events = append(events, e) })
			if err != nil {
				return err
			}
			s.Dry = dry
			left, err := s.Clean(cc.Context())
			if err != nil {
				return err
			}
			bad := false
			for _, e := range events {
				bad = bad || e.Kind == "problem"
			}
			err = printer(g).Emit(map[string]any{"events": events, "left": left, "dry_run": dry}, func(w io.Writer) {
				for _, e := range events {
					eventLine(w, e)
				}
				fmt.Fprintf(w, "%d runner(s) left\n", left)
			})
			if err == nil && bad {
				return codeErr{code: exitcode.Environment}
			}
			return err
		},
	}
	c.Flags().BoolVar(&dry, "dry-run", false, "say what would be removed")
	return c
}

// changePool changes one pool and shows what became of it.
func changePool(g *globals, c *cobra.Command, name, done string, dry bool, f func(*fleet.Setup) error) error {
	s, err := change(c, dry, f)
	if err != nil {
		return err
	}
	p, _ := s.Pool(name)
	return printer(g).Emit(map[string]any{"pool": p, "dry_run": dry}, func(w io.Writer) {
		if dry {
			done = "would be " + done
		}
		fmt.Fprintf(w, "%s: %s (%d to %d runners)\n", name, done, p.Min, p.Max)
	})
}

func runnersPause(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "pause <pool>", Short: "Let a pool take no new jobs; running ones go on",
		Example: "  probaci runners pause fast",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return changePool(g, c, args[0], "paused; it takes no new jobs", dry, func(s *fleet.Setup) error { return s.Pause(args[0], true) })
		},
	}
	dryRun(c, &dry)
	return c
}

func runnersResume(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "resume <pool>", Short: "Let a paused pool take jobs again",
		Example: "  probaci runners resume fast",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return changePool(g, c, args[0], "taking jobs again", dry, func(s *fleet.Setup) error { return s.Pause(args[0], false) })
		},
	}
	dryRun(c, &dry)
	return c
}

func runnersScale(g *globals) *cobra.Command {
	var least, most int
	var dry bool
	c := &cobra.Command{
		Use: "scale <pool>", Short: "Change how many runners a pool has",
		Long: `scale sets the least and the most runners of a pool. The most is also the limit for the
browser, which can set less but not more.`,
		Example: "  probaci runners scale fast --min 1 --max 3",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if !cc.Flags().Changed("min") && !cc.Flags().Changed("max") {
				return exitcode.New(exitcode.Usage, "say --min, --max or both")
			}
			return changePool(g, cc, args[0], "resized", dry, func(s *fleet.Setup) error {
				p, _ := s.Pool(args[0])
				if !cc.Flags().Changed("min") {
					least = p.Min
				}
				if !cc.Flags().Changed("max") { // the limit stays too
					return s.ScaleWithin(args[0], least, p.Max)
				}
				return s.Scale(args[0], least, most)
			})
		},
	}
	c.Flags().IntVar(&least, "min", 0, "how many wait for work (default: as now)")
	c.Flags().IntVar(&most, "max", 0, "how many run at once (default: as now)")
	dryRun(c, &dry)
	return c
}

func runnersStatus(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Show whether probaci runners up is running, and what it last saw",
		Example: "  probaci runners status --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			st, err := fleet.Last()
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"running": st.Running(), "last": st}, func(w io.Writer) {
				switch {
				case !st.Running():
					fmt.Fprintln(w, "not running; probaci runners up starts runners")
				case st.Quiet(time.Now()):
					fmt.Fprintf(w, "running, but it has not looked since %s\n", st.Time)
				default:
					fmt.Fprintf(w, "running since %s\n", st.Started)
					if st.Service {
						fmt.Fprintln(w, "started by this computer; probaci runners service --help")
					}
				}
				if !st.Running() {
					return
				}
				columns(w, func(w io.Writer) {
					for _, r := range st.Runners {
						fmt.Fprintf(w, "%s\t%s\t%s\n", r.Name, r.Stage, r.Pool)
					}
				})
				for _, m := range []map[string]string{st.Problems, st.Unread} {
					for _, name := range slices.Sorted(maps.Keys(m)) {
						fmt.Fprintf(w, "problem  %s: %s\n", name, m[name])
					}
				}
			})
		},
	}
}
