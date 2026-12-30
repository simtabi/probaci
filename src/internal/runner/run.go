package runner

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/probaci/src/internal/aiproxy"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/egress"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/notify"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/store"
	"github.com/simtabi/probaci/src/internal/version"
)

// Options configure one run.
type Options struct {
	Root           string
	Config         *config.Config
	Request        plan.Request
	Staged         bool // pre-commit: run against the git index only
	Committed      bool // run against the last commit only
	MaxReportBytes int
	Events         func(Event) // called for one event at a time
	Executor       Executor    // overrides isolation (tests)
	SigningDir     string      // where the ed25519 key lives; "" = user config dir
	NoSign         bool
	// SkipUnavailable leaves out the jobs that need a container runtime where there is
	// none. The run is partial.
	SkipUnavailable bool
	CacheDir        string // shared dependency caches; "" = user cache dir
}

// Result is a finished run.
type Result struct {
	Record *report.Record
	Agent  report.AgentReport
	Code   exitcode.Code
}

type engine struct {
	opt      Options
	cfg      *config.Config
	st       *store.Store
	rec      *report.Record
	runDir   string
	work     string
	exec     Executor
	execErr  error
	masker   *secrets.Masker
	proxy    *egress.Proxy
	ai       *aiproxy.Server
	unseen   string // why there is no proxy although a job had a route, or ""
	hostAddr string
	network  string            // per-run internal network when services run
	regNet   string            // the same services, on a network that reaches the proxy
	svcErr   map[string]string // services that did not start, and why
	tokens   map[string]string // proxy token to job name
	slugs    map[string]string // folder name to the job that has it
	golds    *goldens
	evalSums map[string]string // project files as they were before any job ran
	svcPass  string
	mu       sync.Mutex
	results  map[string]*report.JobResult
	installs map[string]*installResult
	workMu   sync.RWMutex // held for writing while an install changes work
	instMu   sync.Mutex
	events   *emitter
	chosen   map[string]plan.Item // the jobs with a tia command, under --tia
	hooked   []report.JobResult   // the commands before the run
	hookSaid map[string]bool      // what was printed about hooks

	oldTimes map[string]time.Time // of the reports in a checkout that jobs work in

	signMu      sync.Mutex
	signChecked map[string]string // image to what is wrong with its signature
}

type installResult struct {
	once   sync.Once
	ok     bool
	msg    string
	status string // of the jobs that needed it, when it did not work
}

// Run executes a run end to end. It returns an error only for problems that
// prevent a record from being written; a failing check is a normal Result.
func Run(ctx context.Context, opt Options) (*Result, error) {
	cfg := opt.Config
	st := store.New(opt.Root)
	id := store.NewRunID()
	dir, err := st.Create(id)
	if err != nil {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	e := &engine{opt: opt, cfg: cfg, st: st, runDir: dir, work: filepath.Join(dir, "work"), masker: &secrets.Masker{}, results: map[string]*report.JobResult{}, installs: map[string]*installResult{}, signChecked: map[string]string{}, oldTimes: map[string]time.Time{}, hookSaid: map[string]bool{}, events: &emitter{to: opt.Events, runID: id}}
	recorded := false
	defer func() {
		// The snapshot is evidence only while the run is fresh; drop it to save disk. A
		// run that ended before its record was written leaves nothing worth keeping.
		e.restoreTimes()
		removeTree(e.work)
		removeTree(filepath.Join(e.runDir, "workspaces"))
		if !recorded {
			_ = os.RemoveAll(dir)
		}
	}()
	started := time.Now()
	e.rec = &report.Record{
		RecordVersion: version.RecordVersion, ID: id, Tool: version.Version, Project: cfg.Project, Root: opt.Root,
		Tier: opt.Request.Tier, ConfigHash: cfg.Hash(), Started: started.UTC().Format(time.RFC3339), Dir: dir,
		Host: report.Host{OS: runtime.GOOS, Arch: runtime.GOARCH}, Images: map[string]string{},
	}
	if gitx.IsRepo(opt.Root) {
		e.rec.Commit = gitx.HEAD(opt.Root)
		e.rec.Branch = gitx.Branch(opt.Root)
		e.rec.Dirty = gitx.Dirty(opt.Root) || gitx.SubmodulesChanged(opt.Root)
	}
	base := guard.ResolveBase(opt.Root, cfg)
	e.rec.BaseCommit = base.Commit
	req, items, err := choose(opt, cfg, e.rec.Commit, e.rec.BaseCommit)
	if err != nil {
		return nil, err
	}
	e.opt.Request = req
	e.rec.Selection = report.Selection{Jobs: req.Jobs, Skip: req.Skip, Relaxed: req.Relaxed, ChangedOnly: req.ChangedOnly, OnlyFailed: req.OnlyFailed, TIA: req.TIA, Staged: opt.Staged, Partial: plan.Partial(req), Changed: capList(req.Changed, 50)}

	budget := cfg.TierBudget(req.Tier)
	if req.AnyTier {
		budget = cfg.TierBudget("full") // a job of a slower tier may be among them
	}
	rctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	if opt.Committed {
		if e.rec.Selection.Committed, err = CommittedSnapshot(rctx, opt.Root, e.work); err != nil {
			return nil, exitcode.New(exitcode.Environment, "snapshot: %v", err)
		}
	} else if _, err := Snapshot(opt.Root, e.work, opt.Staged); err != nil {
		return nil, exitcode.New(exitcode.Environment, "snapshot: %v", err)
	}
	// The tree may have changed since it was read above. Clean must hold on both
	// sides of the copy, or the record would vouch for content in no commit.
	if e.rec.Commit != "" && (gitx.HEAD(opt.Root) != e.rec.Commit || gitx.Dirty(opt.Root) || gitx.SubmodulesChanged(opt.Root)) {
		e.rec.Dirty = true
	}
	if opt.Request.Relaxed != nil {
		fmt.Fprintf(os.Stderr, "probaci: this run is partial and cannot be posted: %s\n", strings.Join(opt.Request.Relaxed, "; "))
	}
	if err := e.markOldReports(cfg.Jobs); err != nil {
		return nil, exitcode.New(exitcode.Environment, "read the snapshot: %v", err)
	}
	e.chosen = map[string]plan.Item{}
	for _, it := range items {
		if it.Skip {
			continue
		}
		if it.TIA || it.Only != nil {
			e.chosen[it.Job.Name] = it
		}
		switch it.Job.Builtin {
		case "golden":
			e.golds = e.loadGoldens()
		case "eval":
			if e.evalSums, err = checksums(e.work); err != nil {
				return nil, exitcode.New(exitcode.Environment, "read the snapshot: %v", err)
			}
		}
	}
	e.pickExecutor(items)
	if c, ok := e.exec.(Container); ok && cfg.Runner.Clean {
		_, notes := PruneContainers(rctx, RuntimeCommand(c.Bin), false, false)
		for _, n := range notes {
			fmt.Fprintln(os.Stderr, "probaci: leftover containers: "+n)
		}
	}
	if err := e.startServers(items); err != nil {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	defer e.stopServers()

	var pre, cmds, post []config.Job
	for _, it := range items {
		if it.Skip {
			e.results[it.Job.Name] = &report.JobResult{Name: it.Job.Name, Kind: it.Job.Kind, Dir: it.Job.Dir, Status: report.StatusSkipped, Reason: it.Reason, Runner: "-"}
			continue
		}
		switch it.Job.Builtin {
		case "guardrails", "secret-scan":
			pre = append(pre, it.Job)
		case "":
			cmds = append(cmds, it.Job)
		default:
			post = append(post, it.Job)
		}
	}
	sort.SliceStable(post, func(i, j int) bool { return postRank(post[i].Builtin) < postRank(post[j].Builtin) })
	names := []string{}
	for _, h := range cfg.Hooks {
		if h.At == "before" && h.Run != "" {
			names = append(names, hookJob(h).Name)
		}
	}
	total := len(names) + len(pre) + len(cmds) + len(post)
	e.events.total = total
	for _, it := range items {
		if !it.Skip {
			names = append(names, it.Job.Name)
		}
	}
	e.events.send(Event{Type: EventPlan, Jobs: names, Total: total, Uncommitted: e.rec.Dirty && !opt.Staged && !opt.Committed})
	run := func(j config.Job, do func(context.Context, config.Job) *report.JobResult) {
		e.events.send(Event{Type: EventStart, Job: j.Name})
		r := do(rctx, j)
		e.store(r)
		e.events.finish(r, e.masker.String)
		e.tell(rctx, "job", notify.JobEnded, r)
	}
	e.tell(rctx, "before", notify.Started, nil)
	for _, j := range pre {
		run(j, e.builtin)
	}
	broken := e.before(rctx)
	if broken != nil {
		why := "it needs " + broken.Name + ", which did not pass"
		for _, j := range cmds {
			r := &report.JobResult{Name: j.Name, Kind: j.Kind, Dir: j.Dir, Status: report.StatusSkipped, Runner: "-", Reason: why, Warnings: []string{"not run: " + why}}
			e.store(r)
			e.events.finish(r, e.masker.String)
		}
		cmds = nil
	}
	if len(cmds) > 0 {
		e.startServices(rctx, cmds)
		e.inOrder(cmds, func(j config.Job) { run(j, e.job) })
		e.stopServices()
		if cfg.Runner.Workspace == "shared" {
			// Later jobs may merge or rewrite a report, so what is there now counts.
			out := filepath.Join(e.runDir, "jobs", "shared-workspace", "out")
			err := e.keepResults(e.work, out)
			if err == nil && fileExists(out) {
				err = e.maskOutputs(out)
			}
			if err != nil {
				_ = os.RemoveAll(out) // unmasked files must not stay
				return nil, exitcode.New(exitcode.Environment, "keep the reports: %v", err)
			}
		}
	}
	for _, j := range post {
		run(j, e.builtin)
	}

	// Assemble the record in config order.
	e.rec.Jobs = append(e.rec.Jobs, e.hooked...)
	for _, it := range items {
		if r, ok := e.results[it.Job.Name]; ok {
			if req.TIA && it.Job.TIA != "" && (!it.Skip || strings.HasPrefix(it.Reason, "--tia")) {
				r.Selected = it.Reason
			} else if it.Only != nil {
				r.Selected = cmp.Or(r.Selected, it.Reason)
			}
			e.rec.Jobs = append(e.rec.Jobs, *r)
		}
	}
	e.rec.TestsExecuted = report.TestsExecuted(e.rec.Jobs)
	e.rec.TestCount = len(e.rec.TestsExecuted)
	for _, j := range e.rec.Jobs {
		if j.Status == report.StatusFlaky {
			e.rec.Flaky = append(e.rec.Flaky, j.Name)
		}
		for _, t := range j.FlakyTests {
			e.rec.Flaky = append(e.rec.Flaky, j.Name+"::"+t)
		}
	}
	if e.proxy != nil {
		for _, ev := range e.proxy.Events("") {
			ev.Job = e.tokenJob(ev.Job)
			e.rec.Egress = append(e.rec.Egress, ev)
		}
	}
	if e.ai != nil {
		e.rec.AISpendUSD = e.ai.Stats().SpendUSD
	}
	// Test-count regression against the last passing run of this tier.
	// A run that was cut off cannot pass, and which tests it did not reach says nothing.
	cut := slices.ContainsFunc(e.rec.Jobs, func(j report.JobResult) bool {
		return j.Status == report.StatusCancelled || j.Status == report.StatusTimeout
	})
	if !e.rec.Selection.Partial && !cut && broken == nil {
		if prev := e.lastPassing(base.Rules.BaseBranch); prev != nil {
			dropped := guard.CompareTests(prev, e.rec, base.Rules.MaxTestDrop)
			// These come after the diff rules, so a person's approvals are applied again.
			_, err := guard.ApplyApprovals(opt.Root, base.Rules, base.Commit, dropped)
			// The guardrails job reports an unusable approvals file only when its own
			// findings or the change involve it, so say so here when these do.
			if err != nil && len(dropped) > 0 && !slices.ContainsFunc(e.rec.Guardrails, func(v report.Violation) bool { return v.Rule == guard.RuleApprovalInvalid }) {
				dropped = append(dropped, report.Violation{Rule: guard.RuleApprovalInvalid, File: base.Rules.ApprovalsFile, Message: err.Error()})
			}
			e.rec.Guardrails = append(e.rec.Guardrails, dropped...)
		}
	}
	e.missed()
	code := e.exitCode(rctx, ctx)
	finished := time.Now()
	e.rec.Finished = finished.UTC().Format(time.RFC3339)
	e.rec.DurationMS = finished.Sub(started).Milliseconds()
	e.rec.ExitCode, e.rec.ExitName = int(code), code.Name()
	e.rec.Status = map[bool]string{true: "pass", false: "fail"}[code == exitcode.Pass]

	if !opt.NoSign {
		key, err := report.SigningKey(firstNonEmpty(opt.SigningDir, report.KeyDir()))
		if err != nil {
			fmt.Fprintf(os.Stderr, "probaci: the run record is not signed, so it cannot be posted: %v\n", err)
		}
		report.Finalize(e.rec, key)
	} else {
		report.Finalize(e.rec, nil)
	}
	agent := report.Compact(e.rec, opt.MaxReportBytes)
	if err := e.write(agent); err != nil {
		return nil, exitcode.New(exitcode.Environment, "write run record: %v", err)
	}
	recorded = true
	diag.Log().Info("run", "id", id, "tier", req.Tier, "project", opt.Root, "exit", int(code), "partial", e.rec.Selection.Partial)
	e.tell(ctx, "after", notify.Ended, nil)
	return &Result{Record: e.rec, Agent: agent, Code: code}, nil
}

// inOrder runs the jobs in config order, as many at once as the config allows, each
// after those it needs. One whose need did not pass is recorded as skipped.
func (e *engine) inOrder(jobs []config.Job, run func(config.Job)) {
	waiting, running, done := slices.Clone(jobs), 0, make(chan struct{})
	inRun := map[string]bool{} // a need that is not part of this run holds nothing back
	for _, j := range jobs {
		inRun[j.Name] = true
	}
	for len(waiting) > 0 || running > 0 {
		next := slices.IndexFunc(waiting, func(j config.Job) bool {
			return !slices.ContainsFunc(j.Needs, func(n string) bool { return inRun[n] && e.result(n) == nil })
		})
		if next < 0 || running >= max(1, e.cfg.Runner.Parallel) {
			<-done // needs never form a circle, so something is running
			running--
			continue
		}
		j := waiting[next]
		waiting = slices.Delete(waiting, next, next+1)
		failed := slices.IndexFunc(j.Needs, func(n string) bool {
			r := e.result(n)
			return inRun[n] && r.Status != report.StatusPass && r.Status != report.StatusFlaky
		})
		if failed >= 0 {
			why := "it needs " + j.Needs[failed] + ", which did not pass"
			r := &report.JobResult{Name: j.Name, Kind: j.Kind, Dir: j.Dir, Status: report.StatusSkipped, Runner: "-",
				Reason: why, Warnings: []string{"not run: " + why}}
			e.store(r)
			e.events.finish(r, e.masker.String)
			continue
		}
		running++
		go func() {
			run(j)
			done <- struct{}{}
		}()
	}
}

func (e *engine) result(job string) *report.JobResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.results[job]
}

// Plan lists what Run would do with opt, without running or writing anything.
func Plan(opt Options) ([]plan.Item, error) {
	commit := ""
	if gitx.IsRepo(opt.Root) {
		commit = gitx.HEAD(opt.Root)
	}
	_, items, err := choose(opt, opt.Config, commit, guard.ResolveBase(opt.Root, opt.Config).Commit)
	return items, err
}

// choose completes the request with the changed files and selects the jobs.
func choose(opt Options, cfg *config.Config, commit, base string) (plan.Request, []plan.Item, error) {
	req := opt.Request
	if (req.ChangedOnly || req.TIA) && req.Changed == nil {
		// Without the list every job would be skipped as "not affected".
		var err error
		switch {
		case opt.Staged:
			req.Changed, err = gitx.Staged(opt.Root)
		case opt.Committed && gitx.IsRepo(opt.Root) && (base == "" || base == commit):
			req.ChangedOnly, req.TIA = false, false // nothing says what the commit changed
		case opt.Committed && gitx.IsRepo(opt.Root):
			req.Changed, err = gitx.Committed(opt.Root, base)
		default:
			req.Changed, err = gitx.Changed(opt.Root, base)
		}
		if err != nil {
			return req, nil, exitcode.New(exitcode.Environment, "list changed files: %v", err)
		}
		for _, f := range req.Changed {
			if _, err := os.Lstat(filepath.Join(opt.Root, filepath.FromSlash(f))); err != nil {
				req.Deleted = append(req.Deleted, f)
			}
		}
	}
	items, err := plan.Select(cfg, req)
	if err != nil {
		return req, nil, exitcode.New(exitcode.Usage, "%v", err)
	}
	inTier := func(j config.Job) bool { return slices.Contains(j.Tiers, req.Tier) }
	failed := func(it plan.Item) bool {
		return !it.Skip && it.Job.Builtin != "guardrails" && it.Job.Builtin != "egress"
	}
	some := slices.ContainsFunc(cfg.Jobs, inTier) || req.AnyTier && (len(req.Jobs) > 0 || slices.ContainsFunc(items, failed))
	if !some {
		return req, nil, exitcode.New(exitcode.ConfigError, "no job runs in tier %s, so it would pass without checking anything; add the tier to a job in %s", req.Tier, config.FileName)
	}
	return req, items, nil
}

func capList(l []string, n int) []string {
	if len(l) > n {
		return append(append([]string{}, l[:n]...), fmt.Sprintf("... %d more", len(l)-n))
	}
	return l
}

func postRank(b string) int {
	return map[string]int{"sbom": 0, "license": 1, "coverage": 2, "golden": 3, "eval": 4, "egress": 9}[b]
}

func (e *engine) store(r *report.JobResult) {
	e.mu.Lock()
	e.results[r.Name] = r
	e.mu.Unlock()
}

func (e *engine) lastPassing(base string) *report.Record {
	for _, branch := range []string{base, e.rec.Branch} {
		if id := e.st.LastPassing(e.rec.Tier, branch); id != "" {
			var r report.Record
			if store.ReadJSON(filepath.Join(e.st.RunDir(id), "record.json"), &r) == nil {
				return &r
			}
			fmt.Fprintf(os.Stderr, "probaci: test counts were not compared: run %s, the last to pass on %s, is gone\n", id, branch)
		}
	}
	return nil
}

// OnHost reports whether jobs without a VM run as processes on this machine. Inside
// probaci's own image the image is the sandbox, and there is no container runtime to
// nest into, so the override is honoured only there.
func OnHost(cfg *config.Config) bool {
	return cfg.Runner.Isolation == "host" || os.Getenv("PROBACI_ISOLATION") == "host" && insideContainer()
}

func (e *engine) pickExecutor(items []plan.Item) {
	if e.opt.Executor != nil {
		e.exec = e.opt.Executor
		e.rec.Host.Runtime = e.exec.Name()
		return
	}
	switch {
	case OnHost(e.cfg):
		e.exec = Host{}
	default:
		bin, err := DetectRuntime(e.cfg.Runner.Runtime)
		if err != nil {
			e.execErr = err
			return
		}
		e.exec = Container{Bin: bin}
	}
	e.rec.Host.Runtime = e.exec.Name()
}

func (e *engine) inContainer() bool {
	_, ok := e.exec.(Container)
	return ok
}

func (e *engine) startServers(items []plan.Item) error {
	needProxy := false
	for _, it := range items {
		if n := e.cfg.JobNetwork(it.Job); !it.Skip && (n == "registry" || n == "open") {
			needProxy = true
		}
	}
	listen := "127.0.0.1:0"
	e.hostAddr = "127.0.0.1"
	if e.inContainer() {
		// Containers reach the host through host.docker.internal, which is not the
		// loopback interface; the proxy authenticates every request by job token.
		listen = "0.0.0.0:0"
		e.hostAddr = "host.docker.internal"
	}
	if needProxy {
		p, err := egress.Start(listen)
		switch {
		case err == nil:
			e.proxy = p
		case e.inContainer():
			return fmt.Errorf("egress proxy: %w", err)
		default:
			e.unseen = err.Error()
		}
		// On the host runner the proxy is advisory (a host process can ignore proxy
		// variables), so a host that forbids listening runs without it.
	}
	if !e.cfg.AIDeclared() {
		return nil
	}
	ai := e.cfg.AI
	opt := aiproxy.Options{Mode: ai.Mode, Record: ai.Record, Dir: filepath.Join(e.opt.Root, ai.Recordings)}
	if ai.LocalModel != nil {
		opt.LocalModel = ai.LocalModel.Model
		opt.LocalURL = ai.LocalModel.URL
		if opt.LocalURL == "" {
			opt.LocalURL = "http://127.0.0.1:11434/v1" // Ollama's OpenAI-compatible endpoint
			if ai.LocalModel.Backend == "llamacpp" {
				opt.LocalURL = "http://127.0.0.1:8080/v1"
			}
		}
	}
	if opt.Mode == "live" {
		opt.Mode = "offline" // live is only ever enabled inside the eval builtin
	}
	opt.Token = token()
	s, err := aiproxy.Start(listen, opt)
	if err != nil {
		return fmt.Errorf("ai proxy: %w", err)
	}
	e.ai = s
	return nil
}

func (e *engine) stopServers() {
	if e.proxy != nil {
		_ = e.proxy.Close()
	}
	if e.ai != nil {
		_ = e.ai.Close()
	}
}

func token() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// CacheRoot is where dependency caches live on this machine: dir, else
// $PROBACI_CACHE_DIR, else the user's cache folder.
func CacheRoot(dir string) string {
	if d := firstNonEmpty(dir, os.Getenv("PROBACI_CACHE_DIR")); d != "" {
		return d
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "probaci")
	}
	return ""
}

// proxyFor is the proxy's address for the job that tok stands for. The password says
// nothing, but without one Python's requests leaves the name out too.
func (e *engine) proxyFor(tok, addr string) string {
	return "http://" + tok + ":x@" + e.hostAddr + ":" + portOf(addr)
}

// ProjectCaches is the folder in CacheRoot that holds one cache per project. The
// user may choose CacheRoot, so the name cannot be mistaken for theirs.
const ProjectCaches = "probaci-projects"

// cacheDir is this project's cache. Every job can write to it, so another project
// must not read from it.
func (e *engine) cacheDir() string {
	root := CacheRoot(e.opt.CacheDir)
	if root == "" {
		return ""
	}
	return filepath.Join(root, ProjectCaches, store.Slug(filepath.Base(e.opt.Root))+"-"+shortHash(e.opt.Root))
}

func (e *engine) jobDirs(name string) (log, out string, err error) {
	slug := store.Slug(name)
	e.mu.Lock()
	if e.slugs == nil {
		e.slugs = map[string]string{}
	}
	key := strings.ToLower(slug) // some filesystems ignore case
	if other, taken := e.slugs[key]; taken && other != name {
		slug += "-" + shortHash(name)
	} else {
		e.slugs[key] = name
	}
	e.mu.Unlock()
	base := filepath.Join(e.runDir, "jobs", slug)
	out = filepath.Join(base, "out")
	if err = os.MkdirAll(out, 0o755); err != nil {
		return "", "", err
	}
	return filepath.Join(base, "log.txt"), out, nil
}

// job runs one command job with at most one retry.
func (e *engine) job(ctx context.Context, j config.Job) *report.JobResult {
	r := &report.JobResult{Name: j.Name, Kind: j.Kind, Dir: j.Dir, Image: e.image(j), Platform: e.cfg.JobPlatform(j)}
	if r.Platform != "" && !strings.HasSuffix(r.Platform, "/"+runtime.GOARCH) {
		r.Emulated = true
	}
	ex := e.exec
	var vmCfg *config.VM
	if j.VM != "" {
		v := e.cfg.VMs[j.VM]
		vmCfg = &v
		ex = VMExec{}
	}
	if ex == nil && e.opt.SkipUnavailable {
		r.Status, r.Runner, r.Reason = report.StatusSkipped, "-", "no container runtime here, and --skip-unavailable was given"
		r.Warnings = []string{"not run: " + e.execErr.Error()}
		return r
	}
	if ex == nil {
		r.Status, r.Runner, r.Reason = report.StatusError, "-", e.execErr.Error()
		r.Failures = []report.Failure{{Job: j.Name, Check: j.Kind, Message: e.execErr.Error(), Next: "probaci doctor"}}
		return r
	}
	r.Runner = ex.Name()
	if !e.inContainer() && vmCfg == nil {
		r.Image = ""
	} else if vmCfg == nil {
		e.mu.Lock()
		e.rec.Images[j.Name] = r.Image
		e.mu.Unlock()
		if why := e.unsigned(ctx, e.cfg.Image(j)); why != "" && e.cfg.Runner.Signer.Advice {
			r.Warnings = append(r.Warnings, why)
		} else if why != "" {
			r.Status, r.Reason = report.StatusError, why
			r.Failures = []report.Failure{{Job: j.Name, Check: j.Kind, Message: why, Next: "probaci doctor"}}
			return r
		}
	}
	logPath, out, err := e.jobDirs(j.Name)
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return r
	}
	r.LogPath, r.OutDir = logPath, out
	if j.Install != "" && vmCfg == nil {
		if ok, msg, status := e.install(ctx, j); !ok {
			r.Status, r.Reason = status, "dependency install failed"
			switch status {
			case report.StatusTimeout:
				r.Reason = "dependency install timed out"
			case report.StatusCancelled:
				r.Reason = "run cancelled or tier budget exhausted"
			}
			r.Failures = []report.Failure{{Job: j.Name, Check: "install", Message: msg, Next: "probaci explain install"}}
			return r
		}
	}
	if why := e.serviceProblem(j); why != "" {
		r.Status, r.Reason = report.StatusError, why
		r.Failures = []report.Failure{{Job: j.Name, Check: j.Kind, Message: why, Next: "probaci doctor"}}
		return r
	}
	work, drop, err := e.workspace(filepath.Base(filepath.Dir(out)))
	if err != nil {
		r.Status, r.Reason = report.StatusError, "copy the project for this job: "+err.Error()
		return r
	}
	defer drop()
	env, secretEnv, err := e.jobEnv(j)
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		r.Failures = []report.Failure{{Job: j.Name, Check: j.Kind, Message: err.Error(), Next: "probaci explain secrets"}}
		return r
	}
	start := time.Now()
	attempts := 0
	var firstFailTests map[string]bool
	narrowed, retried := e.chosen[j.Name].Only, false
	for {
		attempts++
		code, parsed, status, reason := e.attempt(ctx, ex, j, env, secretEnv, vmCfg, logPath, work, out, attempts)
		r.ExitCode, r.Status, r.Reason = code, status, reason
		r.Failures, r.Tests = parsed.Failures, parsed.Tests
		if narrowed != nil && ctx.Err() == nil && (status == report.StatusPass || status == report.StatusFail) && !ranAll(narrowed, parsed.Tests) {
			// A test was renamed, or the tool did not find it by its name.
			j.Run, narrowed = e.chosen[j.Name].Whole, nil
			r.Selected = "every test: not every test that failed before ran by its name"
			continue
		}
		if status == report.StatusFail && !retried && j.Retries > 0 && ctx.Err() == nil {
			firstFailTests, retried = failedTests(parsed), true
			continue
		}
		if retried && status == report.StatusPass {
			r.Status = report.StatusFlaky
			r.Reason = "failed on the first attempt, passed on the retry"
			for t := range firstFailTests {
				r.FlakyTests = append(r.FlakyTests, t)
			}
			sort.Strings(r.FlakyTests)
		}
		break
	}
	r.Attempts = attempts
	if j.JUnit != "" && r.Status == report.StatusPass && len(r.Tests) == 0 {
		r.Warnings = append(r.Warnings, "the test report lists no tests, so this pass says nothing about them")
	}
	r.DurationMS = time.Since(start).Milliseconds()
	return r
}

func failedTests(p report.Parsed) map[string]bool {
	m := map[string]bool{}
	for _, t := range p.Tests {
		if t.Status == "fail" {
			m[t.Name] = true
		}
	}
	return m
}

func (e *engine) attempt(ctx context.Context, ex Executor, j config.Job, env, secretEnv map[string]string, vmCfg *config.VM, logPath, work, out string, n int) (int, report.Parsed, string, string) {
	var before firstReports
	if n > 1 {
		var err error
		before, err = e.ageReports(work, out, j)
		_ = os.RemoveAll(out)
		_ = os.MkdirAll(out, 0o755)
		if err != nil {
			return -1, report.Parsed{}, report.StatusError, "set the first attempt's reports aside: " + err.Error()
		}
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return -1, report.Parsed{}, report.StatusError, err.Error()
	}
	if n > 1 {
		fmt.Fprintf(f, "\n----- probaci: retry (attempt %d) -----\n", n)
	}
	for _, s := range j.Services {
		if len(e.cfg.Service(s).Ready) == 0 && n == 1 && e.network != "" && j.VM == "" {
			fmt.Fprintf(f, "probaci: service %s was started; probaci has no way to see when it is ready, so wait for it in run, or set ready under services\n", s)
		}
	}
	if it, ok := e.chosen[j.Name]; ok && it.Only != nil && j.Run != it.Whole {
		fmt.Fprintf(f, "probaci: --only-failed runs %s\n", it.Reason)
	} else if ok && it.TIA {
		if err := os.WriteFile(filepath.Join(out, "changed.txt"), []byte(strings.Join(it.Files, "\x00")), 0o644); err != nil {
			f.Close()
			return -1, report.Parsed{}, report.StatusError, err.Error()
		}
		fmt.Fprintf(f, "probaci: --tia runs %s\n", it.Reason)
	}
	mw, flush := e.output(f, j.Name)
	jctx, cancel := context.WithTimeout(ctx, e.cfg.JobTimeout(j))
	defer cancel()
	script := j.Run
	if j.Install != "" && vmCfg != nil {
		// The guest is reset for every job, so dependencies are installed each time.
		// In a shell of its own, as it may change to another folder.
		script = "(\n" + j.Install + "\n) || { echo 'probaci: install failed' >&2; exit 1; }\n" + script
	}
	if j.Tool != "" {
		script = toolCheck(j.Tool) + script
	}
	if e.inContainer() && vmCfg == nil {
		script = fetchNodeTools(e.work, j) + fetchRustTools(j) + fetchPythonTools(j) + script
	}
	// Every executor sets $PROBACI_OUT for the place the job runs in. The script
	// keeps the variable: a path pasted into it would be read as shell.
	spec := Spec{RunID: e.rec.ID, Job: j.Name, Image: e.image(j), PIDs: e.cfg.Runner.PIDs, Platform: e.cfg.JobPlatform(j), Work: work, Subdir: j.Dir, Out: out,
		Script: script, Env: env, Secrets: secretEnv, Network: e.networkFor(j), CPUs: e.cfg.Runner.CPUs, Memory: e.cfg.Runner.Memory, Stdout: mw, VM: vmCfg}
	e.started(&spec)
	diag.Log().Debug("start", "job", j.Name, "runner", ex.Name(), "image", spec.Image, "network", spec.Network, "timeout", e.cfg.JobTimeout(j).String(), "attempt", n)
	spec.Socket = j.Socket
	if e.inContainer() && vmCfg == nil {
		if spec.Caches = e.cacheDir(); spec.Caches != "" { // else the runtime makes it, as root
			if err := os.MkdirAll(spec.Caches, 0o755); err != nil {
				return -1, report.Parsed{}, report.StatusError, err.Error()
			}
		}
		if spec.Network == "registry" && len(j.Services) > 0 {
			spec.ServiceNet = e.regNet
		}
	}
	proxy := e.currentProxy()
	if spec.Network == "registry" && proxy != nil {
		tok := token()
		pol := egress.Policy{Allow: e.cfg.Runner.Registry, Paid: e.cfg.AI.PaidHosts}
		if e.cfg.JobNetwork(j) == "open" {
			// Paid hosts are still refused, and so is this machine itself unless it is listed.
			pol.Allow = append(slices.Clone(pol.Allow), "*")
		}
		if e.ai != nil {
			port := e.ai.Port()
			pol.Local = map[string]string{net.JoinHostPort(e.hostAddr, port): net.JoinHostPort("127.0.0.1", port)}
		}
		proxy.Register(tok, pol)
		spec.Proxy = e.proxyFor(tok, proxy.Addr())
		e.tagJob(tok, j.Name)
	}
	if e.needsRelay(j) {
		spec.Replay = net.JoinHostPort("127.0.0.1", e.ai.Port())
	}
	code, err := ex.Exec(jctx, spec)
	_ = flush()
	f.Close()
	logBytes := readTail(logPath, maxLog)
	logText := report.StripANSI(string(logBytes))
	if n > 1 {
		if i := strings.LastIndex(logText, "----- probaci: retry"); i >= 0 {
			logText = logText[i:]
		}
	}
	twice, keepErr := before.keep(work, out, j)
	if keepErr != nil {
		return code, report.Parsed{}, report.StatusError, "keep the first attempt's reports: " + keepErr.Error()
	}
	in := report.ParseInput{Job: j.Name, Kind: j.Kind, Dir: j.Dir, Roots: jobRoots(work, vmCfg), Log: logText}
	missing := ""
	var maskErr error
	if in.JUnit, maskErr = e.maskReports(report.ExpandReports(filepath.Join(work, j.Dir), []string{inOut(j.JUnit, out)}), work, out); maskErr == nil {
		in.SARIF, maskErr = e.maskReports(report.ExpandReports(filepath.Join(work, j.Dir), []string{inOut(j.SARIF, out)}), work, out)
	}
	if maskErr == nil && work != e.work {
		maskErr = e.keepResults(work, out)
	}
	if maskErr == nil {
		maskErr = e.maskOutputs(out)
	}
	switch {
	case j.JUnit != "" && len(in.JUnit) == 0:
		missing = j.JUnit
	case j.SARIF != "" && len(in.SARIF) == 0:
		missing = j.SARIF
	}
	if maskErr != nil {
		// Unmasked files must not stay in the run directory.
		_ = os.RemoveAll(out)
		return code, report.Parsed{}, report.StatusError, "mask the job's output: " + e.masker.String(maskErr.Error())
	}
	switch {
	case errors.Is(jctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		p := report.Parse(j.Parser, in, true)
		late := timedOut(j, e.cfg.JobTimeout(j), systemLoad(), runtime.NumCPU())
		if len(p.Failures) == 1 && (p.Failures[0].Message == report.NothingRead || p.Failures[0].Message == report.NothingPrinted) {
			late.Log, p.Failures = p.Failures[0].Log, nil // it did not exit by itself
		}
		p.Failures = append([]report.Failure{late}, p.Failures...)
		return -1, p, report.StatusTimeout, "timed out"
	case ctx.Err() != nil:
		return -1, report.Parsed{}, report.StatusCancelled, "run cancelled or tier budget exhausted"
	case err != nil:
		return code, report.Parsed{Failures: []report.Failure{{Job: j.Name, Check: j.Kind, Message: e.masker.String(err.Error()), Next: "probaci doctor"}}}, report.StatusError, e.masker.String(err.Error())
	case code == 127:
		return code, report.Parsed{Failures: []report.Failure{{Job: j.Name, Check: j.Kind, Message: "command or tool not found: " + lastLine(logText), Next: "probaci doctor; install the tool in the image, or set image:"}}}, report.StatusError, "tool not found"
	}
	failed := code != 0
	p := report.Parse(j.Parser, in, failed)
	p.Tests = without(p.Tests, twice)
	for i := range p.Failures {
		p.Failures[i].Message = e.masker.String(p.Failures[i].Message)
		for k := range p.Failures[i].Log {
			p.Failures[i].Log[k] = e.masker.String(p.Failures[i].Log[k])
		}
	}
	if failed && e.needsRoute(j) && networkFailure(logText) {
		// The job could not reach the network it was allowed; fixing code will not help.
		return code, report.Parsed{Failures: []report.Failure{{Job: j.Name, Check: j.Kind, Message: "network unreachable: " + networkLine(logText), Next: "probaci doctor; check the proxy, DNS and certificates"}}}, report.StatusError, "network unreachable"
	}
	if failed {
		return code, p, report.StatusFail, fmt.Sprintf("exit %d", code)
	}
	// A test job whose JUnit report shows failures fails even if the command
	// exited 0 (some runners swallow failures).
	for _, t := range p.Tests {
		if t.Status == "fail" {
			return code, p, report.StatusFail, "report lists failed tests"
		}
	}
	// The job promised a report. Without one, a pass says nothing about its results.
	if missing == "" && len(p.Unread) > 0 {
		missing = p.Unread[0]
	}
	if missing != "" {
		msg := "the report " + missing + " was not written by this job or cannot be read; fix the command or the path in " + config.FileName
		return code, report.Parsed{Tests: p.Tests, Failures: []report.Failure{{Job: j.Name, Check: j.Kind, Message: msg}}}, report.StatusFail, "no readable report"
	}
	p.Failures = nil
	return code, p, report.StatusPass, ""
}

// jobRoots lists where the project may be in the paths a job prints: its folder here,
// also as a tool sees it that follows links, and the one in a VM.
func jobRoots(work string, v *config.VM) []string {
	roots := []string{work}
	if v != nil {
		roots = append(roots, guestDir(*v))
	}
	if real, err := filepath.EvalSymlinks(work); err == nil && real != work {
		roots = append(roots, real)
	}
	return roots
}

func (e *engine) tagJob(tok, job string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tokens == nil {
		e.tokens = map[string]string{}
	}
	e.tokens[tok] = job
}

func (e *engine) tokenJob(tok string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return firstNonEmpty(e.tokens[tok], "unknown")
}

// maxLog bounds how much of a job's log is read back; the file keeps it all.
const maxLog = 64 << 20

// readTail returns the last max bytes of a file, from the start of a line.
func readTail(path string, max int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	cut := fi.Size() > max
	if cut {
		if _, err := f.Seek(-max, io.SeekEnd); err != nil {
			return nil
		}
	}
	b, _ := io.ReadAll(io.LimitReader(f, max))
	if i := bytes.IndexByte(b, '\n'); cut && i >= 0 {
		b = b[i+1:]
	}
	return b
}

func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		return addr[i+1:]
	}
	return addr
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func (e *engine) networkFor(j config.Job) string {
	if len(j.Services) > 0 && e.network != "" && !e.needsRoute(j) {
		return "internal:" + e.network
	}
	switch e.cfg.JobNetwork(j) {
	case "registry", "open":
		// Without a proxy (a host that forbids listening) a host-runner job uses
		// the host's own route; containers never get here without one.
		return "registry"
	}
	return "none"
}

// needsRoute reports whether j may reach beyond its own network.
func (e *engine) needsRoute(j config.Job) bool {
	n := e.cfg.JobNetwork(j)
	return n == "registry" || n == "open"
}

// needsRelay reports whether j runs in a container that has no route to the AI
// replay server: everything but a job on the registry network.
func (e *engine) needsRelay(j config.Job) bool {
	return e.ai != nil && e.inContainer() && j.VM == "" && e.networkFor(j) != "registry"
}

// jobEnv returns a job's variables, with those that must not be seen on a command
// line apart.
func (e *engine) jobEnv(j config.Job) (env, secretEnv map[string]string, err error) {
	env, secretEnv = map[string]string{}, map[string]string{}
	for k, v := range j.Env {
		env[k] = v
	}
	if e.ai != nil {
		host := e.hostAddr
		if e.needsRelay(j) {
			host = "127.0.0.1"
		}
		for k, v := range e.ai.Env(host) {
			env[k] = v
		}
	}
	if len(j.Services) > 0 {
		secretEnv["PROBACI_SERVICE_PASSWORD"] = e.servicePassword()
		for _, s := range j.Services {
			env[strings.ToUpper(s)+"_HOST"] = s
		}
	}
	if len(j.Secrets) > 0 {
		res := &secrets.Resolver{Root: e.opt.Root, Defs: e.cfg.Secrets}
		vals, err := res.Resolve(j.Secrets)
		if err != nil {
			return nil, nil, err
		}
		if err := res.MaskBeside(e.masker, j.Secrets); err != nil {
			return nil, nil, err
		}
		for k, v := range vals {
			e.masker.Add(v)
			delete(env, k)
			secretEnv[k] = v
		}
	}
	return env, secretEnv, nil
}

func (e *engine) servicePassword() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.svcPass == "" {
		e.svcPass = token() + "Aa1" // SQL Server wants three kinds of characters
		e.masker.Add(e.svcPass)
	}
	return e.svcPass
}

// installAt is an install that the configuration runs in a folder above the job's own.
var installAt = regexp.MustCompile(`^cd (\.\.(?:/\.\.)*) && (.+)$`)

// install runs a package's dependency install once per run, with registry
// network, holding the shared cache lock so concurrent runs do not corrupt it. When
// it did not work, status is what the jobs that need it get.
func (e *engine) install(ctx context.Context, j config.Job) (ok bool, msg, status string) {
	// Members of a workspace that install from its root need that once.
	if m := installAt.FindStringSubmatch(j.Install); m != nil && filepath.IsLocal(filepath.Join(j.Dir, m[1])) {
		j.Dir, j.Install = path.Join(j.Dir, m[1]), m[2]
		if j.Dir == "." {
			j.Dir = ""
		}
	}
	fetch := ""
	if e.inContainer() {
		fetch = fetchNodeTools(e.work, j) + fetchRustTools(j) + fetchPythonTools(j)
	}
	key := j.Dir + "\x00" + fetch + j.Install + "\x00" + e.cfg.Image(j)
	e.instMu.Lock()
	ir := e.installs[key]
	if ir == nil {
		ir = &installResult{}
		e.installs[key] = ir
	}
	e.instMu.Unlock()
	ir.once.Do(func() {
		// broken is an install that could not run; a run that ended meanwhile is no fault.
		broken := func(msg string) {
			ir.msg, ir.status = msg, report.StatusError
			if ctx.Err() != nil {
				ir.status = report.StatusCancelled
			}
		}
		name := "_install:" + firstNonEmpty(j.Dir, "root") + ":" + strings.Fields(j.Install)[0] + "-" + shortHash(key)
		logPath, out, err := e.jobDirs(name)
		if err != nil {
			broken(err.Error())
			return
		}
		cache := e.cacheDir()
		var lock *store.Lock
		if cache != "" {
			lock, err = store.AcquireFile(ctx, filepath.Join(cache, ".lock"), 15*time.Minute)
			if err != nil {
				broken(err.Error())
				return
			}
			defer lock.Release()
		}
		f, err := os.Create(logPath)
		if err != nil {
			broken(err.Error())
			return
		}
		mw, flush := e.output(f, j.Name)
		spec := Spec{RunID: e.rec.ID, Job: name, Image: e.image(j), PIDs: e.cfg.Runner.PIDs, Platform: e.cfg.JobPlatform(j), Work: e.shared(), Subdir: j.Dir, Out: out, Script: j.Install, Network: "registry", CPUs: e.cfg.Runner.CPUs, Memory: e.cfg.Runner.Memory, Stdout: mw}
		e.started(&spec)
		if e.inContainer() {
			spec.Caches = cache
			spec.Script = fetch + j.Install
		}
		proxy, perr := e.installProxy()
		if perr != nil && e.inContainer() {
			f.Close()
			broken("egress proxy: " + perr.Error())
			return
		}
		if proxy != nil {
			tok := token()
			e.tagJob(tok, "install")
			proxy.Register(tok, egress.Policy{Allow: e.cfg.Runner.Registry, Paid: e.cfg.AI.PaidHosts})
			spec.Proxy = e.proxyFor(tok, proxy.Addr())
		}
		e.workMu.Lock() // first, so waiting for a copy does not use up the install's time
		ictx, cancel := context.WithTimeout(ctx, e.cfg.JobTimeout(j))
		defer cancel()
		code, err := e.exec.Exec(ictx, spec)
		e.workMu.Unlock()
		_ = flush()
		f.Close()
		text := report.StripANSI(string(readTail(logPath, maxLog)))
		switch {
		case ctx.Err() != nil:
			ir.msg, ir.status = fmt.Sprintf("`%s` was cut off (log: %s)", j.Install, logPath), report.StatusCancelled
		case ictx.Err() != nil:
			ir.msg, ir.status = fmt.Sprintf("`%s` timed out after %s (log: %s)", j.Install, e.cfg.JobTimeout(j), logPath), report.StatusTimeout
		case err != nil:
			broken(e.masker.String(err.Error()))
		case code == 127:
			broken("package manager not found in the image: " + strings.Fields(j.Install)[0])
		case code != 0 && networkFailure(text):
			broken("network unreachable: " + networkLine(text) + " (log: " + logPath + ")")
		case code != 0:
			ir.msg, ir.status = fmt.Sprintf("`%s` exited %d: %s (log: %s)", j.Install, code, lastLine(text), logPath), report.StatusFail
		default:
			ir.ok = true
		}
	})
	return ir.ok, ir.msg, ir.status
}

// started fills in how a job's container is started.
func (e *engine) started(s *Spec) {
	r := e.cfg.Runner
	s.Pull, s.OCIRuntime, s.AppArmor, s.TmpNoExec = r.Pull, r.OCIRuntime, r.AppArmor, r.TmpNoExec
	if c, ok := e.exec.(Container); ok && c.Bin == "docker" && s.AppArmor == "" && r.Profile == "hardened" {
		s.AppArmor = "docker-default" // docker passes over it where the machine has no AppArmor
	}
}

// currentProxy returns the proxy if one is running, without starting one.
func (e *engine) currentProxy() *egress.Proxy {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.proxy
}

// installProxy returns the registry proxy installs share, starting it on first
// use. Parallel installs call it at once, so the pointer is read and set only
// under e.mu.
func (e *engine) installProxy() (*egress.Proxy, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.proxy == nil {
		p, err := egress.Start(map[bool]string{true: "0.0.0.0:0", false: "127.0.0.1:0"}[e.inContainer()])
		if err != nil {
			e.unseen = err.Error()
			return nil, err
		}
		e.proxy = p
	}
	return e.proxy, nil
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// ---------- services ----------

func (e *engine) startServices(ctx context.Context, jobs []config.Job) {
	c, ok := e.exec.(Container)
	if !ok {
		return
	}
	need := map[string]bool{}
	routed := map[string]bool{} // needed by a job that also reaches the proxy
	for _, j := range jobs {
		if j.VM != "" {
			continue
		}
		for _, s := range j.Services {
			need[s] = true
			if e.needsRoute(j) {
				routed[s] = true
			}
		}
	}
	if len(need) == 0 {
		return
	}
	e.svcErr = map[string]string{}
	pass := e.servicePassword()
	run := c.cli(map[string]string{serviceLoginVar: pass})
	// tryWith runs one CLI command and says what went wrong, in the runtime's own words.
	// vars are in the CLI's environment, where a command line would show them to anyone.
	tryWith := func(vars map[string]string, args ...string) string {
		var out bytes.Buffer
		code, err := c.cli(vars)(ctx, &out, c.Bin, args...)
		if err == nil && code == 0 {
			return ""
		}
		why := lastLine(e.masker.String(out.String()))
		if why == "" {
			why = fmt.Sprintf("exit %d", code)
		}
		return c.Bin + " " + args[0] + ": " + why
	}
	try := func(args ...string) string { return tryWith(nil, args...) }
	net := "probaci-" + strings.ToLower(e.rec.ID)
	if why := try(append(append([]string{"network", "create"}, Labels(e.rec.ID)...), "--internal", net)...); why != "" {
		for s := range need {
			e.svcErr[s] = why
		}
		return
	}
	e.network = net
	if len(routed) > 0 {
		if why := try(append(append([]string{"network", "create"}, Labels(e.rec.ID)...), net+"-reg")...); why != "" {
			for s := range routed {
				e.svcErr[s] = why
			}
		} else {
			e.regNet = net + "-reg"
		}
	}
	for s := range need {
		svc := e.cfg.Service(s)
		if yes, asks := svc.Env["ACCEPT_EULA"]; asks && yes == "" {
			// The server itself starts with an empty answer, so this is where it is asked.
			e.svcErr[s] = "its maker's licence is not accepted: read it, and if you agree set ACCEPT_EULA: 'Y' under services, " + s + ", env (docs/configuration.md#services)"
			continue
		}
		image := e.cfg.Mirrored(svc.Image)
		if why := e.unsigned(ctx, svc.Image); why != "" && e.cfg.Runner.Signer.Advice {
			fmt.Fprintln(os.Stderr, "probaci: "+why)
		} else if why != "" {
			e.svcErr[s] = why
			continue
		}
		// Without --rm, so that one that stops can still say why. stopServices removes it.
		args := append([]string{"run", "-d", "--name", net + "-svc-" + s}, Labels(e.rec.ID)...)
		args = append(args, "--network", net, "--network-alias", s)
		if svc.Platform != "" {
			args = append(args, "--platform", svc.Platform)
		}
		if svc.Tmpfs != "" {
			args = append(args, "--tmpfs", svc.Tmpfs)
		}
		vars := map[string]string{}
		for _, kv := range sortedEnv(svc.Env) {
			if k, v, _ := strings.Cut(kv, "="); strings.Contains(v, "$"+serviceLoginVar) {
				vars[k] = strings.ReplaceAll(v, "$"+serviceLoginVar, pass)
				kv = k
			}
			args = append(args, "-e", kv)
		}
		args = append(append(args, image), svc.Command...)
		if why := tryWith(vars, args...); why != "" {
			e.svcErr[s] = why
			continue
		}
		if routed[s] && e.regNet != "" {
			if why := try("network", "connect", "--alias", s, e.regNet, net+"-svc-"+s); why != "" {
				e.svcErr[s] = why
			}
		}
	}
	for s := range need {
		probe := e.cfg.Service(s).Ready
		if len(probe) == 0 || e.svcErr[s] != "" {
			continue
		}
		e.svcErr[s] = fmt.Sprintf("not ready after %s", serviceReady)
		deadline := time.Now().Add(serviceReady)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			code, _ := run(ctx, io.Discard, c.Bin, append([]string{"exec", net + "-svc-" + s}, probe...)...)
			if code == 0 {
				delete(e.svcErr, s)
				break
			}
			var state bytes.Buffer
			if code, err := run(ctx, &state, c.Bin, "inspect", "--format", "{{.State.Running}}", net+"-svc-"+s); err == nil && code == 0 && strings.TrimSpace(state.String()) == "false" {
				var out bytes.Buffer
				_, _ = run(ctx, &out, c.Bin, "logs", "--tail", "5", net+"-svc-"+s)
				e.svcErr[s] = "it stopped: " + report.Plain(e.masker.String(lastLine(out.String())))
				break
			}
			time.Sleep(time.Second)
		}
	}
}

// serviceLoginVar is replaced in a service's env and set in the job's.
const serviceLoginVar = "PROBACI_SERVICE_PASSWORD"

// serviceReady bounds how long a service may take to answer its probe.
const serviceReady = 2 * time.Minute

// serviceProblem says why a service this job needs is not there, or "".
func (e *engine) serviceProblem(j config.Job) string {
	for _, s := range j.Services {
		if why := e.svcErr[s]; why != "" {
			return "service " + s + " did not start: " + why
		}
	}
	return ""
}

func (e *engine) stopServices() {
	c, ok := e.exec.(Container)
	if !ok || e.network == "" {
		return
	}
	run := c.cli(nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var out strings.Builder
	_, _ = run(ctx, &out, c.Bin, "ps", "-aq", "--filter", "label=probaci.run="+e.rec.ID)
	for _, id := range strings.Fields(out.String()) {
		_, _ = run(ctx, io.Discard, c.Bin, "rm", "-f", "-v", id)
	}
	for _, n := range []string{e.network, e.regNet} {
		if n != "" {
			_, _ = run(ctx, io.Discard, c.Bin, "network", "rm", n)
		}
	}
}

// ---------- verdict and output ----------

func (e *engine) exitCode(rctx, parent context.Context) exitcode.Code {
	var codes []exitcode.Code
	for _, v := range e.rec.Guardrails {
		if !v.Approved {
			codes = append(codes, exitcode.Guardrail)
		}
	}
	for _, j := range e.rec.Jobs {
		switch j.Status {
		case report.StatusFail:
			codes = append(codes, exitcode.CheckFailed)
		case report.StatusError:
			codes = append(codes, exitcode.Environment)
		case report.StatusTimeout:
			codes = append(codes, exitcode.Timeout)
		case report.StatusGuardrail:
			codes = append(codes, exitcode.Guardrail)
		case report.StatusCancelled:
			if errors.Is(rctx.Err(), context.DeadlineExceeded) && parent.Err() == nil {
				codes = append(codes, exitcode.Timeout)
			} else {
				codes = append(codes, exitcode.Cancelled)
			}
		}
	}
	if parent.Err() != nil {
		codes = append(codes, exitcode.Cancelled)
	}
	return exitcode.Worst(codes...)
}

func (e *engine) write(agent report.AgentReport) error {
	if err := store.WriteJSON(filepath.Join(e.runDir, "record.json"), e.rec); err != nil {
		return err
	}
	if err := store.WriteJSON(filepath.Join(e.runDir, "report.json"), agent); err != nil {
		return err
	}
	if err := report.JUnit(filepath.Join(e.runDir, "junit.xml"), e.rec); err != nil {
		return err
	}
	if err := report.SARIF(filepath.Join(e.runDir, "results.sarif"), e.rec, version.Version); err != nil {
		return err
	}
	var sb strings.Builder
	report.Human(&sb, e.rec, func(_, s string) string { return s })
	if err := os.WriteFile(filepath.Join(e.runDir, "summary.txt"), []byte(sb.String()), 0o600); err != nil {
		return err
	}
	if err := e.st.SetLast(e.rec.ID); err != nil {
		return err
	}
	if e.rec.ExitCode == 0 && !e.rec.Selection.Partial && e.rec.Branch != "" {
		return e.st.SetLastPassing(e.rec.Tier, e.rec.Branch, e.rec.ID)
	}
	return nil
}

// LookPath is a seam for builtins that shell out to optional scanners.
var LookPath = exec.LookPath

func insideContainer() bool {
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// networkErrors are transport failures, not check results. Matched only on jobs
// that were granted network access, and only against the last lines of the log.
var networkErrors = []string{"x509: ", "no such host", "connection refused", "network is unreachable", "i/o timeout", "TLS handshake timeout", "Could not resolve host", "ENOTFOUND", "EAI_AGAIN", "ECONNREFUSED", "Temporary failure in name resolution", "probaci egress blocked"}

func networkFailure(log string) bool { return networkLine(log) != "" }

func networkLine(log string) string {
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	for _, l := range lines {
		for _, m := range networkErrors {
			if strings.Contains(l, m) {
				if len(l) > 200 {
					l = l[:200]
				}
				return strings.TrimSpace(l)
			}
		}
	}
	return ""
}
