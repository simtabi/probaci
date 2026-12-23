package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestDryRunOverSeveralProjects(t *testing.T) {
	a := testutil.Repo(t, map[string]string{".local-ci.yml": job("touch ran")})
	b := testutil.Repo(t, map[string]string{".local-ci.yml": job("touch ran")})
	out, code := lci(t, t.TempDir(), "run", a, b, "--dry-run", "--json")
	doc := oneJSON(t, out)
	list, _ := doc["projects"].([]any)
	if code != 0 || doc["dry_run"] != true || len(list) != 2 {
		t.Fatalf("exit %d %s", code, out)
	}
	for i, p := range list {
		one := p.(map[string]any)
		plan, _ := one["plan"].(map[string]any)
		if one["path"] != []string{a, b}[i] || plan == nil || len(plan["jobs"].([]any)) == 0 {
			t.Errorf("project %d: %v", i, one)
		}
	}
	for _, d := range []string{a, b} {
		if _, err := os.Stat(filepath.Join(d, ".local-ci")); err == nil {
			t.Errorf("%s: something was written", d)
		}
	}
	// One that cannot be planned does not hide the others, and is not a success.
	out, code = lci(t, t.TempDir(), "run", a, t.TempDir(), "--dry-run")
	if code != 3 || !strings.Contains(out, "would run") || !strings.Contains(out, "config_invalid") {
		t.Errorf("exit %d %s", code, out)
	}
}

func TestARunSaysThatItTestsUncommittedChanges(t *testing.T) {
	testutil.Isolate(t)
	const note = "uncommitted changes"
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": job("true"), "a": "1"})
	run := func(args ...string) string {
		cmd := exec.Command(bin, append([]string{"run"}, args...)...)
		cmd.Dir = dir
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	if out := run(); strings.Contains(out, note) {
		t.Errorf("a clean tree: %s", out)
	}
	testutil.Write(t, dir, map[string]string{"a": "2"})
	if out := run(); strings.Count(out, note) != 1 {
		t.Errorf("a changed file: %s", out)
	}
	for _, flag := range []string{"--committed", "--staged", "--quiet"} {
		if out := run(flag); strings.Contains(out, note) {
			t.Errorf("%s: %s", flag, out)
		}
	}
}

func TestVersionCommandAndFlagAgree(t *testing.T) {
	out, code := lci(t, t.TempDir(), "version", "--json")
	doc := oneJSON(t, out)
	if code != 0 || doc["version"] == "" || doc["os"] == "" || doc["arch"] == "" || doc["go"] == "" {
		t.Fatalf("exit %d %s", code, out)
	}
	text, _ := lci(t, t.TempDir(), "version")
	flag, _ := lci(t, t.TempDir(), "--version")
	if !strings.Contains(text, doc["version"].(string)) || !strings.Contains(flag, doc["version"].(string)) {
		t.Errorf("%q, %q", text, flag)
	}
}

func TestUIIsServe(t *testing.T) {
	out, code := lci(t, t.TempDir(), "ui", "--help")
	if code != 0 || !strings.Contains(out, "local-ci serve") {
		t.Errorf("exit %d %s", code, out)
	}
}
