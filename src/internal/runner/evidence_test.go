package runner_test

import (
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const scanCfg = "version: 1\nproject: demo\nrunner: {isolation: host}\njobs:\n  - {name: scan, kind: secrets, tiers: [pre-commit], builtin: secret-scan}\n  - {name: look, kind: lint, tiers: [pre-commit], run: 'cat a.txt'}\n"

// awsShaped is a key of the right shape, new on every run.
func awsShaped(t *testing.T) string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("AKIA%s", base32.StdEncoding.EncodeToString(b))
}

// `probaci init` ignores .probaci/runs/, where the snapshot lives. The scan
// must still read the snapshot, and say how much of it.
func TestSecretScanReadsAnIgnoredSnapshot(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("PATH", "/usr/bin:/bin") // no gitleaks: only the builtin scanner
	dir := testutil.Repo(t, map[string]string{config.FileName: scanCfg, ".gitignore": ".probaci/runs/\n", "a.txt": "a\n", "clé.txt": "key = " + awsShaped(t) + "\n"})
	for _, changedOnly := range []bool{false, true} {
		if changedOnly {
			testutil.Write(t, dir, map[string]string{"clé.txt": "key = " + awsShaped(t) + " \n"})
		}
		res := run(t, dir, "pre-commit", func(r *plan.Request) { r.ChangedOnly = changedOnly })
		j := job(res.Record, "scan")
		log, _ := os.ReadFile(j.LogPath)
		if j.Status != report.StatusFail || len(j.Failures) != 1 || j.Failures[0].File != "clé.txt" {
			t.Errorf("changed only %v: %s %+v\n%s", changedOnly, j.Status, j.Failures, log)
		}
		if regexp.MustCompile(`scanner: 0 files`).Match(log) {
			t.Errorf("changed only %v: nothing was scanned\n%s", changedOnly, log)
		}
	}
}

// An edit can land between the first git status and the copy. The record must
// not say clean for content that is in no commit.
func TestRecordIsDirtyWhenTheTreeChangesDuringTheSnapshot(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{config.FileName: scanCfg, ".gitignore": ".probaci/runs/\n", "a.txt": "a\n"})
	if res := run(t, dir, "pre-commit", nil); res.Record.Dirty {
		t.Fatal("a committed tree must read as clean")
	}
	// A git that edits a.txt as soon as the first `git status` has answered.
	bin, real := t.TempDir(), gitPath(t)
	script := fmt.Sprintf("#!/bin/sh\n%q \"$@\"\ncode=$?\ncase \" $* \" in *' status '*) echo edited > %q;; esac\nexit $code\n", real, filepath.Join(dir, "a.txt"))
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	res := run(t, dir, "pre-commit", nil)
	log, _ := os.ReadFile(job(res.Record, "look").LogPath)
	if string(log) != "edited\n" {
		t.Fatalf("the fixture did not race the copy: %q", log)
	}
	if !res.Record.Dirty {
		t.Error("the record says clean, but the job saw an uncommitted edit")
	}
}

// The count rules fire after the diff rules, and a person can approve them too.
func TestAPersonCanApproveADroppedTest(t *testing.T) {
	t.Parallel()
	needGo(t)
	two := "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestB(t *testing.T) {}\n"
	one := "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n"
	dir := testutil.Repo(t, map[string]string{
		config.FileName: "version: 1\nproject: demo\nrunner: {isolation: host}\njobs:\n  - {name: unit, kind: test, tiers: [pre-commit], parser: go-test, run: 'go test -json ./...'}\n  - {name: rules, kind: guardrail, tiers: [pre-commit], builtin: guardrails}\n",
		".gitignore":    ".probaci/runs/\n.probaci/passing/\n.probaci/last\n",
		"go.mod":        "module a\n\ngo 1.27.0\n", "a_test.go": two,
	})
	if res := run(t, dir, "pre-commit", nil); res.Code != exitcode.Pass || res.Record.TestCount != 2 {
		t.Fatalf("base run: %s, %d tests", res.Code.Name(), res.Record.TestCount)
	}
	base := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Git(t, dir, "switch", "-q", "-c", "feat")
	testutil.Write(t, dir, map[string]string{"a_test.go": one})
	testutil.Git(t, dir, "commit", "-qam", "drop TestB")
	if res := run(t, dir, "pre-commit", nil); res.Code != exitcode.Guardrail {
		t.Fatalf("unapproved: %s", res.Code.Name())
	}
	approvals := fmt.Sprintf("approvals:\n  - {path: a_test.go, rule: tests-removed, sha256: %s, reason: r, by: d}\n  - {rule: test-count-dropped, base: %s, reason: r, by: d}\n  - {rule: tests-not-executed, base: %s, reason: r, by: d}\n", guard.FileHash(dir, "a_test.go"), base, base)
	testutil.Write(t, dir, map[string]string{".probaci/approvals.yml": approvals})
	testutil.Git(t, dir, "add", ".probaci/approvals.yml")
	testutil.Git(t, dir, "commit", "-qm", "approve")
	if res := run(t, dir, "pre-commit", nil); res.Code != exitcode.Pass {
		t.Errorf("approved: %s %+v", res.Code.Name(), res.Record.Guardrails)
	}
}

// Only the test count shows this weakening, so the run has to say for itself
// why a bot's approvals file does not lift it.
func TestFewerTestsNameARefusedApprovalsFile(t *testing.T) {
	t.Parallel()
	needGo(t)
	dir := testutil.Repo(t, map[string]string{
		config.FileName: "version: 1\nproject: demo\nrunner: {isolation: host}\njobs:\n  - {name: unit, kind: test, tiers: [pre-commit], parser: go-test, run: 'go test -json ./...'}\n  - {name: rules, kind: guardrail, tiers: [pre-commit], builtin: guardrails}\n",
		".gitignore":    ".probaci/runs/\n.probaci/passing/\n.probaci/last\n",
		"go.mod":        "module a\n\ngo 1.27.0\n",
		"a.go":          "package a\n\nvar cases = []string{\"one\", \"two\"}\n",
		"a_test.go":     "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tfor _, c := range cases {\n\t\tt.Run(c, func(*testing.T) {})\n\t}\n}\n",
	})
	testutil.Write(t, dir, map[string]string{".probaci/approvals.yml": "approvals: []\n"})
	testutil.Git(t, dir, "add", "-A")
	testutil.GitAs(t, dir, "dependabot[bot]", "1+dependabot[bot]@users.noreply.github.com", "commit", "-q", "-m", "squash")
	if res := run(t, dir, "pre-commit", nil); res.Code != exitcode.Pass {
		t.Fatalf("base run: %s %+v", res.Code.Name(), res.Record.Guardrails)
	}
	testutil.Git(t, dir, "switch", "-q", "-c", "feat")
	testutil.Write(t, dir, map[string]string{"a.go": "package a\n\nvar cases = []string{\"one\"}\n"})
	testutil.Git(t, dir, "commit", "-qam", "drop a case")
	res := run(t, dir, "pre-commit", nil)
	if res.Code != exitcode.Guardrail || !hasRule(res.Record, guard.RuleTestsMissing) || !hasRule(res.Record, guard.RuleApprovalInvalid) {
		t.Errorf("%s %+v", res.Code.Name(), res.Record.Guardrails)
	}
}

// A run that was cut off says so. That its tests did not all run is no news, and no sign
// that somebody weakened them.
func TestARunOutOfTimeIsNoViolation(t *testing.T) {
	needGo(t)
	testutil.Isolate(t)
	conf := func(budget, before string) string {
		return "version: 1\nproject: demo\nrunner: {isolation: host}\ntiers: {pre-commit: {budget: " + budget + "}}\njobs:\n  - {name: unit, kind: test, tiers: [pre-commit], parser: go-test, run: '" + before + "go test -json ./...'}\n  - {name: parts, kind: sbom, tiers: [pre-commit], builtin: sbom}\n"
	}
	dir := testutil.Repo(t, map[string]string{
		config.FileName: conf("5m", ""), "go.mod": "module a\n\ngo 1.27.0\n",
		"a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
	})
	if res := run(t, dir, "pre-commit", nil); res.Code != exitcode.Pass || res.Record.TestCount != 1 {
		t.Fatalf("base run: %s, %d tests, %+v", res.Code.Name(), res.Record.TestCount, res.Record.Jobs)
	}
	// syft that does nothing but fail when it is stopped, as the real one does.
	bin := t.TempDir()
	testutil.Write(t, bin, map[string]string{"syft": "#!/bin/sh\nexec sleep 30\n"})
	if err := os.Chmod(filepath.Join(bin, "syft"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	testutil.Write(t, dir, map[string]string{config.FileName: conf("2s", "sleep 30; ")})
	testutil.Git(t, dir, "commit", "-qam", "slower")
	res := run(t, dir, "pre-commit", nil)
	if res.Code != exitcode.Timeout || len(res.Record.Guardrails) != 0 {
		t.Errorf("%s, %+v", res.Code.Name(), res.Record.Guardrails)
	}
	if j := job(res.Record, "parts"); j.Status != report.StatusCancelled {
		t.Errorf("%s: %s", j.Status, j.Reason)
	}
}
