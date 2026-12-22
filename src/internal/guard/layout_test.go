package guard_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/guard"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

const layoutCfg = "version: 1\nproject: demo\ncoverage: {min: 80}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], run: 'true'}\n"

// skipCall is assembled so this file does not carry the marker it plants.
const skipCall = "t." + "Skip()"

func check(t *testing.T, root string) map[string]int {
	t.Helper()
	cfg, err := config.Load(filepath.Join(root, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	res, err := guard.Check(guard.Input{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	n := map[string]int{}
	for _, v := range res.Violations {
		n[v.Rule]++
	}
	return n
}

func TestGuardrailsWorkInASubdirectoryProject(t *testing.T) {
	for _, dir := range []string{"", "app"} {
		t.Run("project in "+dir+"/", func(t *testing.T) {
			testutil.Isolate(t)
			test := "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n}\n"
			repo := testutil.Repo(t, map[string]string{filepath.Join(dir, config.FileName): layoutCfg, filepath.Join(dir, "a_test.go"): test})
			root := filepath.Join(repo, dir)
			if n := check(t, root); len(n) != 0 {
				t.Fatalf("clean project: %v", n)
			}
			testutil.Write(t, root, map[string]string{
				config.FileName: "version: 1\nproject: demo\ncoverage: {min: 1}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], run: 'true'}\n",
				"a_test.go":     "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\t" + skipCall + "\n}\n",
			})
			n := check(t, root)
			if n[guard.RuleConfigWeakened] == 0 || n[guard.RuleSkipAdded] == 0 {
				t.Errorf("violations: %v", n)
			}
		})
	}
}

func TestDeletingATestWithANonASCIINameIsCaught(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "größe_test.go": "package a\n"})
	if err := os.Remove(filepath.Join(repo, "größe_test.go")); err != nil {
		t.Fatal(err)
	}
	if n := check(t, repo); n[guard.RuleTestDeleted] != 1 {
		t.Errorf("violations: %v", n)
	}
}

func TestHiddenEditIsAViolation(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "a_test.go": "package a\n"})
	testutil.Git(t, repo, "update-index", "--assume-unchanged", "a_test.go")
	if n := check(t, repo); n[guard.RuleHiddenEdit] != 1 {
		t.Errorf("violations: %v", n)
	}
}
