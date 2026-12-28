package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/privacy"
	"github.com/simtabi/probaci/src/internal/settings"
)

func cmdPrivacy(g *globals) *cobra.Command {
	var limit time.Duration
	var strict bool
	c := &cobra.Command{
		Use:   "privacy [path]",
		Short: "Say what probaci keeps about a project, for how long, and what leaves this computer",
		Long: `privacy lists the places where probaci stores results and logs, and everything that the
configuration lets out of this computer: jobs with a network, webhooks, statuses, comments
and models. Then it names what you may want to change. It sends nothing and changes
nothing. With --strict it fails when there is something to change, for use in a check.

It helps you answer the questions of a privacy review. It does not make a project comply
with HIPAA, FERPA or the GDPR; docs/privacy.md says what is yours to do.`,
		Example: "  probaci privacy\n  probaci privacy --older-than 720h --strict",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			cfg, root, err := app.Load(pathArg(args))
			if err != nil {
				return err
			}
			if _, err := settings.Apply(cfg, root, settings.Overrides{}); err != nil {
				return err
			}
			r := privacy.Look(root, cfg, time.Now(), limit)
			if err := printer(g).Emit(r, func(w io.Writer) {
				fmt.Fprintln(w, "Kept on this computer")
				for _, k := range r.Kept {
					fmt.Fprintf(w, "  %s\n    %s: %d files, %.1f MiB, the oldest from %.10s\n", k.What, k.Where, k.Files, float64(k.Bytes)/(1<<20), k.Oldest)
				}
				fmt.Fprintln(w, "\nLeaves this computer")
				if len(r.Sent) == 0 {
					fmt.Fprintln(w, "  nothing")
				}
				for _, s := range r.Sent {
					fmt.Fprintf(w, "  %s, to %s\n    %s\n", s.By, s.To, s.What)
				}
				fmt.Fprintln(w, "\nTo look at")
				if len(r.Findings) == 0 {
					fmt.Fprintln(w, "  nothing")
				}
				for _, f := range r.Findings {
					fmt.Fprintf(w, "  %s\n    %s\n", f.Text, f.Fix)
				}
			}); err != nil {
				return err
			}
			if strict && len(r.Findings) > 0 {
				return exitcode.New(exitcode.CheckFailed, "%d things to look at", len(r.Findings))
			}
			return nil
		},
	}
	c.Flags().DurationVar(&limit, "older-than", 30*24*time.Hour, "how long results and logs may be kept")
	c.Flags().BoolVar(&strict, "strict", false, "fail when there is something to look at")
	return c
}
