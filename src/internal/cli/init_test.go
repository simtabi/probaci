package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestInitAddsWhatIsAskedFor(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"README.md": "x", "ci/build.yml": "on: push\njobs:\n  b:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make build\n"})
	if out, code := lci(t, dir, "init", "--with", "nothing", "--json"); code != 2 || !strings.Contains(out, "fs-scan") {
		t.Errorf("an unknown check: exit %d %s", code, out)
	}
	if out, code := lci(t, dir, "init", "--workflow", "ci/none.yml", "--json"); code != 2 {
		t.Errorf("a workflow that is not there: exit %d %s", code, out)
	}
	if out, code := lci(t, dir, "init", "--interactive"); code != 2 {
		t.Errorf("nobody to ask: exit %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".local-ci.yml")); err == nil {
		t.Fatal("a refused init wrote the configuration")
	}
	out, code := lci(t, dir, "init", "--with", "fs-scan,grype", "--workflow", filepath.Join(dir, "ci/build.yml"), "--env-example", "--json")
	if code != 0 || !strings.Contains(out, ".env.example") {
		t.Fatalf("exit %d %s", code, out)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".local-ci.yml"))
	for _, want := range []string{"name: fs-scan", "name: grype", "grype.anchore.io", "name: file:build:b", "make build"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in\n%s", want, b)
		}
	}
	if out, code := lci(t, dir, "config", "validate", "--json"); code != 0 {
		t.Errorf("exit %d %s", code, out)
	}
}

func TestVendorSaysWhatIsMissing(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".drone.yml": "x"})
	t.Setenv("PATH", t.TempDir())
	if out, code := lci(t, dir, "vendor", "lint", "--json"); code != 4 || !strings.Contains(out, `"missing"`) {
		t.Errorf("exit %d %s", code, out)
	}
	for _, args := range [][]string{{"run", "--platform", "travis"}, {"run", "--", "-v"}, {"lint", "a", "b"}, {"lint", "--platform", "gitlab"}} {
		if out, code := lci(t, dir, append([]string{"vendor"}, append([]string{args[0], "--json"}, args[1:]...)...)...); code != 2 {
			t.Errorf("%v: exit %d %s", args, code, out)
		}
	}
}
