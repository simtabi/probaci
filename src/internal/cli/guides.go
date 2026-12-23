package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/diag"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/guides"
	"github.com/simtabi/local-ci/src/internal/output"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/version"
)

func cmdDocs(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:       "docs [topic]",
		Short:     "Print the documentation, which is in the program",
		Example:   "  local-ci docs\n  local-ci docs guardrails",
		ValidArgs: guides.Topics(),
		Args:      cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				type topic struct {
					Name  string `json:"name"`
					Title string `json:"title"`
				}
				all := []topic{}
				for _, t := range guides.Topics() {
					all = append(all, topic{t, guides.Title(t)})
				}
				return printer(g).Emit(map[string]any{"topics": all}, func(w io.Writer) {
					for _, t := range all {
						fmt.Fprintf(w, "%-18s %s\n", t.Name, t.Title)
					}
				})
			}
			text, ok := guides.Read(args[0])
			if !ok {
				return exitcode.New(exitcode.Usage, "there is no guide %q; topics: %s", args[0], strings.Join(guides.Topics(), ", "))
			}
			return printer(g).Emit(map[string]string{"name": args[0], "text": text}, func(w io.Writer) { fmt.Fprint(w, text) })
		},
	}
}

func cmdLogs(g *globals) *cobra.Command {
	var self bool
	var lines int
	c := &cobra.Command{
		Use:   "logs [path]",
		Short: "Say where the last run's logs are, or print local-ci's log about itself",
		Long: `logs lists the log of each job in the last run. With --self it prints local-ci's own
log: which commands ran, which jobs they started and how those ended. That one has no
output of a job, is readable by you only and is kept for 14 days. -v on any command
adds how each job was started.`,
		Example: "  local-ci logs\n  local-ci logs --self --lines 50",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if self {
				return selfLog(g, lines)
			}
			rec, err := app.LastRecord(absPath(pathArg(args)), "")
			if err != nil {
				return exitcode.New(exitcode.Usage, "%v", err)
			}
			logs := map[string]string{}
			for _, j := range rec.Jobs {
				if j.LogPath != "" {
					logs[j.Name] = j.LogPath
				}
			}
			return printer(g).Emit(map[string]any{"run_id": rec.ID, "logs": logs}, func(w io.Writer) {
				for _, j := range rec.Jobs {
					if j.LogPath != "" {
						fmt.Fprintf(w, "%s\t%s\t%s\n", j.Status, report.Plain(j.Name), j.LogPath)
					}
				}
			})
		},
	}
	c.Flags().BoolVar(&self, "self", false, "local-ci's log about itself")
	c.Flags().IntVar(&lines, "lines", 200, "with --self, how many of the last lines")
	return c
}

func selfLog(g *globals, lines int) error {
	if lines < 1 {
		return exitcode.New(exitcode.Usage, "--lines must be 1 or more")
	}
	dir := diag.Dir()
	var last []string
	files := diag.Files(dir)
	for i := len(files) - 1; i >= 0 && len(last) < lines; i-- {
		b, err := os.ReadFile(files[i])
		if err != nil {
			return exitcode.New(exitcode.Environment, "%v", err)
		}
		if text := strings.TrimRight(string(b), "\n"); text != "" {
			last = append(strings.Split(text, "\n"), last...)
		}
	}
	last = append([]string{}, last[max(len(last)-lines, 0):]...)
	return printer(g).Emit(map[string]any{"folder": dir, "lines": last}, func(w io.Writer) {
		for _, l := range last {
			fmt.Fprintln(w, report.Plain(l))
		}
	})
}

// banner is what the bare command shows a person over its help.
func banner(ascii bool) string {
	rule, dot := strings.Repeat("─", 58), "·"
	if ascii {
		rule, dot = strings.Repeat("-", 58), "-"
	}
	return fmt.Sprintf("%s\n  l o c a l - c i   %s\n  Run the full CI here %s before anything is pushed\n%s\n\n", rule, version.Version, dot, rule)
}

// showBanner says whether a person is looking who did not turn it off.
func showBanner(getenv func(string) string, tty bool, want *bool) bool {
	if want != nil && !*want || getenv("LOCAL_CI_NO_BANNER") != "" || getenv("CI") != "" {
		return false
	}
	return tty && getenv("TERM") != "dumb"
}

func stdoutIsTerminal() bool { return output.IsTerminal(os.Stdout) }

// flagNames are the flags someone gave, without their values: one could be a secret.
func flagNames(c *cobra.Command) string {
	var names []string
	c.Flags().Visit(func(f *pflag.Flag) { names = append(names, "--"+f.Name) })
	return strings.Join(names, " ")
}

func here() string {
	d, err := os.Getwd()
	if err != nil {
		return ""
	}
	return filepath.Clean(d)
}
