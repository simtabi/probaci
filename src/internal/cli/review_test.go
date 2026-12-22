package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

const jobsHead = "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n"

func TestAStagedOrCommittedRunUsesThatConfig(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": job("test -e fixed"), "a": "1"})
	testutil.Write(t, dir, map[string]string{".local-ci.yml": job("true"), "a": "2"})
	testutil.Git(t, dir, "add", "a")
	for _, flag := range []string{"--staged", "--committed"} {
		if out, code := lci(t, dir, "run", flag, "--json"); code != 1 {
			t.Errorf("%s ran the jobs of the file on disk: exit %d %s", flag, code, out)
		}
	}
}

func TestStagingOnlyADeletionRunsTheJobs(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": job("test -e needed"), "needed": "1", "other": "1"})
	testutil.Git(t, dir, "rm", "-q", "needed")
	if out, code := lci(t, dir, "run", "--tier", "pre-commit", "--staged", "--json"); code != 1 {
		t.Errorf("a commit that only deletes a file: exit %d %s", code, out)
	}
}

func TestOnlyFailedRunsWhatWasSkipped(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": jobsHead + "  - {name: a, kind: custom, tiers: [pre-push], run: 'true'}\n  - {name: b, kind: custom, tiers: [pre-push], run: 'test -e fixed'}\n"})
	if out, code := lci(t, dir, "run", "--job", "a", "--json"); code != 0 {
		t.Fatalf("job a: exit %d %s", code, out)
	}
	if out, code := lci(t, dir, "run", "--only-failed", "--json"); code != 1 {
		t.Errorf("job b never ran, so it did not pass: exit %d %s", code, out)
	}
	testutil.Write(t, dir, map[string]string{"fixed": "1"})
	for _, want := range []string{"2 passed", "1 passed"} { // guardrails, and b until it passed
		if out, code := lci(t, dir, "run", "--only-failed", "--json"); code != 0 || !strings.Contains(out, want) {
			t.Errorf("fixed: exit %d, want %s: %s", code, want, out)
		}
	}
}

func TestACredentialInACommitMessageIsMasked(t *testing.T) {
	testutil.Isolate(t)
	token := "ghp_" + testutil.Hex(t, 20)
	dir := testutil.Repo(t, map[string]string{
		".local-ci.yml":     jobsHead + "  - {name: commitlint, kind: lint, tiers: [pre-push], builtin: commitlint}\n",
		".commitlintrc.yml": "extends: ['@commitlint/config-conventional']\n",
	})
	testutil.Git(t, dir, "switch", "-qc", "work")
	testutil.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "Added "+token)
	out, code := lci(t, dir, "run", "--json")
	if code != 1 || strings.Contains(out, token) || !strings.Contains(out, "Added ***") {
		t.Errorf("exit %d %s", code, out)
	}
	err := filepath.WalkDir(filepath.Join(dir, ".local-ci"), func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		if b, err := os.ReadFile(p); err != nil || strings.Contains(string(b), token) {
			t.Errorf("%s holds the token (%v)", p, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCommitlintWithoutARuleIsNotAPass(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{
		".local-ci.yml":     jobsHead + "  - {name: commitlint, kind: lint, tiers: [pre-push], builtin: commitlint}\n",
		".commitlintrc.yml": "extends: ['@acme/commitlint']\n",
	})
	testutil.Git(t, dir, "switch", "-qc", "work")
	testutil.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "whatever")
	out, _ := lci(t, dir, "run", "--json")
	if !strings.Contains(out, "turns on no rule") {
		t.Errorf("nothing was checked and nothing says so: %s", out)
	}
}

func TestConfigShowMasksInsideTheDocument(t *testing.T) {
	testutil.Isolate(t)
	pass := testutil.Hex(t, 8)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": jobsHead + "  - {name: a, kind: custom, tiers: [pre-push], run: 'true', env: {A: 'http://x:80', B: 'postgres://app:" + pass + "@db/x', C: 'me@example.com'}}\n"})
	out, code := lci(t, dir, "config", "show", "--json")
	if doc := oneJSON(t, out); code != 0 || doc == nil || strings.Contains(out, pass) || !strings.Contains(out, "me@example.com") {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := lci(t, dir, "config", "--json"); code != 2 {
		t.Errorf("a command group with --json: exit %d %s", code, out)
	} else {
		oneJSON(t, out)
	}
}

func TestACommittedPreCommitRunLooksAtWhatWasCommitted(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": jobsHead + "  - {name: a, kind: custom, tiers: [pre-commit], paths: ['*.txt'], run: '! grep -q bad a.txt'}\n", "a.txt": "good\n"})
	testutil.Git(t, dir, "switch", "-qc", "work")
	testutil.Write(t, dir, map[string]string{"a.txt": "bad\n"})
	testutil.Git(t, dir, "commit", "-qam", "break it")
	testutil.Write(t, dir, map[string]string{"a.txt": "good\n"}) // put right on disk only
	if out, code := lci(t, dir, "run", "--committed", "--tier", "pre-commit", "--json"); code != 1 {
		t.Errorf("the commit is bad: exit %d %s", code, out)
	}
	testutil.Git(t, dir, "switch", "-qfc", "alone")
	testutil.Git(t, dir, "branch", "-D", "main")
	if out, code := lci(t, dir, "run", "--committed", "--tier", "pre-commit", "--json"); code != 1 {
		t.Errorf("without a base every job runs: exit %d %s", code, out)
	}
}

func TestAMovedFileAffectsThePackageItLeft(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{
		".local-ci.yml": jobsHead + "  - {name: a, dir: a, kind: custom, tiers: [pre-commit], run: test -e need.txt}\n  - {name: b, dir: b, kind: custom, tiers: [pre-commit], run: 'true'}\n",
		"a/need.txt":    strings.Repeat("some text\n", 20), "a/x": "1", "b/x": "1",
	})
	testutil.Git(t, dir, "switch", "-qc", "work")
	testutil.Git(t, dir, "mv", "a/need.txt", "b/need.txt")
	for _, flags := range [][]string{nil, {"--staged"}} {
		if out, code := lci(t, dir, append([]string{"run", "--tier", "pre-commit", "--json"}, flags...)...); code != 1 {
			t.Errorf("%v: job a lost a file: exit %d %s", flags, code, out)
		}
	}
}

func TestACommittedPreCommitRunOnTheBaseBranchRunsEverything(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": job("test -e needed"), "needed": "1"})
	testutil.Git(t, dir, "rm", "-q", "needed")
	testutil.Git(t, dir, "commit", "-qm", "break it")
	if out, code := lci(t, dir, "run", "--committed", "--tier", "pre-commit", "--json"); code != 1 {
		t.Errorf("exit %d %s", code, out)
	}
}
