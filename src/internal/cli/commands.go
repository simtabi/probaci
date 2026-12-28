package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/agentdocs"
	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/ghimport"
	"github.com/simtabi/probaci/src/internal/hooks"
	"github.com/simtabi/probaci/src/internal/mcpserver"
	"github.com/simtabi/probaci/src/internal/notices"
	"github.com/simtabi/probaci/src/internal/output"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/settings"
	"github.com/simtabi/probaci/src/internal/store"
)

func cmdDetect(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "detect [path]",
		Short: "Detect languages, tools, services and monorepo layout",
		Example: `  probaci detect
  probaci detect ../api --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			out, err := app.Detect(app.DetectInput{Path: pathArg(args)})
			if err != nil {
				return err
			}
			return printer(g).Emit(out, func(w io.Writer) {
				fmt.Fprintf(w, "%s: %d package(s), ecosystems %s", out.Root, len(out.Packages), strings.Join(out.Ecosystems, ", "))
				if out.Monorepo {
					fmt.Fprint(w, " (monorepo)")
				}
				fmt.Fprintln(w)
				for _, ws := range out.Workspaces {
					fmt.Fprintf(w, "  workspace %s at %s\n", ws.Tool, ws.Dir)
				}
				for _, p := range out.Packages {
					fmt.Fprintf(w, "  %-28s %-7s %s; tests: %s; %d checks\n", p.Dir, p.Ecosystem, strings.Join(append(p.PackageManagers, p.Frameworks...), " "), strings.Join(p.TestFrameworks, ","), len(p.Checks))
					for _, warn := range p.Warnings {
						fmt.Fprintf(w, "      warning: %s\n", warn)
					}
				}
				for _, ci := range out.CIPlatforms {
					fmt.Fprintf(w, "  CI: %s, %d file(s), check: %s\n", ci.Name, len(ci.Files), ci.Lint)
				}
				if v := out.VCS; v != nil && !v.CanExport {
					fmt.Fprintf(w, "  %s checkout: detected only; run --committed cannot read it\n", v.System)
				}
				if len(out.AIProviders) > 0 {
					fmt.Fprintf(w, "  LLM SDKs: %s (tests run offline by default)\n", strings.Join(out.AIProviders, ", "))
				}
				if out.Workflows != nil {
					fmt.Fprintf(w, "  GitHub workflows: %d job(s) importable, %d item(s) unmapped\n", len(out.Workflows.Jobs), len(out.Workflows.Unmapped))
				}
			})
		},
	}
}

// InitResult is init's JSON output.
type InitResult struct {
	Root     string              `json:"root"`
	Written  []string            `json:"written"`
	Skipped  []string            `json:"skipped,omitempty"`
	Backups  []string            `json:"backups,omitempty"` // copies of what --force replaced
	Jobs     int                 `json:"jobs"`
	Unmapped []ghimport.Unmapped `json:"unmapped_workflow_items,omitempty"`
	Suggest  []string            `json:"suggestions,omitempty"`
	Next     []string            `json:"next"`
}

func cmdInit(g *globals) *cobra.Command {
	var force, noDocs, withHooks, withAgentHooks, remote, envExample, interactive bool
	var with, workflows []string
	c := &cobra.Command{
		Use:   "init [path]",
		Short: "Write .probaci.yml, a devcontainer, a pinned CI Dockerfile and agent docs",
		Long: `init detects the project and writes, only where missing:
  .probaci.yml                    jobs per tier, from detection and any GitHub workflows
  .devcontainer/devcontainer.json  an agent session inside the probaci image
  .probaci/Dockerfile             a digest-pinned toolchain image for this project
  AGENTS.md, CLAUDE.md             a marked probaci section (content outside it is kept)
  .gitignore                       entries for run artifacts
--with adds a check that is not on by itself: semgrep-registry fetches Semgrep's own
rules on each run, fs-scan looks for vulnerable packages and misconfiguration without a
Dockerfile, grype is a second vulnerability scanner. --workflow imports a workflow that
is not in the usual folder.
Existing files are never overwritten unless --force is given, which first copies them
to .probaci/backups/ (and .probaci.yml is
protected, so a forced rewrite that weakens checks still trips the guardrails).`,
		Example: `  probaci init
  probaci init ../shop --hooks --agent-hooks --remote-workflow --json
  probaci init --with fs-scan,grype --workflow ci/build.yml
  probaci init --interactive`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			det, err := app.Detect(app.DetectInput{Path: pathArg(args), Workflows: workflows})
			if err != nil {
				return err
			}
			root, docs := det.Root, !noDocs
			if interactive {
				if g.json || !output.IsTerminal(os.Stdin) {
					return exitcode.New(exitcode.Usage, "--interactive needs a person at a terminal")
				}
				err := ask(c.InOrStdin(), os.Stderr, []question{
					{"Install git hooks, so a commit and a push run their checks", &withHooks},
					{"Tell coding agents about probaci in AGENTS.md and CLAUDE.md", &docs},
					{"Add hooks for Claude Code, Codex and Cursor", &withAgentHooks},
					{"Add the GitHub workflow that verifies the posted result", &remote},
					{"List the PROBACI_* settings in .env.example", &envExample},
					{"Replace files that exist, keeping a copy", &force},
				})
				if err != nil {
					return err
				}
			}
			res := &InitResult{Root: root}
			cfg := app.Propose(det)
			for _, name := range with {
				if !cfg.AddExtra(name) {
					return exitcode.New(exitcode.Usage, "--with does not know %q; it can be %s", name, strings.Join(config.Extras(), ", "))
				}
			}
			if det.Workflows != nil {
				res.Unmapped = det.Workflows.Unmapped
			}
			res.Jobs = len(cfg.Jobs)
			for _, p := range det.Packages {
				if tool := p.MissingLinter(); tool != "" {
					res.Suggest = append(res.Suggest, p.Dir+" does not use "+tool+", the usual linter for "+p.Ecosystem)
				}
			}
			raw, err := config.Marshal(cfg)
			if err != nil {
				return err
			}
			if _, err := config.Parse(raw, config.FileName); err != nil {
				return exitcode.New(exitcode.Internal, "generated config does not validate (a bug): %v", err)
			}
			write := func(rel string, data []byte, mode os.FileMode) error {
				p := filepath.Join(root, rel)
				if _, err := os.Stat(p); err == nil && !force {
					res.Skipped = append(res.Skipped, rel)
					return nil
				}
				kept, err := backup(root, rel, data)
				if err != nil {
					return exitcode.New(exitcode.Environment, "keep a copy of %s: %v", rel, err)
				}
				if kept != "" {
					res.Backups = append(res.Backups, kept)
				}
				if err := store.WriteIn(root, p, data, mode); err != nil {
					return err
				}
				res.Written = append(res.Written, rel)
				return nil
			}
			if err := write(config.FileName, raw, 0o644); err != nil {
				return err
			}
			var notes []string
			if slices.Contains(res.Skipped, config.FileName) {
				// The number of jobs is that of the file that is there, not of what was found.
				res.Jobs = 0
				if kept, err := config.Load(filepath.Join(root, config.FileName)); err != nil {
					notes = append(notes, "fix the file that was kept: "+err.Error())
				} else {
					res.Jobs = len(kept.Jobs)
				}
				if len(with) > 0 || len(workflows) > 0 {
					notes = append(notes, config.FileName+" was kept, so --with and --workflow changed nothing; add those jobs by hand, or replace the file with --force")
				}
			}
			if err := write(".devcontainer/devcontainer.json", devcontainer(det.Result), 0o644); err != nil {
				return err
			}
			if err := write(".probaci/Dockerfile", projectDockerfile(det.Result), 0o644); err != nil {
				return err
			}
			if changed, err := ensureGitignore(root); err != nil {
				return err
			} else if changed {
				res.Written = append(res.Written, ".gitignore")
			}
			if envExample {
				if changed, err := ensureEnvExample(root); err != nil {
					return err
				} else if changed {
					res.Written = append(res.Written, ".env.example")
				}
			}
			if docs {
				ch, err := agentdocs.Write(root)
				if err != nil {
					return err
				}
				for _, f := range sortedKeys(ch) {
					if ch[f] {
						res.Written = append(res.Written, f)
					}
				}
			}
			if withAgentHooks {
				for _, fn := range []func(string) (string, bool, error){agentdocs.ClaudeSettings, agentdocs.CodexHooks, agentdocs.CursorHooks, agentdocs.CursorRule} {
					p, ch, err := fn(root)
					if err != nil {
						return exitcode.New(exitcode.ConfigError, "%v", err)
					}
					if ch {
						rel, _ := filepath.Rel(root, p)
						res.Written = append(res.Written, filepath.ToSlash(rel))
					}
				}
			}
			if remote {
				if err := write(".github/workflows/probaci-verify.yml", []byte(remoteWorkflow(cfg)), 0o644); err != nil {
					return err
				}
			}
			if withHooks {
				hr, err := hooks.Install(root, "auto")
				if err != nil {
					return exitcode.New(exitcode.Environment, "%v", err)
				}
				res.Written = append(res.Written, hr.Written...)
				notes = append(notes, hr.Notes...)
			}
			res.Next = []string{"review .probaci.yml", "probaci doctor", "probaci run --tier pre-commit", "probaci run --tier pre-push"}
			res.Next = append(res.Next, notes...)
			return printer(g).Emit(res, func(w io.Writer) {
				fmt.Fprintf(w, "initialised %s with %d jobs\n", root, res.Jobs)
				for _, f := range res.Written {
					fmt.Fprintf(w, "  wrote   %s\n", f)
				}
				for _, f := range res.Backups {
					fmt.Fprintf(w, "  backup  %s\n", f)
				}
				for _, f := range res.Skipped {
					fmt.Fprintf(w, "  kept    %s (exists; --force to overwrite)\n", f)
				}
				for _, u := range res.Unmapped {
					fmt.Fprintf(w, "  unmapped %s/%s %s: %s\n", u.Workflow, u.Job, u.Step, u.Reason)
				}
				for _, s := range res.Suggest {
					fmt.Fprintf(w, "  suggest %s\n", s)
				}
				fmt.Fprintln(w, "next: "+strings.Join(res.Next, "; "))
			})
		},
	}
	c.Flags().BoolVar(&force, "force", false, "overwrite files that already exist")
	c.Flags().BoolVar(&noDocs, "no-agent-docs", false, "do not touch AGENTS.md or CLAUDE.md")
	c.Flags().BoolVar(&envExample, "env-example", false, "also list the PROBACI_* settings, as comments, in .env.example")
	c.Flags().BoolVar(&interactive, "interactive", false, "ask what to write; the answers replace the flags")
	c.Flags().StringSliceVar(&with, "with", nil, "add an optional check: "+strings.Join(config.Extras(), ", "))
	c.Flags().StringArrayVar(&workflows, "workflow", nil, "also import this workflow file; repeat for more")
	c.Flags().BoolVar(&withHooks, "hooks", false, "also install git hooks (probaci hooks install)")
	c.Flags().BoolVar(&withAgentHooks, "agent-hooks", false, "also write Claude Code, Codex and Cursor hook configs")
	c.Flags().BoolVar(&remote, "remote-workflow", false, "also write the trimmed .github/workflows/probaci-verify.yml")
	return c
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// backup copies root/rel to .probaci/backups/<time>/ before next replaces it, and
// returns the copy's path from root. A missing or equal file needs no copy.
func backup(root, rel string, next []byte) (string, error) {
	old, err := os.ReadFile(filepath.Join(root, rel))
	if errors.Is(err, os.ErrNotExist) || err == nil && bytes.Equal(old, next) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	to := filepath.Join(store.Dir, "backups", time.Now().UTC().Format("20060102T150405.000000Z"), rel)
	return filepath.ToSlash(to), store.WriteIn(root, filepath.Join(root, to), old, 0o600)
}

func ensureGitignore(root string) (bool, error) {
	p := filepath.Join(root, ".gitignore")
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "# probaci run state") {
		const runs, backups = "/.probaci/runs/", "/.probaci/backups/"
		lines, at := strings.SplitAfter(string(b), "\n"), -1
		for i, l := range lines {
			switch strings.TrimSpace(l) {
			case backups:
				return false, nil
			case runs:
				at = i
			}
		}
		if at < 0 {
			return false, nil
		}
		// Same end of line as its neighbour, which may be the last line without one.
		own := strings.Replace(lines[at], runs, backups, 1)
		if !strings.HasSuffix(own, "\n") {
			own += "\n"
		}
		return true, store.WriteIn(root, p, []byte(strings.Join(slices.Insert(lines, at, own), "")), 0o644)
	}
	block := "\n# probaci run state (recordings, approvals and the Dockerfile are tracked)\n/.probaci/runs/\n/.probaci/backups/\n/.probaci/last\n/.probaci/passing/\n/.probaci/locks/\n/.probaci/hook-state\n"
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		block = "\n" + block
	}
	return true, store.WriteIn(root, p, append(b, []byte(block)...), 0o644)
}

// humanReport prints a run for a person.
func humanReport(w io.Writer, p *output.Printer, rep *report.AgentReport) {
	var rec report.Record
	if store.ReadJSON(rep.Record, &rec) == nil {
		report.Human(w, &rec, p.Paint)
	} else {
		fmt.Fprintln(w, rep.Summary)
	}
}

func cmdRun(g *globals) *cobra.Command {
	in := app.RunInput{}
	var quiet, dry, events bool
	var parallel int
	c := &cobra.Command{
		Use:   "run [path...]",
		Short: "Run a tier: pre-commit, pre-push or full",
		Long: `run executes every job of a tier in a fresh environment and writes a run record,
JUnit XML, SARIF and a compact agent report under .probaci/runs/<id>/.

Tiers and guardrails cannot be changed from the command line; only .probaci.yml,
which is protected, can change them. --job, --skip, --changed-only, --only-failed,
--tia, --config and --detect narrow or change a run, and a narrowed run is marked partial: it never counts as the last
passing run and can never be posted as a commit status.

Without a path, PROBACI_PROJECTS names the projects, separated as in PATH.

With several paths every project runs with its own config and keeps its own
record; the exit code is the most serious one, and --json prints one document
with a report per project.`,
		Example: `  probaci run --tier pre-commit
  probaci run --tier pre-push --json
  probaci run --only-failed --json
  probaci run --tia                # while working: only the tests your change can break
  probaci run --tier full --dry-run
  probaci run --job go:test --job vet
  probaci run --job 'gha:ci:*'     # one GitHub workflow, whatever the tier of its jobs
  probaci run --json --events 2>events.ndjson
  probaci run ../api ../web --parallel-repos 2 --json`,
		RunE: func(c *cobra.Command, args []string) error {
			p := printer(g)
			stream := eventLines(os.Stderr)
			progress := func(path string) func(runner.Event) {
				if events {
					return func(ev runner.Event) { stream(path, ev) }
				}
				if g.json || quiet {
					return nil
				}
				if path != "" {
					path += " "
				}
				return func(ev runner.Event) {
					switch {
					case ev.Type == runner.EventPlan && ev.Uncommitted:
						fmt.Fprintf(os.Stderr, "%stesting the files on disk, uncommitted changes included\n", path)
					case ev.Type == runner.EventFinish:
						fmt.Fprintf(os.Stderr, "%s[%d/%d] %s %s\n", path, ev.Done, ev.Total, ev.Status, ev.Job)
					}
				}
			}
			if parallel < 1 {
				return exitcode.New(exitcode.Usage, "--parallel-repos must be 1 or more")
			}
			if len(args) == 0 {
				args = filepath.SplitList(os.Getenv("PROBACI_PROJECTS"))
				if len(args) > 0 {
					fmt.Fprintf(os.Stderr, "projects from PROBACI_PROJECTS: %s\n", strings.Join(args, ", "))
				}
			}
			if err := folders(args); err != nil {
				return err
			}
			if !c.Flags().Changed("tier") && (len(in.Jobs) > 0 || in.OnlyFailed) {
				in.Tier = "" // the named jobs, or those that failed, whatever their tier
			}
			if len(args) > 1 && dry {
				all, code := app.PlanMany(args, in)
				if err := p.Emit(all, func(w io.Writer) {
					for _, one := range all.Projects {
						fmt.Fprintf(w, "== %s\n", one.Path)
						if one.Plan != nil {
							humanPlan(w, one.Plan)
						} else {
							fmt.Fprintf(w, "%s: %s\n", one.ExitName, one.Error)
						}
					}
				}); err != nil {
					return err
				}
				return exitWith(code)
			}
			if len(args) > 1 {
				all, code := app.RunMany(c.Context(), args, in, parallel, progress)
				if err := p.Emit(all, func(w io.Writer) { humanMany(w, p, all) }); err != nil {
					return err
				}
				return exitWith(code)
			}
			in.Path = pathArg(args)
			if dry {
				planned, err := app.Plan(in)
				if err != nil {
					return err
				}
				return p.Emit(planned, func(w io.Writer) { humanPlan(w, planned) })
			}
			rep, code, err := app.Run(c.Context(), in, progress(""))
			if err != nil {
				return err
			}
			if err := p.Emit(rep, func(w io.Writer) { humanReport(w, p, rep) }); err != nil {
				return err
			}
			return exitWith(code)
		},
	}
	f := c.Flags()
	f.StringVar(&in.Tier, "tier", "pre-push", "pre-commit, pre-push or full")
	f.BoolVar(&in.ChangedOnly, "changed-only", false, "run only jobs affected by files changed since the base branch")
	f.BoolVar(&in.OnlyFailed, "only-failed", false, "re-run only jobs that failed in the last run")
	f.BoolVar(&in.TIA, "tia", false, "test impact analysis: run only the tests that files changed since the base branch can break; the run is partial")
	f.StringArrayVar(&in.Jobs, "job", nil, "run only this job, in any tier unless --tier is given (repeatable; * stands for any text); guardrails always run")
	f.StringArrayVar(&in.Skip, "skip", nil, "leave this job out (repeatable; * stands for any text); the run is partial")
	f.BoolVar(&in.ReviewedOnly, "reviewed-only", false, "refuse to run (exit 2) when a flag, a variable or .env changes what .probaci.yml asks for; the hooks use it")
	f.StringVar(&in.ConfigFile, "config", "", "use this configuration file instead of the project's; the run is partial")
	f.BoolVar(&in.Detect, "detect", false, "without a .probaci.yml, run the checks init would write; the run is partial")
	o := &in.Overrides
	f.StringVar(&o.Pull, "pull", "", "when to pull images: missing, always or never")
	f.StringVar(&o.OCIRuntime, "oci-runtime", "", "what starts the containers: runsc for gVisor, kata-runtime for Kata")
	f.StringVar(&o.Profile, "profile", "", "standard, or hardened: no job has a network; the run is partial")
	f.StringVar(&o.Network, "network", "", "none, registry or open for every job; the run is partial")
	f.BoolVar(&o.AllowNetwork, "allow-network", false, "keep each job's network under the hardened profile; the run is partial")
	f.BoolVar(&o.NoContainer, "no-container", false, "run every job on this machine, without a container; the run is partial")
	f.BoolVar(&in.SkipUnavailable, "skip-unavailable", false, "without a container runtime, leave out the jobs that need one; the run is partial")
	f.BoolVar(&in.Staged, "staged", false, "test the git index (what a commit would contain) instead of the work tree")
	f.BoolVar(&in.Committed, "committed", false, "test the last commit instead of the work tree (git, hg, svn, fossil, bzr, sl)")
	f.IntVar(&parallel, "parallel-repos", 1, "with several paths, how many projects to run at once")
	f.IntVar(&in.MaxReportBytes, "max-report-bytes", report.DefaultMaxBytes, "cap for the compact --json report")
	f.BoolVar(&quiet, "quiet", false, "no per-job progress on stderr")
	f.BoolVar(&events, "events", false, "write every event of the run to stderr as one line of JSON, output lines included")
	f.BoolVar(&dry, "dry-run", false, "list the jobs and commands without running anything")
	return c
}

// folders refuses a file where a project belongs. The project around it would run,
// which is not what someone who names one workflow file asks for.
func folders(paths []string) error {
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return exitcode.New(exitcode.Usage, "%s is a file, and a run takes project folders; to run one workflow, name its jobs: probaci run --job 'gha:<file without .yml>:*'", p)
		}
	}
	return nil
}

// humanMany prints the reports of several projects, one after the other.
func humanMany(w io.Writer, p *output.Printer, all *app.MultiReport) {
	for _, one := range all.Projects {
		fmt.Fprintf(w, "== %s\n", one.Path)
		if one.Report != nil {
			humanReport(w, p, one.Report)
		} else {
			fmt.Fprintf(w, "%s: %s\n", one.ExitName, one.Error)
		}
	}
	fmt.Fprintf(w, "%s: %s\n", all.Status, all.Summary)
}

// eventLines writes events as JSON, one on a line. Projects run side by side, so
// each line says which it is from when there are several.
func eventLines(w io.Writer) func(project string, ev runner.Event) {
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return func(project string, ev runner.Event) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(struct {
			Project string `json:"project,omitempty"`
			runner.Event
		}{project, ev})
	}
}

// humanPlan prints the jobs of a dry run. Names and commands come from the
// repository, so nothing in them reaches the terminal as a control character.
func humanPlan(w io.Writer, r *app.PlanResult) {
	n := 0
	for _, j := range r.Jobs {
		if j.Skip != "" {
			fmt.Fprintf(w, "skip  %s: %s\n", report.Plain(j.Name), report.Plain(j.Skip))
			continue
		}
		n++
		fmt.Fprintf(w, "run   %s", report.Plain(j.Name))
		for _, kv := range [][2]string{{"builtin", j.Builtin}, {"in", j.Dir}, {"after", strings.Join(j.Needs, ", ")}, {"image", j.Image}, {"vm", j.VM}, {"network", j.Network}, {"timeout", j.Timeout}} {
			if kv[1] != "" {
				fmt.Fprintf(w, "  %s %s", kv[0], report.Plain(kv[1]))
			}
		}
		fmt.Fprintln(w)
		for _, script := range []string{j.Install, j.Run} {
			for _, line := range strings.Split(strings.TrimSpace(script), "\n") {
				if line != "" {
					fmt.Fprintf(w, "        %s\n", report.Plain(line))
				}
			}
		}
	}
	fmt.Fprintf(w, "%s: %d job(s) would run, %d skipped; nothing was run\n", report.Plain(r.Tier), n, len(r.Jobs)-n)
}

func cmdFailures(g *globals) *cobra.Command {
	in := app.FailuresInput{}
	c := &cobra.Command{
		Use:     "failures [path]",
		Short:   "Re-print the last run's failures without re-running",
		Example: "  probaci failures --json\n  probaci failures --run 20261104T101500Z-a1b2c3d4e5",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			in.Path = pathArg(args)
			rep, code, err := app.Failures(in)
			if err != nil {
				return err
			}
			if err := printer(g).Emit(rep, func(w io.Writer) {
				fmt.Fprintf(w, "run %s (%s): %s\n", rep.RunID, rep.Tier, rep.Summary)
				for _, f := range rep.Failures {
					loc := f.File
					if f.Line > 0 {
						loc = fmt.Sprintf("%s:%d", f.File, f.Line)
					}
					what := f.Message
					if f.Test != "" {
						what = f.Test + ": " + what
					}
					if f.Rule != "" {
						what += " [" + f.Rule + "]"
					}
					fmt.Fprintf(w, "%s\t%s\t%s\n", f.Job, loc, what)
					for _, l := range f.Log {
						fmt.Fprintf(w, "\t\t%s\n", l)
					}
				}
				if rep.Omitted > 0 {
					fmt.Fprintf(w, "... %d more in %s\n", rep.Omitted, rep.Record)
				}
				for _, l := range rep.Logs {
					fmt.Fprintf(w, "log: %s\n", l)
				}
			}); err != nil {
				return err
			}
			return exitWith(code)
		},
	}
	c.Flags().StringVar(&in.RunID, "run", "", "a run ID (default: the last run)")
	c.Flags().IntVar(&in.MaxReportBytes, "max-report-bytes", report.DefaultMaxBytes, "cap for the compact report")
	return c
}

func cmdExplain(g *globals) *cobra.Command {
	var path string
	c := &cobra.Command{
		Use:     "explain <check>",
		Short:   "Explain a job, check kind or guardrail rule and how to satisfy it",
		Example: "  probaci explain go:test\n  probaci explain skip-marker-added --json\n  probaci explain exit-codes",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			out := app.Explain(app.ExplainInput{Path: path, Topic: args[0]})
			if err := printer(g).Emit(out, func(w io.Writer) {
				if !out.Found {
					fmt.Fprintf(w, "unknown topic %q; known: %s\n", args[0], strings.Join(out.Topics, ", "))
					return
				}
				e := out.Entry
				fmt.Fprintf(w, "%s\n  what: %s\n  why:  %s\n", e.Topic, e.What, e.Why)
				for _, f := range e.Fix {
					fmt.Fprintf(w, "  fix:  %s\n", f)
				}
				for _, n := range e.Never {
					fmt.Fprintf(w, "  never: %s\n", n)
				}
				if e.Job != nil {
					fmt.Fprintf(w, "  runs: %s%s (tiers %s)\n", e.Job.Run, e.Job.Builtin, strings.Join(e.Job.Tiers, ", "))
				}
				for _, r := range e.Related {
					fmt.Fprintf(w, "  see:  %s\n", r)
				}
			}); err != nil {
				return err
			}
			if !out.Found {
				return exitWith(exitcode.Usage)
			}
			return nil
		},
	}
	c.Flags().StringVar(&path, "path", ".", "project directory, to resolve job names")
	return c
}

func cmdHooks(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "hooks", Short: "Install or remove git hooks that run probaci", Example: "  probaci hooks install\n  probaci hooks uninstall"}
	var manager string
	install := &cobra.Command{
		Use:   "install [path]",
		Short: "Install pre-commit and pre-push hooks (plain git hooks, or lefthook)",
		Long: `install writes pre-commit (pre-commit tier, staged files) and pre-push (pre-push tier)
hooks for one project of the repository. An existing hook is kept as
<hook>.pre-probaci and still runs first. The pre-push hook also posts the commit
status when that is configured and GitHub already has the commit; for a new commit
run ` + "`probaci status post`" + ` after the push. Where sange guards the repository and can
run probaci, nothing is written and the sange command is named.`,
		Example: "  probaci hooks install\n  probaci hooks install --manager lefthook",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			res, err := hooks.Install(absPath(pathArg(args)), manager)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			return printer(g).Emit(res, func(w io.Writer) {
				for _, f := range res.Written {
					fmt.Fprintln(w, "wrote "+f)
				}
				for _, f := range res.Kept {
					fmt.Fprintln(w, "kept  "+f)
				}
				for _, n := range res.Notes {
					fmt.Fprintln(w, "note: "+n)
				}
			})
		},
	}
	install.Flags().StringVar(&manager, "manager", "auto", "git, lefthook, or auto (sange where it runs probaci, lefthook when lefthook.yml exists)")
	uninstall := &cobra.Command{
		Use: "uninstall [path]", Short: "Remove hooks probaci installed, restoring any it moved aside",
		Example: "  probaci hooks uninstall",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			res, err := hooks.Uninstall(absPath(pathArg(args)))
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			return printer(g).Emit(res, func(w io.Writer) {
				for _, f := range append(res.Written, res.Kept...) {
					fmt.Fprintln(w, f)
				}
			})
		},
	}
	c.AddCommand(install, uninstall)
	return c
}

func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

func cmdMCP(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Serve probaci over MCP on stdio (tools: detect, run, failures, explain, status, doctor)",
		Long: `mcp speaks the Model Context Protocol on stdin/stdout. Register it with your agent:
  claude mcp add probaci -- probaci mcp
Long runs send progress notifications; cancelling the request stops the run and
its containers.`,
		Example: "  probaci mcp",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			return mcpserver.Serve(c.Context())
		},
	}
}

func cmdAgentDocs(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:     "agent-docs [path]",
		Short:   "Write or update the marked probaci section in AGENTS.md and CLAUDE.md",
		Long:    "Only text between the <!-- probaci:begin --> and <!-- probaci:end --> markers is replaced; everything else is preserved.",
		Example: "  probaci agent-docs\n  probaci agent-docs ../api --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			ch, err := agentdocs.Write(absPath(pathArg(args)))
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"changed": ch}, func(w io.Writer) {
				for _, f := range sortedKeys(ch) {
					fmt.Fprintf(w, "%s: %s\n", f, map[bool]string{true: "updated", false: "already current"}[ch[f]])
				}
			})
		},
	}
}

func showChecks(g *globals, rep doctor.Report) error {
	p := printer(g)
	return p.Emit(rep, func(w io.Writer) {
		for _, ch := range rep.Checks {
			mark := map[string]string{"ok": p.Paint("32", "ok  "), "warn": p.Paint("33", "warn"), "fail": p.Paint("31", "FAIL")}[ch.Status]
			line := fmt.Sprintf("%s %-26s %s", mark, ch.Name, ch.Detail)
			if ch.Fix != "" && ch.Status != "ok" {
				line += "\n       fix: " + ch.Fix
			}
			fmt.Fprintln(w, line)
		}
	})
}

func cmdDoctor(g *globals) *cobra.Command {
	var strict bool
	c := &cobra.Command{
		Use:     "doctor [path]",
		Short:   "Check runtime, virtualization, disk, licensing and tools, and say how to fix each",
		Example: "  probaci doctor\n  probaci doctor --json\n  probaci doctor --strict",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			rep := app.Doctor(app.DoctorInput{Path: pathArg(args)})
			if err := showChecks(g, rep); err != nil {
				return err
			}
			warned := slices.ContainsFunc(rep.Checks, func(ch doctor.Check) bool { return ch.Status == "warn" })
			if !rep.OK || strict && warned {
				return exitWith(exitcode.Environment)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&strict, "strict", false, "exit 4 on a warning too")
	return c
}

// CleanResult is clean's JSON output.
type CleanResult struct {
	RemovedRuns []string `json:"removed_runs"`
	FreedBytes  int64    `json:"freed_bytes"`
	Containers  int      `json:"containers_removed"`
	Caches      bool     `json:"caches_removed"`
	DryRun      bool     `json:"dry_run"`
	Notes       []string `json:"notes,omitempty"`
}

func cmdClean(g *globals) *cobra.Command {
	var keep int
	var older time.Duration
	var dry, caches, containers, all, baselines bool
	c := &cobra.Command{
		Use:   "clean [path]",
		Short: "Prune old run artifacts, leftover containers and networks, and (optionally) caches",
		Long: `clean removes probaci's own state only: run directories beyond --keep and older
than --older-than, temporary folders of that age left by a killed run, containers and networks labelled probaci.run (left by a killed
run) unless their run is still going or another user's, and with --caches the
dependency caches of every project. It never deletes images you
pulled yourself and never deletes VM snapshots: probaci only ever resets to your
clean snapshot and creates no temporary ones, so there are none of its own to prune.`,
		Example: "  probaci clean --dry-run\n  probaci clean --keep 5 --older-than 72h --containers\n  probaci clean --keep 0 --older-than 720h --baselines\n  probaci clean --all --dry-run",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			root := absPath(pathArg(args))
			cfg := &config.Config{}
			var runtimeNote string
			if file, r, err := config.Find(root); err == nil {
				root = r
				if own, err := config.Load(file); err == nil {
					cfg = own
				} else {
					runtimeNote = config.FileName + " cannot be read, so its runner.runtime is not used: " + err.Error()
				}
			}
			if _, err := settings.Apply(cfg, root, settings.Overrides{}); err != nil && runtimeNote == "" {
				runtimeNote = err.Error()
			}
			runtime := cmp.Or(cfg.Runner.Runtime, "auto")
			st := store.New(root)
			res := &CleanResult{DryRun: dry, RemovedRuns: []string{}}
			runs := st.Runs()
			last, _ := st.Last()
			passing := st.Passing() // later runs compare their test counts with these
			cut := time.Now().Add(-older)
			for i, id := range runs {
				if len(runs)-i <= keep || !baselines && (id == last || slices.Contains(passing, id)) || st.Live(id) {
					continue
				}
				d := st.RunDir(id)
				fi, err := os.Stat(d)
				if err != nil || fi.ModTime().After(cut) {
					continue
				}
				res.FreedBytes += dirSize(d)
				res.RemovedRuns = append(res.RemovedRuns, id)
				if !dry {
					_ = os.RemoveAll(d)
				}
			}
			res.FreedBytes += pruneTemp(os.TempDir(), cut, dry, res)
			if containers || all {
				if runtimeNote != "" {
					res.Notes = append(res.Notes, runtimeNote)
				}
				bin, err := runner.DetectRuntime(runtime)
				if err != nil {
					res.Notes = append(res.Notes, err.Error())
				} else {
					n, notes := runner.PruneContainers(c.Context(), runner.RuntimeCommand(bin), dry, all)
					res.Containers = n
					res.Notes = append(res.Notes, notes...)
				}
			}
			if caches {
				if d := runner.CacheRoot(""); d != "" {
					freed, notes := pruneCaches(d, dry)
					res.FreedBytes += freed
					res.Notes = append(res.Notes, notes...)
					res.Caches = true
				}
			}
			return printer(g).Emit(res, func(w io.Writer) {
				verb := "removed"
				if dry {
					verb = "would remove"
				}
				fmt.Fprintf(w, "%s %d run(s), %.1f MiB; %d container(s)\n", verb, len(res.RemovedRuns), float64(res.FreedBytes)/(1<<20), res.Containers)
				for _, n := range res.Notes {
					fmt.Fprintln(w, "note: "+n)
				}
			})
		},
	}
	c.Flags().IntVar(&keep, "keep", 20, "always keep this many most recent runs")
	c.Flags().DurationVar(&older, "older-than", 7*24*time.Hour, "only remove runs older than this")
	c.Flags().BoolVar(&baselines, "baselines", false, "also remove the last run and the passing ones that later runs are compared with; until the next one passes, probaci cannot tell that tests went missing")
	c.Flags().BoolVar(&dry, "dry-run", false, "report what would be removed")
	c.Flags().BoolVar(&caches, "caches", false, "also remove the dependency caches of every project")
	c.Flags().BoolVar(&all, "all", false, "also remove the containers and networks of other users and of runs still going, which then fail")
	c.Flags().BoolVar(&containers, "containers", false, "also remove containers and networks labelled probaci.run")
	return c
}

// pruneTemp removes the folders that steps of imported workflows use as RUNNER_TEMP and
// that a killed run left behind.
func pruneTemp(dir string, before time.Time, dry bool, res *CleanResult) (freed int64) {
	left, _ := filepath.Glob(filepath.Join(dir, "probaci.*"))
	n := 0
	for _, d := range left {
		fi, err := os.Lstat(d)
		if err != nil || !fi.IsDir() || fi.ModTime().After(before) || len(filepath.Base(d)) != len("probaci.XXXXXX") {
			continue
		}
		size := dirSize(d)
		if !dry && os.RemoveAll(d) != nil {
			continue // another user's
		}
		n, freed = n+1, freed+size
	}
	if n > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d temporary folder(s) of killed runs in %s", n, dir))
	}
	return freed
}

func dirSize(d string) int64 {
	var n int64
	_ = filepath.Walk(d, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			n += fi.Size()
		}
		return nil
	})
	return n
}

func cmdLicenses(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "licenses", Short: "Print the licences of the software inside this binary",
		Example: "  probaci licenses | less", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return printer(g).Emit(map[string]string{"notices": notices.Text}, func(w io.Writer) { fmt.Fprint(w, notices.Text) })
		},
	}
}

func cmdSchema(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:       "schema <config|agent-report|run-record>",
		Short:     "Print a published JSON Schema",
		Example:   "  probaci schema config > probaci.schema.json",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"config", "agent-report", "run-record"},
		RunE: func(c *cobra.Command, args []string) error {
			switch args[0] {
			case "config":
				_, err := os.Stdout.Write(config.SchemaJSON)
				return err
			case "agent-report":
				_, err := os.Stdout.Write(report.AgentReportSchema)
				return err
			case "run-record":
				_, err := os.Stdout.Write(report.RecordSchema)
				return err
			}
			return exitcode.New(exitcode.Usage, "unknown schema %q (config, agent-report, run-record)", args[0])
		},
	}
}

func mustJSON(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}
