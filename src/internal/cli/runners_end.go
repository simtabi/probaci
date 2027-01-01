package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/output"
)

func runnersDown(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "down", Short: "Let running jobs finish, remove every runner, and end probaci runners up",
		Long: `down ends a probaci runners up that runs elsewhere, as Ctrl-C there does: idle runners go,
running jobs finish, then it ends. down waits for that; Ctrl-C here only stops the wait.
One that the service started stays down until you log in again, or run
probaci runners service install.`,
		Example: "  probaci runners down",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			st, err := fleet.Last()
			if err != nil {
				return err
			}
			was := st.Running()
			busy := 0
			for _, r := range st.Runners {
				if r.Stage == "busy" {
					busy++
				}
			}
			if was && !dry {
				if err := fleet.AskDown(); err != nil {
					return err
				}
				fmt.Fprintf(cc.ErrOrStderr(), "waiting for probaci runners up to end; %d job(s) are running\n", busy)
				ctx, stop := signal.NotifyContext(cc.Context(), os.Interrupt, syscall.SIGTERM)
				defer stop()
				if st, err = untilEnded(ctx); err != nil {
					return err
				}
			}
			return printer(g).Emit(map[string]any{"was_running": was, "running": st.Running(), "dry_run": dry}, func(w io.Writer) {
				switch {
				case !was:
					fmt.Fprintln(w, "probaci runners up is not running")
				case dry:
					fmt.Fprintf(w, "would end probaci runners up after its %d running job(s)\n", busy)
				case st.Running():
					fmt.Fprintln(w, "it ends when its jobs are done; probaci runners status shows them")
				default:
					fmt.Fprintln(w, "ended")
				}
			})
		},
	}
	dryRun(c, &dry)
	return c
}

func untilEnded(ctx context.Context) (fleet.Status, error) {
	for {
		st, err := fleet.Last()
		if err != nil || !st.Running() || ctx.Err() != nil {
			return st, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func runnersDrain(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "drain <pool|runner>", Short: "Let a running job finish, then remove the runner; a pool is paused as well",
		Long: `drain takes a runner away once it has no job. For a pool it does that with every runner
and pauses the pool, so that it starts no others; probaci runners resume undoes that.
A pool that is not paused replaces a runner that was drained when it still needs one.`,
		Example: "  probaci runners drain fast\n  probaci runners drain probaci-fast-0a1b2c3d-4e5f60",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if fleet.IsRunner(args[0]) {
				return endRunner(g, cc, args[0], false, dry)
			}
			return changePool(g, cc, args[0], "paused; its running jobs finish", dry, func(s *fleet.Setup) error { return s.Pause(args[0], true) })
		},
	}
	dryRun(c, &dry)
	return c
}

func runnersRemove(g *globals) *cobra.Command {
	var dry, force, yes bool
	c := &cobra.Command{
		Use: "remove <runner>", Short: "Remove one runner of probaci's; with --force also while it has a job",
		Long: `remove takes one runner away. One that has a job is left alone, unless you add --force:
then its job is cut off and fails at GitHub. --force asks first; --yes answers for you.`,
		Example: "  probaci runners remove probaci-fast-0a1b2c3d-4e5f60\n  probaci runners remove probaci-fast-0a1b2c3d-4e5f60 --force",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if force && !yes && !dry {
				if g.json || !output.IsTerminal(os.Stdin) {
					return exitcode.New(exitcode.Usage, "--force cuts a job off, so it needs an answer from a person at a terminal, or --yes")
				}
				if err := ask(cc.InOrStdin(), os.Stderr, []question{{"Remove " + args[0] + " and cut off the job it may have", &yes}}); err != nil {
					return err
				}
				if !yes {
					return exitcode.New(exitcode.Cancelled, "nothing was removed")
				}
			}
			st, err := fleet.Last()
			if err != nil {
				return err
			}
			if !force && st.Running() && slices.ContainsFunc(st.Runners, func(r fleet.Seen) bool { return r.Name == args[0] && r.Stage == "busy" }) {
				return exitcode.New(exitcode.Usage, "%s has a job; probaci runners drain removes it afterwards, and --force cuts the job off", args[0])
			}
			return endRunner(g, cc, args[0], force, dry)
		},
	}
	c.Flags().BoolVar(&force, "force", false, "also while it has a job, which then fails")
	c.Flags().BoolVar(&yes, "yes", false, "do not ask about --force")
	dryRun(c, &dry)
	return c
}

// endRunner asks probaci runners up to end a runner, or does it where none runs.
func endRunner(g *globals, c *cobra.Command, name string, now, dry bool) error {
	st, err := fleet.Last()
	if err != nil {
		return err
	}
	state := "asked" // of the supervisor
	if st.Running() {
		if !slices.ContainsFunc(st.Runners, func(r fleet.Seen) bool { return r.Name == name }) {
			if st.Only != "" && !strings.HasPrefix(name, "probaci-"+st.Only+"-") {
				return exitcode.New(exitcode.Usage, "probaci runners up serves only the pool %s now; end it, or start it without --pool, to remove %s", st.Only, name)
			}
			return exitcode.New(exitcode.Usage, "%s is not running here; probaci runners status shows those that are", name)
		}
		if !dry {
			if err := fleet.AskEnd(name, now); err != nil {
				return err
			}
		}
	} else {
		s, err := app.Supervisor(nil)
		if err != nil {
			return err
		}
		s.Dry = dry
		left, err := s.End(c.Context(), name, now)
		if err != nil {
			return err
		}
		if state = "removed"; left {
			state = "busy"
		}
	}
	if dry {
		state = "unchanged"
	}
	return printer(g).Emit(map[string]any{"runner": name, "state": state, "dry_run": dry}, func(w io.Writer) {
		fmt.Fprintln(w, map[string]string{
			"asked":     name + " goes within seconds, or after its job; probaci runners status shows it",
			"removed":   "removed " + name,
			"busy":      name + " has a job and stays; run this again when it is done, or start probaci runners up",
			"unchanged": "would remove " + name + ", or leave it until its job is done",
		}[state])
	})
}

func runnersShow(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "show <runner>", Short: "Show one runner: its stage, job, pool, times and what happened to it",
		Example: "  probaci runners show probaci-fast-0a1b2c3d-4e5f60 --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			bin := ""
			if s, err := app.Supervisor(nil); err == nil {
				bin = s.Bin
			}
			r, err := fleet.Show(c.Context(), bin, args[0])
			if err != nil {
				return err
			}
			return printer(g).Emit(r, func(w io.Writer) {
				columns(w, func(w io.Writer) {
					for _, f := range [][2]string{{"runner", r.Name}, {"stage", r.Stage}, {"job", r.Job}, {"result", r.Result}, {"pool", r.Pool}, {"runs in", r.Backend}, {"serves", r.Place}, {"started", r.Started}, {"ended", r.Ended}} {
						if f[1] != "" {
							fmt.Fprintf(w, "%s\t%s\n", f[0], f[1])
						}
					}
				})
				for _, e := range r.Events {
					eventLine(w, e)
				}
			})
		},
	}
}

func runnersPins(g *globals) *cobra.Command {
	var check bool
	c := &cobra.Command{
		Use: "pins", Short: "List the versions and checksums that runners are made from",
		Long: `pins lists what probaci downloads for runners. With --check it asks GitHub whether the
checksums of the runner and of every other file served from a release there are the
released ones, whether a newer runner is out, and until when GitHub still gives this one
jobs. Files from elsewhere are named as not compared. It exits 1 when a checksum differs or that day is
past. The checksum of the image is not compared: the container runtime does that when it
downloads it.`,
		Example: "  probaci runners pins\n  probaci runners pins --check --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			doc := map[string]any{"pins": fleet.Pins()}
			var u fleet.Upstream
			var released fleet.Comparison
			if check {
				var err error
				if u, err = fleet.Newest(c.Context()); err != nil {
					return err
				}
				doc["upstream"] = u
				released = fleet.Released(c.Context())
				doc["released"] = released
			}
			err := printer(g).Emit(doc, func(w io.Writer) {
				for _, p := range fleet.Pins() {
					fmt.Fprintf(w, "%s %s\n  sha256 %s\n  for %s\n", p.Name, p.Version, p.SHA256, p.For)
				}
				if !check {
					return
				}
				for _, name := range u.Wrong {
					fmt.Fprintf(w, "PROBLEM  %s does not have the checksum GitHub released it with\n", name)
				}
				for _, name := range released.Differ {
					fmt.Fprintf(w, "PROBLEM  %s does not have the checksum GitHub has for it\n", name)
				}
				fmt.Fprintf(w, "%d other downloads compared; %d not compared: %s\n", released.Compared, len(released.Uncompared), cmp.Or(strings.Join(released.Uncompared, ", "), "none"))
				if u.Deadline.IsZero() {
					fmt.Fprintln(w, "this is the newest version")
				} else {
					fmt.Fprintf(w, "newest is %s; GitHub gives this one no jobs after %s\n", u.Latest, u.Deadline.Format(time.DateOnly))
				}
			})
			if err == nil && check && (len(u.Wrong) > 0 || len(released.Differ) > 0 || !u.Deadline.IsZero() && time.Now().After(u.Deadline)) {
				return codeErr{code: exitcode.CheckFailed}
			}
			return err
		},
	}
	c.Flags().BoolVar(&check, "check", false, "compare them with GitHub's releases")
	return c
}
