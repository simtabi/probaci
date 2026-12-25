package cli

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/vendorci"
)

func cmdVendor(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:     "vendor",
		Short:   "Run a CI vendor's own linter or local runner, where it is installed",
		Example: "  probaci vendor lint\n  probaci vendor run --platform gitlab",
		Long: `vendor starts the program a CI vendor ships for its own files: gitlab-ci-local,
circleci, drone, woodpecker-cli, act, jenkins-cli or travis. You install those; probaci
does not download them.

They run as you, outside probaci's sandbox, with your environment and network, and
start containers of their own. The result is not a run: nothing is recorded, and
neither the pre-push hook nor a commit status counts it.`,
	}
	add := func(use, short string, programs map[string]vendorci.Program) *cobra.Command {
		var only string
		sub := &cobra.Command{
			Use: use + " [path] [-- arguments for the program]", Short: short,
			Example: "  probaci vendor " + use + "\n  probaci vendor " + use + " --platform gitlab --json",
			RunE: func(c *cobra.Command, args []string) error {
				own := args
				var extra []string
				if at := c.ArgsLenAtDash(); at >= 0 {
					own, extra = args[:at], args[at:]
				}
				if len(own) > 1 {
					return exitcode.New(exitcode.Usage, "accepts one path; put the program's arguments after --")
				}
				if len(extra) > 0 && only == "" {
					return exitcode.New(exitcode.Usage, "arguments after -- need --platform, because each program takes others")
				}
				if _, known := programs[only]; only != "" && !known {
					names := []string{}
					for n := range programs {
						names = append(names, n)
					}
					slices.Sort(names)
					return exitcode.New(exitcode.Usage, "there is no program to %s %q; platforms: %s", use, only, strings.Join(names, ", "))
				}
				var mask secrets.Masker
				w := mask.NewWriter(plainWriter{os.Stderr})
				all, err := vendorci.Run(c.Context(), absPath(pathArg(own)), programs, only, extra, w)
				_ = w.Flush()
				if err != nil {
					return err
				}
				if err := printer(g).Emit(map[string]any{"results": all, "exit_code": int(vendorci.Code(all))}, func(w io.Writer) {
					for _, r := range all {
						fmt.Fprintf(w, "%-8s %-11s %s\n", r.Status, r.Platform, report.Plain(strings.TrimSpace(r.Command+"  "+r.Reason)))
					}
				}); err != nil {
					return err
				}
				if c.Context().Err() != nil {
					return exitWith(exitcode.Cancelled)
				}
				return exitWith(vendorci.Code(all))
			},
		}
		sub.Flags().StringVar(&only, "platform", "", "only this platform, for example gitlab")
		return sub
	}
	c.AddCommand(
		add("lint", "Check the CI files with each vendor's own linter", vendorci.Linters),
		add("run", "Run the CI jobs with each vendor's own local runner", vendorci.Runners),
	)
	return c
}

// plainWriter drops the control characters a program could steer the terminal with.
type plainWriter struct{ w io.Writer }

func (p plainWriter) Write(b []byte) (int, error) {
	lines := strings.SplitAfter(string(b), "\n")
	for _, l := range lines {
		text, end := strings.CutSuffix(l, "\n")
		text = report.Plain(text)
		if end {
			text += "\n"
		}
		if _, err := io.WriteString(p.w, text); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}
