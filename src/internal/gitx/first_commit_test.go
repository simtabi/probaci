package gitx

import (
	"slices"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

// Before the first commit every file is new. Staged ones were left out, so the
// first commit passed with every job "not affected by changed files".
func TestBeforeTheFirstCommitEveryFileIsChanged(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	testutil.Write(t, dir, map[string]string{"staged.go": "1", "new.go": "1"})
	testutil.Git(t, dir, "add", "staged.go")
	got, err := Changed(dir, "")
	slices.Sort(got)
	if err != nil || !slices.Equal(got, []string{"new.go", "staged.go"}) {
		t.Errorf("changed: %v %v", got, err)
	}
}
