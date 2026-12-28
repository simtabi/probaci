package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/agentdocs"
	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/hooks"
)

// SetupResult is setup's JSON output.
type SetupResult struct {
	Root   string         `json:"root"`
	Ready  bool           `json:"ready"`
	New    bool           `json:"new_config"`
	Jobs   int            `json:"jobs"`
	Hooks  string         `json:"hooks,omitempty"` // git | lefthook | sange
	Wrote  []string       `json:"wrote"`
	Notes  []string       `json:"notes,omitempty"`
	ToFix  []doctor.Check `json:"to_fix"`           // what keeps the project from running
	Advice []doctor.Check `json:"advice,omitempty"` // what would make it better
	Next   []string       `json:"next"`
}

func cmdSetup(g *globals) *cobra.Command {
	var noHooks, noDocs bool
	c := &cobra.Command{
		Use:   "setup [path]",
		Short: "Get a project ready in one step: configuration, git hooks, agent docs and a check of this machine",
		Long: `setup does what init, hooks install, agent-docs and doctor do, in that order, and says
what is still missing on this machine. A project that has a .probaci.yml keeps it. It is
safe to run again: files that are there stay as they are. It installs no other program;
for each one that is missing it prints how to get it.`,
		Example: "  probaci setup\n  probaci setup ../shop --no-hooks --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			root, err := filepath.Abs(pathArg(args))
			if err != nil {
				return exitcode.New(exitcode.Usage, "%v", err)
			}
			if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
				return exitcode.New(exitcode.Usage, "%s is not a folder", root)
			}
			res := &SetupResult{Wrote: []string{}, ToFix: []doctor.Check{}}
			cfg, found, err := app.Load(root)
			switch {
			case err == nil:
				root = found
				if !noDocs {
					changed, err := agentdocs.Write(root)
					if err != nil {
						return err
					}
					for _, f := range sortedKeys(changed) {
						if changed[f] {
							res.Wrote = append(res.Wrote, f)
						}
					}
				}
			case errors.Is(err, config.ErrNotFound):
				var out bytes.Buffer
				create := cmdInit(&globals{json: true, out: &out})
				flags := []string{root}
				if noDocs {
					flags = append(flags, "--no-agent-docs")
				}
				create.SetArgs(flags)
				create.SilenceUsage, create.SilenceErrors = true, true
				if err := create.ExecuteContext(c.Context()); err != nil {
					return err
				}
				var made InitResult
				if err := json.Unmarshal(out.Bytes(), &made); err != nil {
					return err
				}
				root, res.New, res.Wrote, res.Notes = made.Root, true, made.Written, made.Suggest
				for _, u := range made.Unmapped {
					res.Notes = append(res.Notes, fmt.Sprintf("not taken over from %s/%s %s: %s", u.Workflow, u.Job, u.Step, u.Reason))
				}
				if cfg, _, err = app.Load(root); err != nil {
					return err
				}
			default:
				return err // a file with a fault is a person's to fix
			}
			res.Root, res.Jobs = root, len(cfg.Jobs)
			switch {
			case noHooks:
			case !gitx.IsRepo(root):
				res.Notes = append(res.Notes, "this is not a git repository, so there are no hooks; after `git init`, run setup again")
			default:
				h, err := hooks.Install(root, "auto")
				if err != nil {
					res.Notes = append(res.Notes, "the git hooks were not installed: "+err.Error())
					break
				}
				res.Hooks = h.Manager
				res.Wrote, res.Notes = append(res.Wrote, h.Written...), append(res.Notes, h.Notes...)
			}
			rep := app.Doctor(app.DoctorInput{Path: root})
			res.Ready = rep.OK
			for _, ch := range rep.Checks {
				switch ch.Status {
				case "fail":
					res.ToFix = append(res.ToFix, ch)
				case "warn":
					res.Advice = append(res.Advice, ch)
				}
			}
			res.Next = []string{"probaci run --tier pre-push"}
			if res.New {
				res.Next = []string{"read " + config.FileName + " and commit it", "probaci run --tier pre-push"}
			}
			if !res.Ready {
				res.Next = append([]string{"fix what is listed, then `probaci setup` again"}, res.Next...)
			}
			if err := printer(g).Emit(res, func(w io.Writer) { humanSetup(w, res) }); err != nil {
				return err
			}
			if !res.Ready {
				return exitWith(exitcode.Environment)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&noHooks, "no-hooks", false, "do not install git hooks")
	c.Flags().BoolVar(&noDocs, "no-agent-docs", false, "do not touch AGENTS.md or CLAUDE.md")
	return c
}

func humanSetup(w io.Writer, r *SetupResult) {
	fmt.Fprintf(w, "%s: %d jobs in %s (%s)\n", r.Root, r.Jobs, config.FileName, map[bool]string{true: "new", false: "kept"}[r.New])
	for _, f := range r.Wrote {
		fmt.Fprintf(w, "  wrote  %s\n", f)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  note   %s\n", n)
	}
	for _, list := range []struct {
		word   string
		checks []doctor.Check
	}{{"fix", r.ToFix}, {"advice", r.Advice}} {
		for _, ch := range list.checks {
			fmt.Fprintf(w, "  %-6s %s: %s\n", list.word, ch.Name, ch.Detail)
			if ch.Fix != "" {
				fmt.Fprintf(w, "         %s\n", ch.Fix)
			}
		}
	}
	fmt.Fprintf(w, "%s; next: %s\n", map[bool]string{true: "ready", false: "not ready yet"}[r.Ready], strings.Join(r.Next, "; "))
}
