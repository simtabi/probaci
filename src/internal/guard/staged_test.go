package guard_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// A commit takes the index, so that is what a staged run judges: an edit undone
// only on disk still counts, and one made only on disk does not.
func TestAStagedRunJudgesTheIndex(t *testing.T) {
	t.Parallel()
	const strict = "version: 1\ncoverage: {min: 80}\njobs: []\n"
	dir := testutil.Repo(t, map[string]string{"a_test.go": "package a\n", config.FileName: strict})
	testutil.Git(t, dir, "checkout", "-q", "-b", "work")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	marker := "package a\n\nfunc TestX(t *testing.T) { t.S" + "kip() }\n"
	loose := "version: 1\ncoverage: {min: 10}\njobs: []\n"
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	rules := func(staged bool) map[string]int {
		res, err := guard.Check(guard.Input{Root: dir, Config: cfg, Staged: staged})
		if err != nil || res.NotChecked != "" {
			t.Fatalf("%v %q", err, res.NotChecked)
		}
		got := map[string]int{}
		for _, v := range res.Violations {
			got[v.Rule]++
		}
		return got
	}
	write("a_test.go", marker)
	write("b_test.go", marker)
	write(config.FileName, loose)
	if got := rules(true); len(got) != 0 {
		t.Errorf("nothing is staged: %v", got)
	}
	testutil.Git(t, dir, "add", "-A")
	write("a_test.go", "package a\n")
	write("b_test.go", "package a\n")
	write(config.FileName, strict)
	if got := rules(true); got[guard.RuleSkipAdded] != 2 || got[guard.RuleConfigWeakened] == 0 {
		t.Errorf("the index holds two markers and a lower threshold: %v", got)
	}
	if got := rules(false); len(got) != 0 {
		t.Errorf("the work tree is clean: %v", got)
	}
}
