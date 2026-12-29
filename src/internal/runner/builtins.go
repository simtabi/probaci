package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/aiproxy"
	"github.com/simtabi/probaci/src/internal/commitlint"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/personal"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/vcs"
)

// builtin runs an in-process check. Builtins run on the host against the run
// snapshot (or, for guardrails, the git history), never inside a job container,
// so a job cannot tamper with them.
func (e *engine) builtin(ctx context.Context, j config.Job) *report.JobResult {
	start := time.Now()
	r := &report.JobResult{Name: j.Name, Kind: j.Kind, Runner: "builtin", Attempts: 1, Status: report.StatusPass}
	logPath, out, err := e.jobDirs(j.Name)
	if err == nil {
		r.LogPath, r.OutDir = logPath, out
	}
	var log bytes.Buffer
	switch j.Builtin {
	case "guardrails":
		e.guardrails(r, &log)
	case "secret-scan":
		e.secretScan(ctx, r, &log)
	case "personal-data":
		e.personalData(r, &log)
	case "coverage":
		e.coverage(r, &log)
	case "sbom":
		e.sbom(ctx, r, out, &log)
	case "license":
		e.license(r, &log)
	case "egress":
		e.egressCheck(r, &log)
	case "golden":
		e.golden(r, &log)
	case "eval":
		e.eval(ctx, j, r, out, &log)
	case "versions":
		e.versions(r, &log)
	case "commitlint":
		e.commitlint(r, &log)
	default:
		r.Status, r.Reason = report.StatusError, "unknown builtin "+j.Builtin
	}
	if ctx.Err() != nil && r.Status == report.StatusError {
		r.Status, r.Reason, r.Failures = report.StatusCancelled, "run cancelled or tier budget exhausted", nil
	}
	// What a check quotes comes from the repository or its history.
	clean := func(s string) string { return e.masker.String(report.Plain(s)) }
	r.Reason = clean(r.Reason)
	for i := range r.Warnings {
		r.Warnings[i] = clean(r.Warnings[i])
	}
	for i := range r.Failures {
		f := &r.Failures[i]
		f.Message = clean(f.Message)
		for k := range f.Log {
			f.Log[k] = clean(f.Log[k])
		}
	}
	var masked bytes.Buffer
	mw, flush := e.output(&masked, j.Name)
	_, _ = mw.Write(log.Bytes())
	_ = flush()
	if logPath != "" {
		if err := os.WriteFile(logPath, masked.Bytes(), 0o600); err != nil && r.Status == report.StatusPass && len(r.Failures) == 0 {
			// A real failure keeps its own status; only a pass that left no log becomes an error.
			r.Status, r.Reason = report.StatusError, "could not write the job log: "+err.Error()
		}
	}
	if len(r.Failures) > 0 && r.Status == report.StatusPass {
		r.Status = report.StatusFail
	}
	r.DurationMS = time.Since(start).Milliseconds()
	return r
}

func (e *engine) guardrails(r *report.JobResult, log *bytes.Buffer) {
	base := e.rec.BaseCommit
	res, err := guard.Check(guard.Input{Root: e.opt.Root, Config: e.cfg, Base: base, Staged: e.opt.Staged, Committed: e.opt.Committed})
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return
	}
	if co := vcs.Detect(e.opt.Root); res.NotChecked != "" && co != nil && co.System != "git" {
		// There is no git history to compare, and without a git commit this run can
		// never be posted as proof. Say so on every run rather than block it.
		r.Status, r.Reason = report.StatusSkipped, "not checked: guardrails read git history and this is a "+co.System+" checkout"
		r.Warnings = append(r.Warnings, "nothing checked whether tests or checks were weakened: guardrails read git history and this is a "+co.System+" checkout")
		fmt.Fprintln(log, r.Reason)
		return
	}
	if res.NotChecked != "" {
		r.Status, r.Reason = report.StatusSkipped, "not checked: "+res.NotChecked
		if status.Postable(e.rec.Tier) {
			// A pass here could be posted as proof that the rules held.
			r.Status = report.StatusError
		}
		fmt.Fprintln(log, r.Reason)
		return
	}
	fmt.Fprintf(log, "compared %d changed files against %s; %d approvals applied\n", res.Files, res.Base, res.Approvals)
	e.mu.Lock()
	for _, v := range res.Violations {
		v.Message = e.masker.String(report.Plain(v.Message))
		e.rec.Guardrails = append(e.rec.Guardrails, v)
	}
	e.mu.Unlock()
	for _, v := range res.Violations {
		fmt.Fprintf(log, "%s %s:%d %s approved=%v\n", v.Rule, v.File, v.Line, v.Message, v.Approved)
		if v.Approved {
			continue
		}
		r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "guardrail", File: v.File, Line: v.Line, Rule: v.Rule, Message: v.Message, Next: "probaci explain " + v.Rule})
	}
	if len(r.Failures) > 0 {
		r.Status, r.Reason = report.StatusGuardrail, fmt.Sprintf("%d unapproved weakening(s)", len(r.Failures))
	}
}

// versions warns when a workflow sets up another language version than the
// project's own files name. It never fails: a workflow may test other versions on purpose.
func (e *engine) versions(r *report.JobResult, log *bytes.Buffer) {
	res, err := detect.Run(e.work, detect.Options{})
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return
	}
	for _, w := range detect.VersionMismatches(res) {
		r.Warnings = append(r.Warnings, report.Plain(w))
	}
	fmt.Fprintf(log, "%d CI platform(s), %d mismatch(es)\n%s\n", len(res.CIPlatforms), len(r.Warnings), strings.Join(r.Warnings, "\n"))
}

// commitlint reads the messages of every commit since the base branch from the
// project's history; the snapshot has none.
func (e *engine) commitlint(r *report.JobResult, log *bytes.Buffer) {
	name := commitlint.Find(e.work)
	if name == "" {
		r.Status, r.Reason = report.StatusSkipped, "no commitlint configuration"
		return
	}
	cfg, err := commitlint.Load(e.work, name)
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return
	}
	r.Warnings = cfg.Notes
	if cfg.Rules() == 0 {
		r.Status, r.Reason = report.StatusSkipped, "not checked: "+name+" turns on no rule that probaci reads"
		r.Warnings = append(r.Warnings, r.Reason)
		return
	}
	if e.rec.BaseCommit == "" {
		r.Status, r.Reason = report.StatusSkipped, "not checked: no base commit to compare with"
		return
	}
	commits, err := gitx.Messages(e.opt.Root, e.rec.BaseCommit)
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return
	}
	fmt.Fprintf(log, "%s: %d commit(s) since %s\n", name, len(commits), e.rec.BaseCommit)
	for _, c := range commits {
		subject, _, _ := strings.Cut(c.Message, "\n")
		for _, p := range cfg.Check(c.Message) {
			msg := report.Plain(fmt.Sprintf("%.8s %q: %s", c.SHA, subject, p.Message))
			fmt.Fprintf(log, "%s %s\n", p.Rule, msg)
			if p.Warning {
				r.Warnings = append(r.Warnings, msg)
				continue
			}
			r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: r.Kind, Rule: p.Rule, Message: msg, Next: "probaci explain commitlint"})
		}
	}
}

// filesToScan lists the files of a run that a scan reads: all of the snapshot, or those that
// changed. It also returns what tells the files of submodules apart.
func (e *engine) filesToScan(r *report.JobResult, log *bytes.Buffer) (files []string, elsewhere func(string) bool, ok bool) {
	// No commit of this repository can hold a file below a submodule, only its commit id.
	// The run has the submodules of the commit it is of, whatever the index says.
	subs, _ := gitx.Submodules(e.opt.Root, e.rec.Selection.Committed)
	elsewhere = func(f string) bool {
		return slices.ContainsFunc(subs, func(s gitx.Submodule) bool { return strings.HasPrefix(f, s.Path+"/") })
	}
	for _, s := range subs {
		fmt.Fprintf(log, "not scanned: the submodule %s, which is a repository of its own\n", s.Path)
	}
	if e.opt.Request.ChangedOnly {
		files = slices.Clone(e.opt.Request.Changed) // the caller may drop some
	} else {
		// The snapshot is the file set. Asking git for it would answer for the
		// project's repository, which ignores the run directory it sits in.
		err := filepath.WalkDir(e.work, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if rel, _ := filepath.Rel(e.work, p); !elsewhere(filepath.ToSlash(rel)) {
					files = append(files, filepath.ToSlash(rel))
				}
			}
			return err
		})
		if err != nil || len(files) == 0 {
			r.Status, r.Reason = report.StatusError, fmt.Sprintf("the scan read no snapshot (%d files listed, error: %v)", len(files), err)
			return nil, nil, false
		}
	}
	return files, elsewhere, true
}

// personalData looks for people's data in the files of the project.
func (e *engine) personalData(r *report.JobResult, log *bytes.Buffer) {
	files, _, ok := e.filesToScan(r, log)
	if !ok {
		return
	}
	var set config.PersonalData
	if p := e.cfg.Personal; p != nil {
		set = *p
	}
	all := len(files)
	files = slices.DeleteFunc(files, func(f string) bool {
		return slices.ContainsFunc(set.Exclude, func(g string) bool { return guard.GlobMatch(g, f) })
	})
	found, read, unread := personal.Scan(e.work, files, set.Regions)
	fmt.Fprintf(log, "%d files read, %d findings, %d left out by personal_data.exclude, %d not read (binary, too large or unreadable)\n", read, len(found), all-len(files), len(unread))
	for _, u := range unread {
		fmt.Fprintln(log, "not read: "+u)
	}
	for _, f := range found {
		r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "personal-data", File: f.File, Line: f.Line, Rule: f.Kind, Message: f.Message(), Next: "probaci explain personal-data"})
	}
}

func (e *engine) secretScan(ctx context.Context, r *report.JobResult, log *bytes.Buffer) {
	files, elsewhere, ok := e.filesToScan(r, log)
	if !ok {
		return
	}
	found, scanned, unread := secrets.Scan(e.work, files)
	fmt.Fprintf(log, "builtin scanner: %d files scanned, %d findings, %d not read (binary, too large or unreadable)\n", scanned, len(found), len(unread))
	for _, u := range unread {
		fmt.Fprintln(log, "not read: "+u)
	}
	for _, f := range found {
		r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "secrets", File: f.File, Line: f.Line, Rule: f.Rule, Message: "possible committed secret (" + f.Rule + "); remove it and rotate the credential", Next: "probaci explain secret-scan"})
	}
	// gitleaks, when present, runs too; both must pass.
	if p, err := LookPath("gitleaks"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		rep := filepath.Join(r.OutDir, "gitleaks.sarif")
		cmd := exec.CommandContext(cctx, p, "dir", "--no-banner", "--redact", "--report-format", "sarif", "--report-path", rep, e.work)
		var outb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &outb, &outb
		err := cmd.Run()
		log.WriteString(e.masker.String(outb.String()))
		if err != nil {
			fs := report.Parse("sarif", report.ParseInput{Job: r.Name, Kind: "secrets", SARIF: []string{rep}}, true).Failures
			for i := range fs {
				fs[i].File = strings.TrimPrefix(strings.TrimPrefix(fs[i].File, e.work), "/")
				fs[i].Next = "probaci explain secret-scan"
			}
			fs = slices.DeleteFunc(fs, func(f report.Failure) bool { return elsewhere(filepath.ToSlash(f.File)) })
			r.Failures = append(r.Failures, fs...)
		}
	}
}

// findOut lists the files of this name that jobs wrote, leaving out links and pipes.
func (e *engine) findOut(name string) []string {
	var hits []string
	jobs := filepath.Join(e.runDir, "jobs")
	_ = filepath.WalkDir(jobs, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == name && inside(p, jobs) {
			hits = append(hits, p)
		}
		return nil
	})
	return hits
}

// maxOutput bounds a file a job wrote that the host reads whole.
const maxOutput = 64 << 20

// readOutput reads a file from a job, but only a regular one inside the run: a link
// could name any file on this machine, and a pipe would never end.
func (e *engine) readOutput(p string) ([]byte, error) {
	if !inside(p, e.work, filepath.Join(e.runDir, "jobs")) {
		return nil, os.ErrNotExist
	}
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxOutput {
		return nil, fmt.Errorf("%s is larger than %d MiB", filepath.Base(p), maxOutput>>20)
	}
	return os.ReadFile(p)
}

func (e *engine) coverage(r *report.JobResult, log *bytes.Buffer) {
	c := e.cfg.Coverage
	if c == nil {
		r.Reason = "no coverage threshold configured"
		return
	}
	paths := e.findOut(filepath.Base(c.Report))
	if len(paths) == 0 {
		r.Status, r.Reason = report.StatusFail, "no coverage report found"
		r.Failures = []report.Failure{{Job: r.Name, Check: "coverage", Message: "coverage report " + c.Report + " was not produced by a job of this run; the test job must run and write it", Next: "probaci explain coverage"}}
		return
	}
	// Several packages can each write one. The threshold holds for all, so the
	// lowest is the answer.
	pct, path := 0.0, ""
	for _, p := range paths {
		got, err := report.Coverage(p, c.Format)
		if err != nil {
			r.Status, r.Reason = report.StatusFail, err.Error()
			r.Failures = []report.Failure{{Job: r.Name, Check: "coverage", Message: err.Error()}}
			return
		}
		fmt.Fprintf(log, "%.2f%% in %s\n", got, p)
		if path == "" || got < pct {
			pct, path = got, p
		}
	}
	r.Coverage = &pct
	fmt.Fprintf(log, "coverage %.2f%% (min %.2f%%) from %s\n", pct, c.Min, path)
	if pct+1e-9 < c.Min {
		r.Failures = []report.Failure{{Job: r.Name, Check: "coverage", Message: fmt.Sprintf("coverage %.1f%% is below the %.1f%% threshold; add tests (the threshold is protected)", pct, c.Min), Next: "probaci explain coverage"}}
	}
}

func (e *engine) sbom(ctx context.Context, r *report.JobResult, out string, log *bytes.Buffer) {
	dest := filepath.Join(out, "sbom.cdx.json")
	if p, err := LookPath("syft"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(cctx, p, "scan", "dir:"+e.work, "-o", "cyclonedx-json="+dest, "-q")
		// Builtins run offline too: no update check, so the SBOM never waits on the network.
		cmd.Env = append(os.Environ(), "SYFT_CHECK_FOR_APP_UPDATE=false")
		var b bytes.Buffer
		cmd.Stdout, cmd.Stderr = &b, &b
		if err := cmd.Run(); err != nil {
			r.Status, r.Reason = report.StatusError, "syft failed"
			r.Failures = []report.Failure{{Job: r.Name, Check: "sbom", Message: "syft: " + strings.TrimSpace(b.String())}}
			return
		}
		fmt.Fprintf(log, "SBOM written by syft to %s\n", dest)
		return
	}
	comps := builtinComponents(e.work)
	doc := map[string]any{"bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1, "metadata": map[string]any{"tools": []any{map[string]any{"name": "probaci"}}}, "components": comps}
	b, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(dest, b, 0o644); err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return
	}
	fmt.Fprintf(log, "syft not installed; wrote a lockfile-derived SBOM with %d components (no licence data) to %s\n", len(comps), dest)
}

// builtinComponents reads go.sum, package-lock.json and composer.lock. It is a
// fallback; syft (in the probaci image) covers every ecosystem and licences.
func builtinComponents(root string) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	add := func(purl, name, ver, lic string) {
		if seen[purl] {
			return
		}
		seen[purl] = true
		c := map[string]any{"type": "library", "name": name, "version": ver, "purl": purl}
		if lic != "" {
			c["licenses"] = []any{map[string]any{"license": map[string]any{"id": lic}}}
		}
		out = append(out, c)
	}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "vendor" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		switch d.Name() {
		case "go.sum":
			b, _ := os.ReadFile(p)
			for _, l := range strings.Split(string(b), "\n") {
				f := strings.Fields(l)
				if len(f) == 3 && !strings.HasSuffix(f[1], "/go.mod") {
					add("pkg:golang/"+f[0]+"@"+f[1], f[0], f[1], "")
				}
			}
		case "package-lock.json":
			var lock struct {
				Packages map[string]struct {
					Version string `json:"version"`
					License string `json:"license"`
				} `json:"packages"`
			}
			b, _ := os.ReadFile(p)
			if json.Unmarshal(b, &lock) == nil {
				for k, v := range lock.Packages {
					if name := npmName(k); k != "" && v.Version != "" {
						add("pkg:npm/"+name+"@"+v.Version, name, v.Version, v.License)
					}
				}
			}
		case "composer.lock":
			var lock struct {
				Packages []struct {
					Name    string   `json:"name"`
					Version string   `json:"version"`
					License []string `json:"license"`
				} `json:"packages"`
			}
			b, _ := os.ReadFile(p)
			if json.Unmarshal(b, &lock) == nil {
				for _, pk := range lock.Packages {
					lic := ""
					if len(pk.License) > 0 {
						lic = pk.License[0]
					}
					add("pkg:composer/"+pk.Name+"@"+pk.Version, pk.Name, pk.Version, lic)
				}
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i]["purl"].(string) < out[j]["purl"].(string) })
	if out == nil {
		out = []map[string]any{}
	}
	return out
}

// npmName is the package installed at a path in package-lock.json.
func npmName(path string) string {
	const dir = "node_modules/"
	if i := strings.LastIndex(path, dir); i >= 0 {
		return path[i+len(dir):]
	}
	return path
}

// deniedLicences are copyleft licences that oblige a network service or product
// to publish source. A project that is itself AGPL can approve them.
var deniedLicences = regexp.MustCompile(`(?i)\b(AGPL|SSPL|BUSL|Commons-Clause)`)

func (e *engine) license(r *report.JobResult, log *bytes.Buffer) {
	found := false
	for _, n := range []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING", "LICENCE"} {
		if fileExists(filepath.Join(e.work, n)) {
			found = true
		}
	}
	if !found {
		r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "license", File: "LICENSE", Message: "the project has no LICENSE file", Next: "probaci explain license"})
	}
	// Only the SBOM job's own file counts; any job can write one of this name.
	sbom := ""
	for _, b := range e.results {
		if b.Runner == "builtin" && b.OutDir != "" {
			if p := filepath.Join(b.OutDir, "sbom.cdx.json"); fileExists(p) {
				sbom = p
			}
		}
	}
	if sbom == "" {
		fmt.Fprintln(log, "no SBOM in this run; dependency licences not checked")
		return
	}
	var doc struct {
		Components []struct {
			Name     string `json:"name"`
			Version  string `json:"version"`
			Licenses []struct {
				License struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"license"`
				Expression string `json:"expression"`
			} `json:"licenses"`
		} `json:"components"`
	}
	b, err := e.readOutput(sbom)
	if err == nil {
		err = json.Unmarshal(b, &doc)
	}
	if err != nil {
		r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "license", Message: "the SBOM cannot be read, so no dependency licence was checked: " + err.Error()})
		return
	}
	checked := 0
	for _, c := range doc.Components {
		for _, l := range c.Licenses {
			checked++
			id := l.License.ID + l.License.Name + l.Expression
			if deniedLicences.MatchString(id) {
				r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "license", Rule: id, Message: fmt.Sprintf("dependency %s@%s is licensed %s", c.Name, c.Version, id), Next: "probaci explain license"})
			}
		}
	}
	fmt.Fprintf(log, "%d components, %d licence entries checked\n", len(doc.Components), checked)
}

func (e *engine) egressCheck(r *report.JobResult, log *bytes.Buffer) {
	if e.ai != nil {
		st := e.ai.Stats()
		fmt.Fprintf(log, "ai proxy: %d replayed, %d recorded, %d missing\n", st.Replayed, st.Recorded, len(st.Missing))
		for _, m := range st.Missing {
			r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "egress", Rule: "missing-recording", Message: "a test called a paid API with no recording: " + m, Next: "probaci explain egress"})
		}
		for _, why := range st.Unsaved {
			r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "egress", Rule: "recording-not-saved", Message: "a paid answer was not recorded, so the next offline run will miss it: " + why, Next: "make the recordings folder writable, then record again"})
		}
		if len(st.Unsaved) > 0 && len(st.Missing) == 0 {
			r.Status = report.StatusError
		}
	}
	if e.proxy == nil {
		if e.unseen != "" {
			r.Warnings = append(r.Warnings, "this check saw nothing: the egress proxy could not start ("+e.unseen+"), so jobs with a network used this machine's own route")
		}
		return
	}
	for _, ev := range e.proxy.Events("") {
		name := e.tokenJob(ev.Job)
		fmt.Fprintf(log, "%s %s allowed=%v paid=%v\n", name, ev.Host, ev.Allowed, ev.Paid)
		if !ev.Paid {
			continue
		}
		msg := fmt.Sprintf("job %s tried to reach paid API host %s", name, ev.Host)
		switch e.cfg.AI.Egress {
		case "fail":
			e.mu.Lock()
			e.rec.Guardrails = append(e.rec.Guardrails, report.Violation{Rule: guard.RulePaidEgress, Message: msg})
			e.mu.Unlock()
			r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "egress", Rule: guard.RulePaidEgress, Message: msg, Next: "probaci explain egress"})
		case "warn":
			r.Warnings = append(r.Warnings, msg+"; the call was refused")
		}
	}
	if len(r.Failures) > 0 && r.Status != report.StatusError || slices.ContainsFunc(r.Failures, func(f report.Failure) bool { return f.Rule == guard.RulePaidEgress }) {
		r.Status = report.StatusGuardrail
	}
}

// goldens are the expectations, read before any job can rewrite them.
type goldens struct {
	want    map[string][]byte
	schema  *jsonschema.Schema
	rubric  Rubric
	problem *report.Failure
}

func (e *engine) loadGoldens() *goldens {
	g := e.cfg.AI.Goldens
	gs := &goldens{want: map[string][]byte{}}
	if g == nil {
		return gs
	}
	bad := func(file, format string, a ...any) *goldens {
		gs.problem = &report.Failure{File: file, Message: fmt.Sprintf(format, a...)}
		return gs
	}
	if g.Schema != "" {
		s, err := jsonschema.NewCompiler().Compile(filepath.Join(e.work, g.Schema))
		if err != nil {
			return bad(g.Schema, "schema does not compile: %v", err)
		}
		gs.schema = s
	}
	if g.Rubric != "" {
		b, err := os.ReadFile(filepath.Join(e.work, g.Rubric))
		if err == nil {
			err = yaml.Unmarshal(b, &gs.rubric)
		}
		if err != nil {
			return bad(g.Rubric, "rubric unreadable: %v", err)
		}
	}
	expect := filepath.Join(e.work, g.Expect)
	var files []string
	_ = filepath.WalkDir(expect, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	for _, p := range files {
		rel, _ := filepath.Rel(e.work, p)
		// The rubric and the schema may sit beside the goldens.
		if rel == filepath.Clean(g.Rubric) || rel == filepath.Clean(g.Schema) || !inside(p, e.work) {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return bad(filepath.ToSlash(rel), "golden unreadable: %v", err)
		}
		name, _ := filepath.Rel(expect, p)
		gs.want[filepath.ToSlash(name)] = b
	}
	if len(gs.want) == 0 {
		return bad(g.Expect, "no golden files found; an empty golden set checks nothing")
	}
	return gs
}

// golden compares structured outputs against expected files, validates them
// against a JSON Schema, and scores them with a rubric. A test writes model
// outputs to ai.goldens.outputs; this check judges them without calling a model.
func (e *engine) golden(r *report.JobResult, log *bytes.Buffer) {
	g := e.cfg.AI.Goldens
	if g == nil {
		r.Reason = "no goldens configured"
		return
	}
	if e.golds == nil {
		e.golds = e.loadGoldens()
	}
	if e.golds.problem != nil {
		f := *e.golds.problem
		f.Job, f.Check = r.Name, "golden"
		r.Failures = append(r.Failures, f)
		return
	}
	schema, rubric := e.golds.schema, e.golds.rubric
	// Resolved against the golden names, not by directory name alone: every job
	// is given a jobs/<slug>/out directory whether it writes anything or not, so
	// searching for any directory called "out" matched whichever one sorted
	// first -- usually an empty one belonging to an unrelated job -- and reported
	// every output as "output not produced". Which job won that race depended on
	// scheduling, so the failure came and went.
	wanted := make([]string, 0, len(e.golds.want))
	for name := range e.golds.want {
		wanted = append(wanted, name)
	}
	sort.Strings(wanted)
	for _, name := range wanted {
		of := filepath.Join(e.findOutDir(g.Outputs, []string{name}), name)
		r.Tests = append(r.Tests, report.TestCase{Name: "golden/" + name, Status: "pass"})
		ti := len(r.Tests) - 1
		got, err := e.readOutput(of)
		if err != nil {
			r.Tests[ti].Status = "fail"
			r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "golden", Test: "golden/" + name, File: filepath.Join(g.Outputs, name), Message: "output not produced"})
			continue
		}
		want := e.golds.want[name]
		if schema != nil && strings.HasSuffix(name, ".json") {
			var v any
			if err := json.Unmarshal(got, &v); err != nil {
				r.Tests[ti].Status = "fail"
				r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "golden", Test: "golden/" + name, Message: "output is not valid JSON: " + err.Error()})
				continue
			}
			if err := schema.Validate(v); err != nil {
				r.Tests[ti].Status = "fail"
				r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "golden", Test: "golden/" + name, Message: "output violates schema: " + firstLineOf(err.Error())})
				continue
			}
		}
		if len(rubric.Criteria) > 0 {
			score, missed := rubric.Score(string(got))
			fmt.Fprintf(log, "%s rubric score %.2f (min %.2f)\n", name, score, rubric.Min)
			if score+1e-9 < rubric.Min {
				r.Tests[ti].Status = "fail"
				r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "golden", Test: "golden/" + name, Message: fmt.Sprintf("rubric score %.2f below %.2f; missed: %s", score, rubric.Min, strings.Join(missed, ", "))})
			}
			continue
		}
		if normalize(got) != normalize(want) {
			r.Tests[ti].Status = "fail"
			r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "golden", Test: "golden/" + name, File: filepath.Join(g.Outputs, name), Message: "output differs from golden " + filepath.Join(g.Expect, name)})
		}
	}
}

// findOutDir looks for a job output directory named after rel that actually
// holds at least one of want. A directory of the right name but without any of
// the expected files is not a hit: every job has one, so matching on the name
// alone picks an empty stranger.
func (e *engine) findOutDir(rel string, want []string) string {
	var hit string
	base := filepath.Base(rel)
	_ = filepath.WalkDir(filepath.Join(e.runDir, "jobs"), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == base && hit == "" && dirHasAny(p, want) {
			hit = p
		}
		return nil
	})
	return hit
}

// dirHasAny reports whether dir holds at least one of the named files.
func dirHasAny(dir string, names []string) bool {
	for _, n := range names {
		if fileExists(filepath.Join(dir, n)) {
			return true
		}
	}
	return false
}

func normalize(b []byte) string {
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // a float64 cannot tell large whole numbers apart
	if dec.Decode(&v) == nil && !dec.More() {
		out, _ := json.Marshal(plainNumbers(v))
		return string(out)
	}
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
}

// plainNumbers writes 1, 1.0 and 1e0 the same way, and keeps whole numbers exact.
func plainNumbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k := range x {
			x[k] = plainNumbers(x[k])
		}
	case []any:
		for i := range x {
			x[i] = plainNumbers(x[i])
		}
	case json.Number:
		if f, err := x.Float64(); err == nil && strings.ContainsAny(string(x), ".eE") {
			return json.Number(strconv.FormatFloat(f, 'f', -1, 64))
		}
	}
	return v
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// Rubric scores free-text model output without a model: weighted regular
// expressions that must (or must not) match.
type Rubric struct {
	Min      float64     `yaml:"min"`
	Criteria []Criterion `yaml:"criteria"`
}

// Criterion is one rubric line.
type Criterion struct {
	Name    string  `yaml:"name"`
	Pattern string  `yaml:"pattern"`
	Absent  bool    `yaml:"absent"`
	Weight  float64 `yaml:"weight"`
}

// Score returns the weighted fraction of satisfied criteria (0..1).
func (rb Rubric) Score(text string) (float64, []string) {
	var total, got float64
	var missed []string
	for _, c := range rb.Criteria {
		w := c.Weight
		if w == 0 {
			w = 1
		}
		total += w
		re, err := regexp.Compile(c.Pattern)
		ok := err == nil && re.MatchString(text) != c.Absent
		if ok {
			got += w
		} else {
			missed = append(missed, c.Name)
		}
	}
	if total == 0 {
		return 1, nil
	}
	return got / total, missed
}

// eval runs the opt-in real-API job. It refuses unless ai.eval.enabled is true in
// the protected config, and the AI server enforces the request and dollar caps.
func (e *engine) eval(ctx context.Context, j config.Job, r *report.JobResult, out string, log *bytes.Buffer) {
	ev := e.cfg.AI.Eval
	if ev == nil || !ev.Enabled {
		r.Status, r.Reason = report.StatusSkipped, "ai.eval.enabled is false (a human sets it in .probaci.yml)"
		return
	}
	// The script runs on this machine with live credentials, in a folder that every
	// other job could write to.
	work := filepath.Join(out, "..", "eval-work")
	defer os.RemoveAll(work)
	now, err := copyReviewed(e.work, work, e.evalSums)
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return
	}
	var changed []string
	for p, sum := range e.evalSums {
		if now[p] != sum {
			changed = append(changed, p)
		}
	}
	if len(changed) > 0 {
		sort.Strings(changed)
		r.Status, r.Reason = report.StatusFail, "another job changed the project's files"
		r.Failures = []report.Failure{{Job: r.Name, Check: "eval", File: changed[0], Message: fmt.Sprintf("a job of this run changed %d project file(s), first %s; the eval has live credentials and runs only the files under review", len(changed), changed[0])}}
		return
	}
	s, err := aiproxy.Start("127.0.0.1:0", aiproxy.Options{Mode: "live", Token: token(), Dir: filepath.Join(out, "recordings"), MaxRequests: ev.MaxRequests, MaxUSD: ev.MaxUSD, PriceInPerM: ev.PricePerMTokIn, PriceOutPerM: ev.PricePerMTokOut})
	if err != nil {
		r.Status, r.Reason = report.StatusError, err.Error()
		return
	}
	defer s.Close()
	env := map[string]string{}
	for k, v := range s.Env("127.0.0.1") {
		env[k] = v
	}
	if len(ev.Secrets) > 0 {
		res := &secrets.Resolver{Root: e.opt.Root, Defs: e.cfg.Secrets}
		vals, err := res.Resolve(ev.Secrets)
		if err == nil {
			err = res.MaskBeside(e.masker, ev.Secrets)
		}
		if err != nil {
			r.Status, r.Reason = report.StatusError, err.Error()
			return
		}
		for k, v := range vals {
			e.masker.Add(v)
			env[k] = v
		}
	}
	timeout, err := time.ParseDuration(ev.Timeout)
	if err != nil {
		timeout = 10 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	mw := e.masker.NewWriter(log)
	code, err := Host{}.Exec(cctx, Spec{Job: j.Name, Work: work, Subdir: j.Dir, Out: out, Script: ev.Run, Env: env, Network: "open", Stdout: mw})
	_ = mw.Flush()
	maskErr := e.maskOutputs(out)
	st := s.Stats()
	e.mu.Lock()
	e.rec.AISpendUSD += st.SpendUSD
	e.mu.Unlock()
	fmt.Fprintf(log, "\neval: %d requests, $%.4f estimated spend, cap: %s\n", st.Forwarded, st.SpendUSD, firstNonEmpty(st.CapHit, "not reached"))
	switch {
	case cctx.Err() != nil:
		r.Status, r.Reason = report.StatusTimeout, "eval exceeded "+timeout.String()
	case err != nil:
		r.Status, r.Reason = report.StatusError, err.Error()
	case code != 0:
		r.Status, r.Reason = report.StatusFail, fmt.Sprintf("eval exited %d", code)
		r.Failures = []report.Failure{{Job: r.Name, Check: "eval", Message: "eval script failed; see log", Log: []string{lastLine(log.String())}}}
	}
	if maskErr != nil {
		_ = os.RemoveAll(out) // unmasked files must not stay
		r.Status, r.Reason = report.StatusError, "mask the eval's output: "+maskErr.Error()
	}
	if st.CapHit != "" {
		r.Failures = append(r.Failures, report.Failure{Job: r.Name, Check: "eval", Rule: "spend-cap", Message: "eval stopped: " + st.CapHit})
		r.Status = report.StatusFail
	}
}

// copyReviewed copies the files listed in sums to dest and returns their checksums
// as they are there. Files that jobs added stay behind: a script would import them.
func copyReviewed(from, dest string, sums map[string]string) (map[string]string, error) {
	for rel := range sums {
		src, to := filepath.Join(from, rel), filepath.Join(dest, rel)
		if _, err := os.Lstat(src); os.IsNotExist(err) {
			continue // reported as changed
		}
		if _, err := copyFile(src, to); err != nil {
			return nil, err
		}
	}
	return checksums(dest)
}

// checksums identifies every file under dir by content, and links by their target.
func checksums(dir string) (map[string]string, error) {
	sums := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Type()&os.ModeSymlink != 0 {
			to, err := os.Readlink(p)
			sums[rel] = "link " + to
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		sums[rel] = hex.EncodeToString(h.Sum(nil))
		return nil
	})
	return sums, err
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
