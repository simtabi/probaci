package gitx_test

import (
	"testing"

	"github.com/simtabi/local-ci/src/internal/gitx"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// init writes this name as guardrails.base_branch; a wrong one stops every pre-push run.
func TestDefaultBranch(t *testing.T) {
	testutil.Isolate(t)
	repo := func(branch string) string {
		dir := testutil.Repo(t, map[string]string{"a": "1"})
		testutil.Git(t, dir, "branch", "-m", "main", branch)
		return dir
	}
	want := func(dir, name string) {
		t.Helper()
		if got := gitx.DefaultBranch(dir); got != name {
			t.Errorf("got %q, want %q", got, name)
		}
	}
	want(repo("main"), "main")
	want(repo("trunk"), "trunk")
	want(t.TempDir(), "main")
	old := repo("master")
	testutil.Git(t, old, "switch", "-q", "-c", "feat")
	want(old, "master")
	remote := repo("develop")
	clone := t.TempDir()
	testutil.Git(t, clone, "clone", "-q", remote, ".")
	testutil.Git(t, clone, "switch", "-q", "-c", "main")
	want(clone, "develop") // what origin says wins over a local main
}

// A tag may share the branch's name; the branch is what is meant.
func TestForkPointUsesTheBranchNotATag(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	base := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Git(t, dir, "switch", "-q", "-c", "feat")
	testutil.Write(t, dir, map[string]string{"a": "2"})
	testutil.Git(t, dir, "commit", "-qam", "two")
	testutil.Git(t, dir, "tag", "main")
	if got := gitx.ForkPoint(dir, "main"); got != base {
		t.Errorf("got %s, want %s", got, base)
	}
	if got := gitx.ForkPoint(dir, "missing"); got != "" {
		t.Errorf("a missing branch gave %s", got)
	}
}
