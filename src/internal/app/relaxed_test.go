package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/settings"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/testutil"
	"github.com/simtabi/probaci/src/internal/vcs"
)

const twoJobs = "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: good, kind: custom, tiers: [pre-push], run: 'true'}\n  - {name: bad, kind: custom, tiers: [pre-push], run: 'false'}\n"

// relaxedRun runs in and returns its record, after checking that it cannot be posted.
func relaxedRun(t *testing.T, in RunInput, want exitcode.Code, why string) *report.Record {
	t.Helper()
	_, code, err := Run(t.Context(), in, nil)
	if err != nil || code != want {
		t.Fatalf("exit %d, %v", code, err)
	}
	rec, err := LastRecord(in.Path, "")
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Selection.Partial {
		t.Error("the run counts as a whole one")
	}
	if want == exitcode.Pass {
		if err := status.Eligible(rec, rec.Commit, nil); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("posting it says %v, want a refusal with %q", err, why)
		}
	}
	return rec
}

func TestASkippedJobIsNamedAndTheRunIsPartial(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": twoJobs})
	rec := relaxedRun(t, RunInput{Path: dir, Skip: []string{"b*"}}, exitcode.Pass, "--skip")
	i := slices.IndexFunc(rec.Jobs, func(j report.JobResult) bool { return j.Name == "bad" })
	if i < 0 || rec.Jobs[i].Status != report.StatusSkipped || !strings.Contains(rec.Jobs[i].Reason, "--skip") {
		t.Errorf("jobs %+v", rec.Jobs)
	}
	for _, name := range []string{"guardrails", "bda"} {
		if _, _, err := Run(t.Context(), RunInput{Path: dir, Skip: []string{name}}, nil); exitcode.Of(err) != exitcode.Usage {
			t.Errorf("--skip %s: %v", name, err)
		}
	}
}

func TestAnotherConfigurationIsUsedAndSaid(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": twoJobs})
	other := filepath.Join(t.TempDir(), "other.yml")
	if err := os.WriteFile(other, []byte(strings.ReplaceAll(twoJobs, "'false'", "'true'")), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, in := range []RunInput{{Path: dir, ConfigFile: other}, {Path: dir, ConfigFile: other, Committed: true}} {
		rec := relaxedRun(t, in, exitcode.Pass, "--config "+other)
		if filepath.Base(rec.Root) != filepath.Base(dir) {
			t.Errorf("ran in %s", rec.Root)
		}
	}
	if _, _, err := Run(t.Context(), RunInput{Path: dir, ConfigFile: other + ".missing"}, nil); exitcode.Of(err) != exitcode.ConfigError {
		t.Error(err)
	}
}

func TestDetectRunsAProjectWithoutAConfiguration(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"README.md": "# x\n"})
	if _, err := Plan(RunInput{Path: dir}); exitcode.Of(err) != exitcode.ConfigError {
		t.Fatal(err)
	}
	p, err := Plan(RunInput{Path: dir, Detect: true})
	if err != nil || !slices.ContainsFunc(p.Jobs, func(j PlannedJob) bool { return j.Builtin == "secret-scan" && j.Skip == "" }) {
		t.Fatalf("%+v, %v", p, err)
	}
	if exists(filepath.Join(dir, ".probaci.yml")) {
		t.Error("a file was written")
	}
	testutil.Write(t, dir, map[string]string{".probaci.yml": "version: nine\n"})
	if _, err := Plan(RunInput{Path: dir, Detect: true}); exitcode.Of(err) != exitcode.ConfigError {
		t.Errorf("a broken file was passed over: %v", err)
	}
}

// Guessing a configuration would pass over the checks the project still has under the old name.
func TestDetectDoesNotPassOverTheOldConfiguration(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"README.md": "# x\n", config.OldFileName: "version: 1\njobs: []\n"})
	if _, err := Plan(RunInput{Path: dir, Detect: true}); exitcode.Of(err) != exitcode.ConfigError || !strings.Contains(err.Error(), config.OldFileName) {
		t.Fatal(err)
	}
}

func TestTheSettingsOfARunReachItAndAreSaid(t *testing.T) {
	testutil.Isolate(t)
	good := strings.ReplaceAll(twoJobs, "'false'", "'true'")
	dir := testutil.Repo(t, map[string]string{".probaci.yml": good})
	relaxedRun(t, RunInput{Path: dir, Overrides: settings.Overrides{Network: "none"}}, exitcode.Pass, "network none")
	relaxedRun(t, RunInput{Path: dir, SkipUnavailable: true}, exitcode.Pass, "--skip-unavailable")
	t.Setenv("PROBACI_CPUS", "3")
	if _, code, err := Run(t.Context(), RunInput{Path: dir}, nil); err != nil || code != exitcode.Pass {
		t.Fatal(code, err)
	}
	if rec, _ := LastRecord(dir, ""); rec.Selection.Partial {
		t.Error("a setting that is only speed made the run partial")
	}
	out := testutil.Repo(t, map[string]string{".probaci.yml": strings.Replace(good, "isolation: host", "isolation: host, workspace: checkout", 1)})
	relaxedRun(t, RunInput{Path: out}, exitcode.Pass, "write to the checkout")
	if _, _, err := Run(t.Context(), RunInput{Path: out, Committed: true}, nil); exitcode.Of(err) != exitcode.Usage {
		t.Errorf("a commit cannot be tested in the checkout: %v", err)
	}
}

// Only the reviewed file may let a run spend money.
func TestAnotherConfigurationCannotAllowPaidCalls(t *testing.T) {
	testutil.Isolate(t)
	paid := strings.Replace(twoJobs, "jobs:", "ai: {mode: local, local_model: {backend: ollama, model: m}, eval: {enabled: true, run: 'true', max_usd: 5, max_requests: 9, timeout: 1m, price_per_mtok_in: 3, price_per_mtok_out: 15}}\njobs:", 1)
	other := filepath.Join(t.TempDir(), "other.yml")
	if err := os.WriteFile(other, []byte(paid), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string]map[string]string{"with its own file": {".probaci.yml": twoJobs}, "without one": {"a": ""}} {
		opt, err := prepare(RunInput{Path: testutil.Repo(t, files), ConfigFile: other})
		if err != nil {
			t.Fatal(name, err)
		}
		if ai := opt.Config.AI; ai.Eval != nil || ai.Mode == "local" {
			t.Errorf("%s: %+v", name, ai)
		}
	}
	reviewed := testutil.Repo(t, map[string]string{".probaci.yml": paid})
	if err := os.WriteFile(other, []byte(twoJobs), 0o600); err != nil {
		t.Fatal(err)
	}
	if opt, err := prepare(RunInput{Path: reviewed, ConfigFile: other}); err != nil || opt.Config.AI.Eval == nil {
		t.Errorf("the project's own section is lost: %v", err)
	}
}

func TestAReviewedRunIsRefusedWhenAnythingChangesIt(t *testing.T) {
	testutil.Isolate(t)
	green := strings.ReplaceAll(twoJobs, "'false'", "'true'")
	files := map[string]string{".probaci.yml": green}
	dir := testutil.Repo(t, files)
	if _, code, err := Run(t.Context(), RunInput{Path: dir, ReviewedOnly: true}, nil); err != nil || code != exitcode.Pass {
		t.Fatalf("an ordinary run: %v %v", code, err)
	}
	for _, line := range []string{"PROBACI_TIMEOUT=60s", "PROBACI_NETWORK=open", "PROBACI_PROFILE=hardened"} {
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Run(t.Context(), RunInput{Path: dir, ReviewedOnly: true}, nil); exitcode.Of(err) != exitcode.Usage {
			t.Errorf("%s: %v", line, err)
		}
	}
	if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Run(t.Context(), RunInput{Path: dir, ReviewedOnly: true, Skip: []string{"b"}}, nil); exitcode.Of(err) != exitcode.Usage {
		t.Errorf("a skipped job: %v", err)
	}
}

func TestACommitOfAnotherSystemIsNotTheGitCommit(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": twoJobs, "sub/.hg/requires": ""})
	old := vcs.Only
	t.Cleanup(func() { vcs.Only = old })
	if err := os.MkdirAll(filepath.Join(dir, ".hg"), 0o755); err != nil {
		t.Fatal(err)
	}
	for only, partial := range map[string]bool{"": false, "hg": true} {
		vcs.Only = only
		opt, err := prepare(RunInput{Path: dir, Committed: true})
		if err != nil || plan.Partial(opt.Request) != partial {
			t.Errorf("vcs %q: %v, %+v", only, err, opt.Request)
		}
	}
}

func TestSeveralProjectsWithoutAConfiguration(t *testing.T) {
	testutil.Isolate(t)
	a, b := testutil.Repo(t, map[string]string{"x": ""}), testutil.Repo(t, map[string]string{"x": ""})
	other := filepath.Join(t.TempDir(), "other.yml")
	if err := os.WriteFile(other, []byte(strings.ReplaceAll(twoJobs, "'false'", "'true'")), 0o600); err != nil {
		t.Fatal(err)
	}
	many, code := RunMany(t.Context(), []string{a, b}, RunInput{ConfigFile: other}, 1, func(string) func(runner.Event) { return nil })
	if code != exitcode.Pass || len(many.Projects) != 2 || many.Projects[1].Report == nil {
		t.Errorf("%v %+v", code, many)
	}
}
