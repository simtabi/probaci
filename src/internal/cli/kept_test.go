package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestInitCountsTheJobsOfAFileItKeeps(t *testing.T) {
	testutil.Isolate(t)
	const own = "version: 1\njobs:\n  - {name: a, kind: custom, tiers: [full], run: make}\n"
	dir := testutil.Repo(t, map[string]string{".probaci.yml": own, "go.mod": "module x\n"})
	out, code := pbc(t, dir, "init", "--with", "grype", "--json")
	if doc := oneJSON(t, out); code != 0 || doc["jobs"] != 1.0 || !strings.Contains(out, "--with and --workflow changed nothing") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".probaci.yml")); string(b) != own {
		t.Errorf("the file is now %s", b)
	}
}

func TestInitWorksForAnyMixOfProjects(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"my app/package.json": `{"scripts":{"test":"x"}}`, "go.mod": "module x\n", "test/go.mod": "module y\n"})
	if out, code := pbc(t, dir, "init", "--json"); code != 0 {
		t.Errorf("exit %d %s", code, out)
	}
}

// A broken file is not the same as none.
func TestABrokenConfigurationIsNotTakenForNone(t *testing.T) {
	testutil.Isolate(t)
	broken := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\njobs: 3\n"})
	none := testutil.Repo(t, map[string]string{"a": "1"})
	for _, args := range [][]string{{"status"}, {"remote", "workflow"}} {
		if out, code := pbc(t, broken, args...); code != 3 {
			t.Errorf("%v on a broken file: exit %d %s", args, code, out)
		}
		if out, code := pbc(t, none, args...); code != 0 {
			t.Errorf("%v without a file: exit %d %s", args, code, out)
		}
	}
}

func TestAStatusWithoutARunIsNotPosted(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\njobs: []\n"})
	if out, code := pbc(t, dir, "status", "post", "--if-configured", "--json"); code != 0 || !strings.Contains(out, "no previous run") {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "status", "post"); code != 2 {
		t.Errorf("asked for by hand: exit %d %s", code, out)
	}
}
