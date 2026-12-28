// Package app is the operations both the CLI and the MCP server expose. Inputs and
// outputs are the documented JSON shapes, so `probaci <cmd> --json` and the MCP
// tool of the same name return identical documents.
package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/explain"
	"github.com/simtabi/probaci/src/internal/ghimport"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/settings"
	"github.com/simtabi/probaci/src/internal/store"
	"github.com/simtabi/probaci/src/internal/vcs"
)

// UseMachineSettings applies what the settings of this person and machine say about
// every project: where runs are kept and which version control to look for.
func UseMachineSettings() (*settings.Settings, error) {
	mine, err := settings.Load()
	if err != nil {
		return nil, err
	}
	store.Elsewhere, vcs.Only = settings.StateDir(mine), mine.VCS
	return mine, nil
}

// DetectInput selects a project.
type DetectInput struct {
	Path      string   `json:"path,omitempty" jsonschema:"project directory; defaults to the current directory"`
	Workflows []string `json:"-"` // files to import besides those in the usual folders
}

// DetectOutput is the detect result plus the import of its GitHub, Gitea and Forgejo workflows.
type DetectOutput struct {
	*detect.Result
	Workflows *ghimport.Result `json:"github_workflows,omitempty"`
}

// Detect inspects a project.
func Detect(in DetectInput) (*DetectOutput, error) {
	p := orDot(in.Path)
	res, err := detect.Run(p, detect.Options{})
	if err != nil {
		return nil, exitcode.New(exitcode.Usage, "%v", err)
	}
	out := &DetectOutput{Result: res}
	gi, err := ghimport.Import(res.Root, in.Workflows...)
	if err != nil && len(in.Workflows) > 0 {
		return nil, exitcode.New(exitcode.Usage, "%v", err)
	}
	if err == nil && len(gi.Workflows) > 0 {
		out.Workflows = gi
	}
	return out, nil
}

// Propose is the configuration init writes for a detected project: its own
// checks, and the jobs of its GitHub workflows.
func Propose(det *DetectOutput) *config.Config {
	cfg := config.Generate(det.Result)
	cfg.Guardrails.BaseBranch = gitx.DefaultBranch(det.Root)
	if det.Workflows == nil {
		return cfg
	}
	cfg.Jobs = append(cfg.Jobs, det.Workflows.Jobs...)
	for name, s := range det.Workflows.Services {
		if cfg.Services == nil {
			cfg.Services = map[string]config.Service{}
		}
		if had, ok := cfg.Services[name]; ok && !reflect.DeepEqual(had, s) {
			// The test jobs found in the project count on this one's user and database.
			for _, j := range det.Workflows.Jobs {
				if slices.Contains(j.Services, name) {
					det.Workflows.Unmapped = append(det.Workflows.Unmapped, ghimport.Unmapped{Job: j.Name, Reason: "service " + name + ": the project's own tests use one of this name with other settings, and that one is used"})
				}
			}
			continue
		}
		cfg.Services[name] = s
	}
	for _, s := range det.Workflows.Secrets {
		if cfg.Secrets == nil {
			cfg.Secrets = map[string]config.Secret{}
		}
		cfg.Secrets[s] = config.Secret{From: "env"}
	}
	return cfg
}

// RunInput is a run request. There is deliberately no field for tiers,
// guardrails, thresholds or spending: those live only in the protected config. What a
// person may relax for one run has no JSON name, so the MCP tool does not offer it.
type RunInput struct {
	Path            string             `json:"path,omitempty" jsonschema:"project directory; defaults to the current directory"`
	Tier            string             `json:"tier,omitempty" jsonschema:"pre-commit, pre-push or full; without it, pre-push, or the jobs named in jobs whatever their tier, or with only_failed the tier of the last run and whatever failed in it"`
	Jobs            []string           `json:"jobs,omitempty" jsonschema:"run only these jobs (guardrails still run)"`
	Skip            []string           `json:"-"` // leave these jobs out; the run is partial and cannot be posted
	ConfigFile      string             `json:"-"` // use this configuration instead of the project's; the run is partial and cannot be posted
	Detect          bool               `json:"-"` // for a project without .probaci.yml, run the checks init would write; the run is partial and cannot be posted
	ChangedOnly     bool               `json:"changed_only,omitempty" jsonschema:"run only jobs affected by changed files"`
	OnlyFailed      bool               `json:"only_failed,omitempty" jsonschema:"re-run only what failed in the last run"`
	TIA             bool               `json:"tia,omitempty" jsonschema:"run only the tests that the changed files can break, where a job has a tia command; the run is partial and cannot be posted"`
	Staged          bool               `json:"staged,omitempty" jsonschema:"test the git index instead of the work tree"`
	Committed       bool               `json:"committed,omitempty" jsonschema:"test the last commit instead of the files on disk"`
	Overrides       settings.Overrides `json:"-"` // what flags change of the configuration
	SkipUnavailable bool               `json:"-"` // without a container runtime, leave out the jobs that need one
	ReviewedOnly    bool               `json:"-"` // refuse a run that anything outside the reviewed file changes
	MaxReportBytes  int                `json:"max_report_bytes,omitempty" jsonschema:"cap for the compact report; default 4000"`
}

// Load finds and parses the config for path.
func Load(path string) (*config.Config, string, error) {
	cfgPath, root, err := config.Find(orDot(path))
	if err != nil {
		return nil, root, err
	}
	cfg, err := config.Load(cfgPath)
	return cfg, root, err
}

// HasConfig reports whether the project at path has a configuration, valid or not.
func HasConfig(path string) bool {
	_, _, err := config.Find(orDot(path))
	return err == nil
}

// ShownConfig is the configuration a run uses, defaults included.
type ShownConfig struct {
	Path   string
	Hash   string
	Config *config.Config
	JSON   string // masked
	YAML   string // masked
}

// ShowConfig loads the config for path. A literal credential in the file must not
// reach a terminal, a page or a log, so the texts are masked.
func ShowConfig(path string) (*ShownConfig, error) {
	cfg, root, err := Load(path)
	if err != nil {
		return nil, err
	}
	if _, err := settings.Apply(cfg, root, settings.Overrides{}); err != nil {
		return nil, err
	}
	j, err := json.Marshal(cfg)
	if err != nil {
		return nil, exitcode.New(exitcode.Internal, "%v", err)
	}
	y, err := config.Marshal(cfg)
	if err != nil {
		return nil, exitcode.New(exitcode.Internal, "%v", err)
	}
	var mask secrets.Masker
	return &ShownConfig{Path: filepath.Join(root, config.FileName), Hash: cfg.Hash(), Config: cfg, JSON: mask.String(string(j)), YAML: mask.String(string(y))}, nil
}

// snapshotConfig is the config in the index or the last commit, which is what the
// guardrails judge: jobs from an edit on disk would be checked by nobody. A config
// that git does not have yet is taken from disk.
func snapshotConfig(root string, disk *config.Config, staged bool) (*config.Config, error) {
	if !gitx.IsRepo(root) {
		return disk, nil
	}
	rev, where := "HEAD", config.FileName+" in the last commit"
	if staged {
		rev, where = "", config.FileName+" as staged"
	}
	raw, ok := gitx.Show(root, rev, config.FileName)
	if !ok {
		return disk, nil
	}
	return config.Parse([]byte(raw), where)
}

// Run executes a tier and returns the compact report and exit code.
func Run(ctx context.Context, in RunInput, events func(runner.Event)) (*report.AgentReport, exitcode.Code, error) {
	opt, err := prepare(in)
	if err != nil {
		return nil, exitcode.Of(err), err
	}
	opt.Events = events
	res, err := runner.Run(ctx, opt)
	if err != nil {
		return nil, exitcode.Of(err), err
	}
	return &res.Agent, res.Code, nil
}

// PlannedJob is a job as a run would treat it.
type PlannedJob struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Skip    string   `json:"skip,omitempty"` // why it would not run
	Dir     string   `json:"dir,omitempty"`
	Needs   []string `json:"needs,omitempty"`
	Install string   `json:"install,omitempty"`
	Run     string   `json:"run,omitempty"`
	Builtin string   `json:"builtin,omitempty"`
	Image   string   `json:"image,omitempty"`
	VM      string   `json:"vm,omitempty"`
	Network string   `json:"network,omitempty"`
	Timeout string   `json:"timeout,omitempty"`
}

// PlanResult is what `run --dry-run` prints.
type PlanResult struct {
	DryRun bool         `json:"dry_run"`
	Tier   string       `json:"tier"`
	Jobs   []PlannedJob `json:"jobs"`
}

// Plan says what Run would do with the same input. Nothing runs and nothing is written.
func Plan(in RunInput) (*PlanResult, error) {
	opt, err := prepare(in)
	if err != nil {
		return nil, err
	}
	items, err := runner.Plan(opt)
	if err != nil {
		return nil, err
	}
	res := &PlanResult{DryRun: true, Tier: opt.Request.Tier, Jobs: []PlannedJob{}}
	for _, it := range items {
		j := it.Job
		p := PlannedJob{Name: j.Name, Kind: j.Kind, Skip: it.Reason, Dir: j.Dir, Needs: j.Needs, Install: j.Install, Run: j.Run, Builtin: j.Builtin, VM: j.VM, Network: opt.Config.JobNetwork(j)}
		if j.Builtin == "" {
			p.Timeout = opt.Config.JobTimeout(j).String()
			if j.VM == "" && !runner.OnHost(opt.Config) {
				p.Image = opt.Config.Image(j)
			}
		}
		if ev := opt.Config.AI.Eval; j.Builtin == "eval" && p.Skip == "" && (ev == nil || !ev.Enabled) {
			p.Skip = "ai.eval.enabled is false"
		}
		res.Jobs = append(res.Jobs, p)
	}
	return res, nil
}

// prepare loads the config a run uses and turns the input into its options.
func prepare(in RunInput) (runner.Options, error) {
	if in.Staged && in.Committed {
		return runner.Options{}, exitcode.New(exitcode.Usage, "staged and committed name two different snapshots; choose one")
	}
	cfg, root, relaxed, err := chosenConfig(in)
	if err != nil {
		return runner.Options{}, err
	}
	if (in.Staged || in.Committed) && len(relaxed) == 0 {
		if cfg, err = snapshotConfig(root, cfg, in.Staged); err != nil {
			return runner.Options{}, err
		}
	}
	changed, err := settings.Apply(cfg, root, in.Overrides)
	if err != nil {
		return runner.Options{}, err
	}
	relaxed = append(relaxed, changed...)
	if in.ReviewedOnly && len(relaxed)+len(in.Skip) > 0 {
		return runner.Options{}, exitcode.New(exitcode.Usage, "this run has to be the one %s asks for, and it was changed: %s", config.FileName, strings.Join(append(relaxed, in.Skip...), "; "))
	}
	if in.Committed && gitx.IsRepo(root) {
		if co := vcs.Detect(root); co != nil && co.System != "git" {
			relaxed = append(relaxed, "--committed tests the "+co.System+" checkout, not the git commit")
		}
	}
	if cfg.Runner.Workspace == "checkout" {
		if in.Staged || in.Committed {
			return runner.Options{}, exitcode.New(exitcode.Usage, "with runner.workspace: checkout jobs work in the project itself, so neither the index nor a commit can be tested")
		}
		relaxed = append(relaxed, "jobs write to the checkout")
	}
	if in.SkipUnavailable {
		relaxed = append(relaxed, "--skip-unavailable")
	}
	var last *report.Record
	if in.OnlyFailed {
		if last, err = LastRecord(root, ""); err != nil {
			return runner.Options{}, exitcode.New(exitcode.Usage, "%v", err)
		}
	}
	anyTier := in.Tier == "" && (len(in.Jobs) > 0 || in.OnlyFailed)
	if anyTier && last != nil && len(in.Jobs) == 0 {
		in.Tier = last.Tier
	}
	in.Tier = cmp.Or(in.Tier, "pre-push")
	req := plan.Request{Tier: in.Tier, AnyTier: anyTier, Jobs: in.Jobs, Skip: in.Skip, Relaxed: relaxed, ChangedOnly: in.ChangedOnly, OnlyFailed: in.OnlyFailed, TIA: in.TIA, Last: last}
	if in.Tier == "pre-commit" && gitx.IsRepo(root) {
		req.ChangedOnly = true // pre-commit is defined as "changed files only"; without git it runs everything
	}
	return runner.Options{Root: root, Config: cfg, Request: req, Staged: in.Staged, Committed: in.Committed, MaxReportBytes: in.MaxReportBytes, SkipUnavailable: in.SkipUnavailable}, nil
}

// chosenConfig is the configuration a run uses, and what is said of it when it is not
// the project's own: a file nobody reviewed cannot vouch for a commit.
func chosenConfig(in RunInput) (*config.Config, string, []string, error) {
	switch {
	case in.ConfigFile != "" && in.Detect:
		return nil, "", nil, exitcode.New(exitcode.Usage, "config and detect name two configurations; choose one")
	case in.ConfigFile != "":
		cfg, err := config.Load(in.ConfigFile)
		if err != nil {
			return nil, "", nil, err
		}
		_, root, err := config.Find(orDot(in.Path))
		if err != nil {
			root = projectRoot(orDot(in.Path))
		}
		// What a run may spend is in the reviewed file only.
		if own, _, err := Load(in.Path); err == nil {
			cfg.AI = own.AI
		} else {
			cfg.AI.Mode, cfg.AI.Egress, cfg.AI.Record, cfg.AI.Eval = "offline", "fail", false, nil
		}
		return cfg, root, []string{"--config " + in.ConfigFile}, nil
	}
	cfg, root, err := Load(in.Path)
	if !in.Detect || err == nil || root != "" && (exists(filepath.Join(root, config.FileName)) || exists(filepath.Join(root, config.OldFileName))) {
		return cfg, root, nil, err // a file that is there is used, or its mistake reported
	}
	det, err := Detect(DetectInput{Path: in.Path})
	if err != nil {
		return nil, "", nil, err
	}
	raw, err := config.Marshal(Propose(det))
	if err != nil {
		return nil, "", nil, err
	}
	cfg, err = config.Parse(raw, "the detected configuration")
	return cfg, det.Root, []string{"--detect: no " + config.FileName}, err
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// projectRoot is the repository dir is in, or dir itself.
func projectRoot(dir string) string {
	if top := gitx.Toplevel(dir); top != "" {
		return top
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	return abs
}

// ProjectPlan is one project's part of a plan over several.
type ProjectPlan struct {
	Path     string      `json:"path"`
	ExitCode int         `json:"exit_code"`
	ExitName string      `json:"exit_name"`
	Error    string      `json:"error,omitempty"` // why there is no plan
	Plan     *PlanResult `json:"plan,omitempty"`
}

// MultiPlan is what `run --dry-run` prints for several projects.
type MultiPlan struct {
	DryRun   bool          `json:"dry_run"`
	Projects []ProjectPlan `json:"projects"`
}

// PlanMany plans the same request in each path. The code is the most serious of all.
func PlanMany(paths []string, in RunInput) (*MultiPlan, exitcode.Code) {
	out := &MultiPlan{DryRun: true}
	var codes []exitcode.Code
	for _, p := range paths {
		mine := in
		mine.Path = p
		one := ProjectPlan{Path: p}
		plan, err := Plan(mine)
		code := exitcode.Pass
		if err != nil {
			code, one.Error = exitcode.Of(err), err.Error()
		}
		one.Plan, one.ExitCode, one.ExitName = plan, int(code), code.Name()
		out.Projects, codes = append(out.Projects, one), append(codes, code)
	}
	return out, exitcode.Worst(codes...)
}

// ProjectRun is one project's part of a run over several.
type ProjectRun struct {
	Path     string              `json:"path"`
	ExitCode int                 `json:"exit_code"`
	ExitName string              `json:"exit_name"`
	Error    string              `json:"error,omitempty"` // why there is no report
	Report   *report.AgentReport `json:"report,omitempty"`
}

// MultiReport is the outcome of one tier over several projects.
type MultiReport struct {
	Status   string       `json:"status"`
	ExitCode int          `json:"exit_code"`
	ExitName string       `json:"exit_name"`
	Summary  string       `json:"summary"`
	Projects []ProjectRun `json:"projects"`
}

// Labels returns a short name for each path: its folder, with a number where two
// folders are called the same.
func Labels(paths []string) map[string]string {
	out, used := map[string]string{}, map[string]int{}
	for _, p := range paths {
		if out[p] != "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		name := filepath.Base(abs)
		if used[name]++; used[name] > 1 {
			name = fmt.Sprintf("%s (%d)", name, used[name])
		}
		out[p] = name
	}
	return out
}

// RunMany runs the same request in each path, parallel at a time. Every project
// keeps its own config and record; the exit code is the most serious of all.
func RunMany(ctx context.Context, paths []string, in RunInput, parallel int, events func(path string) func(runner.Event)) (*MultiReport, exitcode.Code) {
	out := &MultiReport{Projects: make([]ProjectRun, len(paths))}
	codes := make([]exitcode.Code, len(paths))
	var g sync.WaitGroup
	slots := make(chan struct{}, max(parallel, 1))
	seen := map[string]bool{}
	for i, p := range paths {
		one := &out.Projects[i]
		one.Path = p
		_, root, err := config.Find(p)
		if err != nil && (in.Detect || in.ConfigFile != "") {
			root, err = projectRoot(p), nil // neither needs a file of the project's own
		}
		if err == nil && seen[root] {
			err = exitcode.New(exitcode.Usage, "%s is the same project as an earlier path", p)
		}
		if err != nil {
			codes[i], one.Error = exitcode.Of(err), err.Error()
			continue
		}
		seen[root] = true
		g.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			mine := in
			mine.Path = p
			rep, code, err := Run(ctx, mine, events(p))
			codes[i], one.Report = code, rep
			if err != nil {
				one.Error = err.Error()
			}
		})
	}
	g.Wait()
	failed := 0
	for i, c := range codes {
		out.Projects[i].ExitCode, out.Projects[i].ExitName = int(c), c.Name()
		if c != exitcode.Pass {
			failed++
		}
	}
	worst := exitcode.Worst(codes...)
	out.ExitCode, out.ExitName = int(worst), worst.Name()
	out.Status = map[bool]string{true: "pass", false: "fail"}[worst == exitcode.Pass]
	out.Summary = fmt.Sprintf("%d of %d projects passed", len(paths)-failed, len(paths))
	return out, worst
}

// FailuresInput selects a past run.
type FailuresInput struct {
	Path           string `json:"path,omitempty"`
	RunID          string `json:"run_id,omitempty" jsonschema:"defaults to the last run"`
	MaxReportBytes int    `json:"max_report_bytes,omitempty"`
}

// LastRecord loads a run record (the last one when id is empty).
func LastRecord(root, id string) (*report.Record, error) {
	st := store.New(root)
	if id == "" {
		var err error
		if id, err = st.Last(); err != nil {
			return nil, err
		}
	}
	if !store.ValidRunID(id) {
		return nil, fmt.Errorf("%q is not a run ID", id)
	}
	var r report.Record
	if err := store.ReadJSON(filepath.Join(st.RunDir(id), "record.json"), &r); err != nil {
		return nil, errors.New("run " + id + " has no record")
	}
	return &r, nil
}

// Failures re-reads the last run without re-running.
func Failures(in FailuresInput) (*report.AgentReport, exitcode.Code, error) {
	_, root, err := config.Find(orDot(in.Path))
	if err != nil && root == "" {
		return nil, exitcode.ConfigError, err
	}
	r, err := LastRecord(root, in.RunID)
	if err != nil {
		return nil, exitcode.Usage, exitcode.New(exitcode.Usage, "%v", err)
	}
	a := report.Compact(r, in.MaxReportBytes)
	return &a, exitcode.Code(r.ExitCode), nil
}

// ExplainInput names a job, check kind, builtin or guardrail rule.
type ExplainInput struct {
	Path  string `json:"path,omitempty"`
	Topic string `json:"topic" jsonschema:"a job name, check kind, guardrail rule, or one of: tiers, exit-codes, approvals"`
}

// ExplainOutput is an explanation, or the list of topics when unknown.
type ExplainOutput struct {
	Found  bool          `json:"found"`
	Entry  explain.Entry `json:"entry"`
	Topics []string      `json:"topics,omitempty"`
}

// Explain describes a check.
func Explain(in ExplainInput) ExplainOutput {
	cfg, _, _ := Load(in.Path)
	e, ok := explain.Lookup(in.Topic, cfg)
	out := ExplainOutput{Found: ok, Entry: e}
	if !ok {
		out.Topics = explain.Topics()
		if cfg != nil {
			for _, j := range cfg.Jobs {
				out.Topics = append(out.Topics, j.Name)
			}
		}
		sort.Strings(out.Topics)
	}
	return out
}

// StatusInput selects a project.
type StatusInput struct {
	Path string `json:"path,omitempty"`
}

// StatusOutput summarises the project's probaci state.
type StatusOutput struct {
	Root       string   `json:"root"`
	Configured bool     `json:"configured"`
	ConfigHash string   `json:"config_hash,omitempty"`
	LastRun    string   `json:"last_run,omitempty"`
	LastTier   string   `json:"last_tier,omitempty"`
	LastStatus string   `json:"last_status,omitempty"`
	LastExit   string   `json:"last_exit,omitempty"`
	LastCommit string   `json:"last_commit,omitempty"`
	Partial    bool     `json:"last_partial,omitempty"`
	Runs       int      `json:"runs_on_disk"`
	Failures   int      `json:"last_failures"`
	Jobs       []string `json:"jobs,omitempty"`
}

// Status reports configuration and the last run.
func Status(in StatusInput) (*StatusOutput, error) {
	cfg, root, err := Load(in.Path)
	if err != nil && HasConfig(in.Path) {
		return nil, err // broken is not the same as none
	}
	out := &StatusOutput{Root: root, Configured: err == nil}
	if cfg != nil {
		out.ConfigHash = cfg.Hash()
		for _, j := range cfg.Jobs {
			out.Jobs = append(out.Jobs, j.Name)
		}
	}
	out.Runs = len(store.New(root).Runs())
	if r, err := LastRecord(root, ""); err == nil {
		out.LastRun, out.LastTier, out.LastStatus, out.LastExit, out.LastCommit, out.Partial = r.ID, r.Tier, r.Status, r.ExitName, r.Commit, r.Selection.Partial
		for _, j := range r.Jobs {
			out.Failures += len(j.Failures)
		}
	}
	return out, nil
}

// DoctorInput selects a project.
type DoctorInput struct {
	Path string `json:"path,omitempty"`
}

// Doctor checks the environment.
func Doctor(in DoctorInput) doctor.Report {
	cfg, root, err := Load(in.Path)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if cfg != nil && err == nil {
		_, err = settings.Apply(cfg, root, settings.Overrides{})
	}
	return doctor.Run(root, cfg, err)
}

func orDot(p string) string {
	if p == "" {
		return "."
	}
	return p
}
