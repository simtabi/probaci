package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/settings"
)

// supervisor is one that uses this person's container runtime.
func supervisor(say func(fleet.Event)) (*fleet.Supervisor, error) {
	mine, err := settings.Load()
	if err != nil {
		return nil, err
	}
	bin, err := runner.DetectRuntime(mine.Runtime)
	if err != nil {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	return &fleet.Supervisor{Bin: bin, Client: fleet.OnGitHub, Now: time.Now, Say: say}, nil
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

func runnersUp(g *globals) *cobra.Command {
	var pool string
	var once bool
	c := &cobra.Command{
		Use: "up", Short: "Start runners when jobs wait, until Ctrl-C",
		Long: `up looks every 30 seconds for jobs that wait for one of your pools, starts a container for
each, and removes it when its job is over. A runner takes one job.

Ctrl-C stops idle runners and waits for running jobs. A second Ctrl-C leaves those
running; the next up finds them. With --json each event is one line.`,
		Example: "  probaci runners up\n  probaci runners up --pool fast --once",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			out := printer(g)
			s, err := supervisor(func(e fleet.Event) {
				if out.JSON {
					_ = json.NewEncoder(out.Out).Encode(e)
					return
				}
				eventLine(out.Out, e)
			})
			if err != nil {
				return err
			}
			s.Only, s.Once = pool, once
			return s.Up(cc.Context(), func() (context.Context, context.CancelFunc) {
				return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			})
		},
	}
	c.Flags().StringVar(&pool, "pool", "", "serve only this pool")
	c.Flags().BoolVar(&once, "once", false, "start one runner, wait until it has done a job, and end")
	return c
}

func runnersLogs(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "logs <runner>", Short: "Print what a runner of probaci's printed",
		Example: "  probaci runners events\n  probaci runners logs probaci-fast-0a1b2c3d-4e5f60",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			bin := "" // the log of an ended runner needs no runtime
			if s, err := supervisor(nil); err == nil {
				bin = s.Bin
			}
			text, err := fleet.Log(c.Context(), bin, args[0])
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]string{"runner": args[0], "log": text}, func(w io.Writer) { fmt.Fprint(w, text) })
		},
	}
}

func runnersEvents(g *globals) *cobra.Command {
	var n int
	c := &cobra.Command{
		Use: "events", Short: "Show what probaci runners up did, and why",
		Example: "  probaci runners events --last 50 --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if n < 1 {
				return exitcode.New(exitcode.Usage, "--last needs a number of 1 or more")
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
	return c
}

func runnersClean(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "clean", Short: "Remove what a killed probaci runners up left behind",
		Long: `clean removes ended containers, idle runners, and registrations without a container. It
touches only what probaci started for you on this computer, and leaves a runner that has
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
