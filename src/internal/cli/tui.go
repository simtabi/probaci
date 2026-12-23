package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/tui"
)

func cmdTUI(g *globals) *cobra.Command {
	in := app.RunInput{}
	var parallel int
	c := &cobra.Command{
		Use:   "tui [path...]",
		Short: "Run a tier and follow it full screen in the terminal",
		Long: `tui runs a tier as "local-ci run" does and shows its jobs and their output while
they go. Arrow keys choose a job, PgUp and PgDn scroll, q cancels the run, or
leaves once it is over. The result is then printed as run prints it, with the
same exit code and record.

With several paths every project runs with its own config and keeps its own
record, and each job is shown with its project's name before it.

It needs a person at a terminal. Scripts and agents use "local-ci run --json".`,
		Example: "  local-ci tui\n  local-ci tui --tier pre-commit\n  local-ci tui ../api ../web --parallel-repos 2",
		RunE: func(c *cobra.Command, args []string) error {
			if g.json || !tui.Available() {
				return exitcode.New(exitcode.Usage, "tui needs a terminal and has no --json; use local-ci run")
			}
			if parallel < 1 {
				return exitcode.New(exitcode.Usage, "--parallel-repos must be 1 or more")
			}
			if err := folders(args); err != nil {
				return err
			}
			if !c.Flags().Changed("tier") && (len(in.Jobs) > 0 || in.OnlyFailed) {
				in.Tier = ""
			}
			p := printer(g)
			look := tui.Look{Theme: g.settings.TUI.Theme, RefreshHz: g.settings.TUI.RefreshHz}
			if len(args) > 1 {
				res, err := tui.RunMany(c.Context(), in, args, parallel, look)
				if err != nil {
					return exitcode.New(exitcode.Environment, "the terminal view stopped: %v", err)
				}
				if err := p.Emit(res.Many, func(w io.Writer) { humanMany(w, p, res.Many) }); err != nil {
					return err
				}
				return exitWith(res.Code)
			}
			in.Path = pathArg(args)
			_, root, err := config.Find(in.Path)
			if err != nil {
				return err
			}
			res, err := tui.Run(c.Context(), in, root, look)
			if err != nil {
				return exitcode.New(exitcode.Environment, "the terminal view stopped: %v", err)
			}
			if res.Err != nil {
				return res.Err
			}
			if err := p.Emit(res.Report, func(w io.Writer) { humanReport(w, p, res.Report) }); err != nil {
				return err
			}
			return exitWith(res.Code)
		},
	}
	c.Flags().StringVar(&in.Tier, "tier", "pre-push", "pre-commit, pre-push or full")
	c.Flags().IntVar(&parallel, "parallel-repos", 1, "with several paths, how many projects to run at once")
	c.Flags().BoolVar(&in.OnlyFailed, "only-failed", false, "re-run only jobs that failed in the last run")
	c.Flags().StringArrayVar(&in.Jobs, "job", nil, "run only this job, in any tier unless --tier is given (repeatable; * stands for any text); guardrails always run")
	return c
}
