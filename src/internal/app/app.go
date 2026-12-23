// Package app is the operations both the CLI and the MCP server expose. Inputs and
// outputs are the documented JSON shapes, so `local-ci <cmd> --json` and the MCP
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
	"sort"
	"sync"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/doctor"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/explain"
	"github.com/simtabi/local-ci/src/internal/ghimport"
	"github.com/simtabi/local-ci/src/internal/gitx"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/secrets"
	"github.com/simtabi/local-ci/src/internal/store"
)

// DetectInput selects a project.
type DetectInput struct {
	Path string `json:"path,omitempty" jsonschema:"project directory; defaults to the current directory"`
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
	if gi, err := ghimport.Import(res.Root); err == nil && len(gi.Workflows) > 0 {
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
// guardrails, thresholds or spending: those live only in the protected config.
type RunInput struct {
	Path           string   `json:"path,omitempty" jsonschema:"project directory; defaults to the current directory"`
	Tier           string   `json:"tier,omitempty" jsonschema:"pre-commit, pre-push or full; without it, pre-push, or the jobs named in jobs whatever their tier, or with only_failed the tier of the last run and whatever failed in it"`
	Jobs           []string `json:"jobs,omitempty" jsonschema:"run only these jobs (guardrails still run)"`
	ChangedOnly    bool     `json:"changed_only,omitempty" jsonschema:"run only jobs affected by changed files"`
	OnlyFailed     bool     `json:"only_failed,omitempty" jsonschema:"re-run only what failed in the last run"`
	Staged         bool     `json:"staged,omitempty" jsonschema:"test the git index instead of the work tree"`
	Committed      bool     `json:"committed,omitempty" jsonschema:"test the last commit instead of the files on disk"`
	MaxReportBytes int      `json:"max_report_bytes,omitempty" jsonschema:"cap for the compact report; default 4000"`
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
		p := PlannedJob{Name: j.Name, Kind: j.Kind, Skip: it.Reason, Dir: j.Dir, Needs: j.Needs, Install: j.Install, Run: j.Run, Builtin: j.Builtin, VM: j.VM, Network: j.Network}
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
	cfg, root, err := Load(in.Path)
	if err != nil {
		return runner.Options{}, err
	}
	if in.Staged || in.Committed {
		if cfg, err = snapshotConfig(root, cfg, in.Staged); err != nil {
			return runner.Options{}, err
		}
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
	req := plan.Request{Tier: in.Tier, AnyTier: anyTier, Jobs: in.Jobs, ChangedOnly: in.ChangedOnly, OnlyFailed: in.OnlyFailed, Last: last}
	if in.Tier == "pre-commit" && gitx.IsRepo(root) {
		req.ChangedOnly = true // pre-commit is defined as "changed files only"; without git it runs everything
	}
	return runner.Options{Root: root, Config: cfg, Request: req, Staged: in.Staged, Committed: in.Committed, MaxReportBytes: in.MaxReportBytes}, nil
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

// StatusOutput summarises the project's local-ci state.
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
	return doctor.Run(root, cfg, err)
}

func orDot(p string) string {
	if p == "" {
		return "."
	}
	return p
}
