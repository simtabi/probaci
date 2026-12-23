package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

// A pre-commit run looks at changed files only. Committing one does not mend the job.
func TestOnlyFailedRetriesAJobWhoseFileWasCommittedSince(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": jobsHead + "  - {name: q, kind: custom, tiers: [pre-commit], paths: ['a/**'], run: 'false'}\n"})
	testutil.Write(t, dir, map[string]string{"a/x": "1"})
	if out, code := lci(t, dir, "run", "--tier", "pre-commit"); code != 1 {
		t.Fatalf("%d %s", code, out)
	}
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "x")
	if out, code := lci(t, dir, "run", "--only-failed"); code != 1 {
		t.Errorf("the failed job was not tried again: %d %s", code, out)
	}
}

// `run --only-failed` is what a failed run suggests next, so it must try that run's
// jobs again, in whatever tier they are.
func TestOnlyFailedRunsWhatTheLastRunRan(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".local-ci.yml": `version: 1
runner: {isolation: host}
jobs:
  - {name: slow, kind: custom, tiers: [full], run: 'test -f fixed'}
  - {name: quick, kind: custom, tiers: [pre-push, full], run: 'true'}
`})
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "f")
	for _, first := range [][]string{{"run", "--job", "slow"}, {"run", "--tier", "full"}} {
		_ = os.Remove(filepath.Join(dir, "fixed"))
		if out, code := lci(t, dir, first...); code != 1 {
			t.Fatalf("%v: %d %s", first, code, out)
		}
		for range 2 { // the second time, the last run is itself a retry
			if out, code := lci(t, dir, "run", "--only-failed"); code != 1 || !strings.Contains(out, "slow") {
				t.Errorf("after %v: %d, the failed job was not tried again\n%s", first, code, out)
			}
		}
		testutil.Write(t, dir, map[string]string{"fixed": ""})
		if out, code := lci(t, dir, "run", "--only-failed"); code != 0 {
			t.Errorf("after the fix: %d %s", code, out)
		}
	}
}
