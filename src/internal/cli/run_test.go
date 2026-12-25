package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func job(run string) string {
	return "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n  - {name: check, kind: custom, tiers: [pre-commit, pre-push], run: '" + run + "'}\n"
}

func TestCommittedRunsTheLastCommit(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": job("grep -q good a && ! test -e new"), "a": "good"})
	testutil.Write(t, dir, map[string]string{"a": "bad", "new": "1"})
	if out, code := pbc(t, dir, "run", "--json"); code != 1 {
		t.Fatalf("the edited files: exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "run", "--committed", "--json"); code != 0 {
		t.Errorf("the commit: exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "run", "--committed", "--staged", "--json"); code != 2 {
		t.Errorf("two snapshots at once: exit %d %s", code, out)
	}
	sub := testutil.Repo(t, map[string]string{"pkg/.probaci.yml": job("test -f a && ! test -e pkg"), "pkg/a": "1", "b": "1"})
	if out, code := pbc(t, filepath.Join(sub, "pkg"), "run", "--committed", "--json"); code != 0 {
		t.Errorf("a project in a subfolder: exit %d %s", code, out)
	}
	empty := testutil.Repo(t, map[string]string{"a": "1"})
	testutil.Git(t, empty, "rm", "-q", "a")
	testutil.Git(t, empty, "commit", "-q", "-m", "empty")
	testutil.Write(t, empty, map[string]string{".probaci.yml": job("true")})
	if out, code := pbc(t, empty, "run", "--committed", "--json"); code != 4 || !strings.Contains(out, "has no files") {
		t.Errorf("a commit without files: exit %d %s", code, out)
	}
	cvs := t.TempDir()
	testutil.Write(t, cvs, map[string]string{".probaci.yml": job("true"), "CVS/Root": ""})
	if out, code := pbc(t, cvs, "run", "--committed", "--json"); code != 4 || !strings.Contains(out, "cvs") {
		t.Errorf("cvs: exit %d %s", code, out)
	}
}

func TestAProjectUnderAnotherSystemCanPassAndSaysWhatWasNotChecked(t *testing.T) {
	if _, err := exec.LookPath("hg"); err != nil {
		t.Log("hg is not installed; a marker folder stands in")
	}
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".probaci.yml": job("true"), ".hg/x": ""})
	doc, code := checkRun(t, dir)
	w, _ := doc["warnings"].([]any)
	if code != 0 || len(w) != 1 || !strings.Contains(w[0].(string), "hg checkout") {
		t.Errorf("exit %d, warnings %v", code, w)
	}
	if out, code := pbc(t, dir, "run", "--tier", "pre-commit", "--json"); code != 0 {
		t.Errorf("pre-commit cannot ask git what changed, so it runs everything: exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "run", "--changed-only", "--json"); code != 4 {
		t.Errorf("--changed-only cannot be done: exit %d %s", code, out)
	}
	bare := t.TempDir()
	testutil.Write(t, bare, map[string]string{".probaci.yml": job("true")})
	if _, code := checkRun(t, bare); code != 4 {
		t.Errorf("no history at all still stops the tier: exit %d", code)
	}
}

func TestSeveralProjectsGiveOneAnswer(t *testing.T) {
	testutil.Isolate(t)
	good := testutil.Repo(t, map[string]string{".probaci.yml": job("true")})
	bad := testutil.Repo(t, map[string]string{".probaci.yml": job("false")})
	none := t.TempDir()
	out, code := pbc(t, t.TempDir(), "run", good, bad, "--parallel-repos", "2", "--json")
	doc := oneJSON(t, out)
	list, _ := doc["projects"].([]any)
	if code != 1 || len(list) != 2 || doc["exit_name"] != "check_failed" {
		t.Fatalf("exit %d %s", code, out)
	}
	records := map[string]bool{}
	for i, want := range []string{"pass", "check_failed"} {
		one := list[i].(map[string]any)
		rep, _ := one["report"].(map[string]any)
		if one["exit_name"] != want || rep == nil {
			t.Errorf("project %d: %v", i, one)
			continue
		}
		records[rep["record"].(string)] = true
	}
	if len(records) != 2 {
		t.Errorf("each project keeps its own record: %v", records)
	}
	out, code = pbc(t, t.TempDir(), "run", good, none, "--json")
	if doc := oneJSON(t, out); code != 3 || doc["exit_name"] != "config_invalid" {
		t.Errorf("a path without a config: exit %d %s", code, out)
	}
	if out, code := pbc(t, t.TempDir(), "run", good, good, "--json"); code != 2 {
		t.Errorf("the same project twice: exit %d %s", code, out)
	}
	single, _ := pbc(t, good, "run", "--json")
	if doc := oneJSON(t, single); doc["projects"] != nil || doc["run_id"] == nil {
		t.Errorf("one project keeps the usual report: %s", single)
	}
}

// The two ways to ask for one GitHub workflow: by its jobs, which works without a
// tier, and by its file, which is not a project.
func TestOneWorkflowIsRunByTheNameOfItsJobs(t *testing.T) {
	testutil.Isolate(t)
	const steps = "on: push\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps: [{run: 'exit 3'}]\n"
	dir := testutil.Repo(t, map[string]string{".github/workflows/ci.yml": steps, "a": "1"})
	if out, code := pbc(t, dir, "init"); code != 0 {
		t.Fatalf("init: exit %d %s", code, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".probaci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{".probaci.yml": strings.Replace(string(raw), "isolation: container", "isolation: host", 1)})
	if out, code := pbc(t, dir, "run", "--job", "gha:ci:*"); code != 1 || !strings.Contains(out, "FAIL gha:ci:t") {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "run", "--tier", "pre-push", "--job", "gha:ci:*", "--json"); code != 2 || !strings.Contains(out, "leave the tier out") {
		t.Errorf("in another tier: exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "run", ".github/workflows/ci.yml", "--json"); code != 2 || !strings.Contains(out, "takes project folders") {
		t.Errorf("a file: exit %d %s", code, out)
	}
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": strings.Replace(steps, "exit 3", "exit 4", 1)})
	if out, _ := pbc(t, dir, "doctor"); !strings.Contains(out, "gha:ci:t (other steps)") {
		t.Errorf("doctor does not see that the workflow changed: %s", out)
	}
}

func TestDryRunListsTheJobsAndRunsNothing(t *testing.T) {
	testutil.Isolate(t)
	marker := filepath.ToSlash(filepath.Join(t.TempDir(), "ran"))
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n" +
		"  - {name: check, kind: custom, tiers: [pre-push], run: \"touch '" + marker + "' # \\e[31mred\"}\n  - {name: later, kind: custom, tiers: [full], run: 'true'}\n  - {name: real, kind: eval, tiers: [pre-push], builtin: eval}\n"})
	out, code := pbc(t, dir, "run", "--dry-run", "--json")
	doc := oneJSON(t, out)
	jobs, _ := doc["jobs"].([]any)
	if code != 0 || doc["dry_run"] != true || doc["tier"] != "pre-push" || len(jobs) != 4 {
		t.Fatalf("exit %d %s", code, out)
	}
	seen := map[string]map[string]any{}
	for _, j := range jobs {
		seen[j.(map[string]any)["name"].(string)] = j.(map[string]any)
	}
	if j := seen["check"]; j["skip"] != nil || !strings.Contains(j["run"].(string), marker) || j["timeout"] != "15m0s" {
		t.Errorf("check: %v", j)
	}
	if j := seen["later"]; j["skip"] != "not in tier pre-push" {
		t.Errorf("later: %v", j)
	}
	if j := seen["real"]; j["skip"] != "ai.eval.enabled is false" {
		t.Errorf("real: %v", j)
	}
	if j := seen["guardrails"]; j == nil || j["skip"] != nil {
		t.Errorf("the added guardrails are not listed: %v", j)
	}
	if out, code := pbc(t, dir, "run", "--dry-run"); code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "2 job(s) would run, 2 skipped") {
		t.Errorf("exit %d %q", code, out)
	}
	for _, p := range []string{marker, filepath.Join(dir, ".probaci")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("a dry run left %s", p)
		}
	}
	if _, code := pbc(t, dir, "run", "--dry-run", "--job", "nope"); code != 2 {
		t.Errorf("an unknown job: exit %d", code)
	}
}

func TestLicensesPrintsEveryNotice(t *testing.T) {
	out, code := pbc(t, t.TempDir(), "licenses")
	if code != 0 || strings.Count(out, strings.Repeat("=", 78)) < 50 || !strings.Contains(out, "github.com/spf13/cobra") || !strings.Contains(out, "Web UI: bootstrap") {
		t.Errorf("exit %d, %d bytes", code, len(out))
	}
}
