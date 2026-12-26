package runner_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const (
	runJob   = "  - {name: t, kind: lint, tiers: [pre-commit, pre-push], run: 'true'}\n"
	rulesJob = "  - {name: rules, kind: guardrail, tiers: [pre-commit, pre-push], builtin: guardrails}\n"
	ignored  = ".probaci/runs/\n.probaci/passing/\n.probaci/last\n"
	marked   = "package a\n// t." + "Skip()\n"
)

func trustCfg(guardrails, jobs string) string {
	c := "version: 1\nproject: demo\nrunner: {isolation: host}\n"
	if guardrails != "" {
		c += "guardrails: {" + guardrails + "}\n"
	}
	return c + "jobs:\n" + jobs
}

func trustRepo(t *testing.T, cfg string) string {
	t.Helper()
	return testutil.Repo(t, map[string]string{config.FileName: cfg, ".gitignore": ignored, "a_test.go": "package a\n"})
}

func hasRule(r *report.Record, rule string) bool {
	for _, v := range r.Guardrails {
		if v.Rule == rule && !v.Approved {
			return true
		}
	}
	return false
}

// weaken commits a skip marker and a new config on branch.
func weaken(t *testing.T, dir, branch, cfg string) {
	t.Helper()
	if branch != "main" {
		testutil.Git(t, dir, "switch", "-q", "-c", branch)
	}
	testutil.Write(t, dir, map[string]string{config.FileName: cfg, "a_test.go": marked})
	testutil.Git(t, dir, "commit", "-qam", "weaken")
}

func TestGuardrailsRunWhateverTheConfigDeclares(t *testing.T) {
	t.Parallel()
	other := "  - {name: guardrails, kind: lint, tiers: [pre-push], run: 'true'}\n"
	for name, jobs := range map[string]string{
		"job removed":      runJob,
		"tier dropped":     runJob + strings.Replace(rulesJob, ", pre-push", "", 1),
		"name taken":       runJob + other,
		"control: present": runJob + rulesJob,
	} {
		t.Run(name, func(t *testing.T) {
			dir := trustRepo(t, trustCfg("", runJob+rulesJob))
			weaken(t, dir, "feat", trustCfg("", jobs))
			res := run(t, dir, "pre-push", nil)
			if res.Code != exitcode.Guardrail || !hasRule(res.Record, guard.RuleSkipAdded) {
				t.Errorf("%s %+v", res.Code.Name(), res.Record.Guardrails)
			}
			ran := 0
			for _, j := range res.Record.Jobs {
				if j.Runner == "builtin" {
					ran++
				}
			}
			if ran != 1 {
				t.Errorf("guardrails ran %d times", ran)
			}
		})
	}
}

func TestAChangeCannotPickItsOwnBase(t *testing.T) {
	t.Parallel()
	jobs := runJob + rulesJob
	for name, base := range map[string]string{"its own branch": "feat", "a missing branch": "nope", "a branch it made": "decoy"} {
		t.Run(name, func(t *testing.T) {
			dir := trustRepo(t, trustCfg("", jobs))
			weaken(t, dir, "feat", trustCfg("base_branch: "+base, jobs))
			testutil.Git(t, dir, "branch", "decoy")
			res := run(t, dir, "pre-push", nil)
			if res.Code != exitcode.Guardrail || !hasRule(res.Record, guard.RuleSkipAdded) || !hasRule(res.Record, guard.RuleConfigWeakened) {
				t.Errorf("%s %+v", res.Code.Name(), res.Record.Guardrails)
			}
		})
	}
	t.Run("an unpushed commit on the base branch", func(t *testing.T) {
		dir := trustRepo(t, trustCfg("", jobs))
		remote := t.TempDir()
		testutil.Git(t, remote, "init", "-q", "--bare", "-b", "main")
		testutil.Git(t, dir, "remote", "add", "origin", remote)
		testutil.Git(t, dir, "push", "-q", "-u", "origin", "main")
		if res := run(t, dir, "pre-push", nil); res.Code != exitcode.Pass {
			t.Fatalf("pushed main must pass: %s %+v", res.Code.Name(), res.Record.Jobs)
		}
		weaken(t, dir, "main", trustCfg("", jobs))
		if res := run(t, dir, "pre-push", nil); res.Code != exitcode.Guardrail {
			t.Errorf("unpushed: %s", res.Code.Name())
		}
	})
}

// With nothing to compare against, silence would read as a pass.
func TestNoBaseFailsAPostableTierAndSaysNotCheckedElsewhere(t *testing.T) {
	cfg := trustCfg("", runJob+rulesJob)
	cases := map[string]func(t *testing.T) string{
		"outside git": func(t *testing.T) string {
			testutil.Isolate(t)
			dir := t.TempDir()
			t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
			testutil.Write(t, dir, map[string]string{config.FileName: cfg})
			return dir
		},
		"no commits": func(t *testing.T) string {
			testutil.Isolate(t)
			dir := t.TempDir()
			testutil.Git(t, dir, "init", "-q", "-b", "main")
			testutil.Write(t, dir, map[string]string{config.FileName: cfg})
			return dir
		},
		"no base branch": func(t *testing.T) string {
			dir := trustRepo(t, cfg)
			testutil.Git(t, dir, "branch", "-m", "main", "trunk")
			return dir
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			dir := mk(t)
			res := run(t, dir, "pre-push", nil)
			if j := job(res.Record, "rules"); res.Code != exitcode.Environment || j.Status != report.StatusError || j.Reason == "" {
				t.Errorf("pre-push: %s %+v", res.Code.Name(), j)
			}
			res = run(t, dir, "pre-commit", nil)
			if j := job(res.Record, "rules"); res.Code != exitcode.Pass || j.Status != report.StatusSkipped || !strings.HasPrefix(j.Reason, "not checked") {
				t.Errorf("pre-commit: %s %+v", res.Code.Name(), j)
			}
		})
	}
}

// One commit drops the agent from the list and approves its own weakening.
func TestAChangeCannotRelaxTheRulesItIsJudgedBy(t *testing.T) {
	t.Parallel()
	jobs := runJob + rulesJob
	dir := trustRepo(t, trustCfg("agent_identities: [agent@example.test]", jobs))
	testutil.Git(t, dir, "switch", "-q", "-c", "feat")
	testutil.Write(t, dir, map[string]string{config.FileName: trustCfg("", jobs), "a_test.go": marked})
	entries := "approvals:\n"
	for _, f := range []string{config.FileName, "a_test.go"} {
		entries += "  - {path: " + f + ", rule: '*', sha256: " + guard.FileHash(dir, f) + ", reason: r, by: d}\n"
	}
	testutil.Write(t, dir, map[string]string{".probaci/approvals.yml": entries})
	testutil.Git(t, dir, "add", "-A")
	testutil.GitAs(t, dir, "Agent", "agent@example.test", "commit", "-q", "-m", "x")
	res := run(t, dir, "pre-push", nil)
	if res.Code != exitcode.Guardrail || !hasRule(res.Record, guard.RuleApprovalInvalid) {
		t.Errorf("%s %+v", res.Code.Name(), res.Record.Guardrails)
	}
}
