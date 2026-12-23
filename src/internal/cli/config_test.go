package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/store"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

const oneJob = "version: 1\nproject: p\nrunner: {isolation: host}\njobs:\n  - {name: ok, kind: custom, tiers: [pre-commit, pre-push], run: \"true\"}\n"

func TestConfigShowsWhatARunUses(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": oneJob, "sub/a": "1"})

	out, code := lci(t, dir, "config", "show", "--json")
	if code != 0 {
		t.Fatalf("show: exit %d %s", code, out)
	}
	shown := oneJSON(t, out)
	cfg, _ := shown["config"].(map[string]any)
	if ai, _ := cfg["ai"].(map[string]any); ai["mode"] != "offline" {
		t.Errorf("show must print the effective config, defaults included: %v", cfg["ai"])
	}
	if _, code := lci(t, dir, "run", "--tier", "pre-commit", "--json"); code != 0 {
		t.Fatalf("run: exit %d", code)
	}
	st := store.New(dir)
	id, err := st.Last()
	if err != nil {
		t.Fatal(err)
	}
	var rec report.Record
	if err := store.ReadJSON(filepath.Join(st.RunDir(id), "record.json"), &rec); err != nil {
		t.Fatal(err)
	}
	if shown["config_hash"] != rec.ConfigHash || rec.ConfigHash == "" {
		t.Errorf("show has hash %v, the run record %s", shown["config_hash"], rec.ConfigHash)
	}

	out, _ = lci(t, filepath.Join(dir, "sub"), "config", "path", "--json")
	if p, _ := oneJSON(t, out)["path"].(string); filepath.Base(filepath.Dir(p)) != filepath.Base(dir) {
		t.Errorf("path from a subfolder: %s", out)
	}
	out, code = lci(t, dir, "config", "validate", "--json")
	if doc := oneJSON(t, out); code != 0 || doc["valid"] != true {
		t.Errorf("validate: exit %d %s", code, out)
	}
}

func TestConfigValidateFailsOnABadFile(t *testing.T) {
	testutil.Isolate(t)
	for name, body := range map[string]string{
		"not yaml": "jobs: [", "unknown key": oneJob + "nope: 1\n", "no command": "version: 1\njobs:\n  - {name: a, kind: test, tiers: [full]}\n",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".local-ci.yml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, sub := range []string{"validate", "show"} {
			out, code := lci(t, dir, "config", sub, "--json")
			if doc := oneJSON(t, out); code != 3 || doc["exit_name"] != "config_invalid" || !strings.Contains(doc["error"].(string), ".local-ci.yml") {
				t.Errorf("%s, %s: exit %d %s", name, sub, code, out)
			}
		}
	}
	if out, code := lci(t, t.TempDir(), "config", "path", "--json"); code != 3 {
		t.Errorf("no config: exit %d %s", code, out)
	}
}

func checkRun(t *testing.T, dir string) (map[string]any, int) {
	t.Helper()
	out, code := lci(t, dir, "run", "--tier", "pre-push", "--json")
	return oneJSON(t, out), code
}

func TestVersionsWarnsWhenAWorkflowPinDiffers(t *testing.T) {
	testutil.Isolate(t)
	run := func(goVersion string) (map[string]any, int) {
		dir := testutil.Repo(t, map[string]string{
			".local-ci.yml":            "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n  - {name: versions, kind: lint, tiers: [pre-push], builtin: versions}\n",
			"go.mod":                   "module x\n\ngo 1.27\n",
			".github/workflows/ci.yml": "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/setup-go@v7\n        with:\n          go-version: '" + goVersion + "'\n",
		})
		return checkRun(t, dir)
	}
	doc, code := run("1.24.x")
	w, _ := doc["warnings"].([]any)
	if code != 0 || len(w) != 1 || !strings.Contains(w[0].(string), "1.24.x") || !strings.Contains(w[0].(string), "go.mod") {
		t.Errorf("a differing pin warns and does not fail: exit %d, warnings %v", code, w)
	}
	if doc, code := run("1.27.5"); code != 0 || doc["warnings"] != nil {
		t.Errorf("a matching pin: exit %d %v", code, doc["warnings"])
	}
}

func TestCommitlintReadsEveryNewCommit(t *testing.T) {
	testutil.Isolate(t)
	cfg := "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n  - {name: commitlint, kind: lint, tiers: [pre-push], builtin: commitlint}\n"
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": cfg, ".commitlintrc.json": `{"extends": ["@commitlint/config-conventional"]}`})
	testutil.Git(t, dir, "switch", "-qc", "work")
	commit := func(subject string) {
		testutil.Git(t, dir, "commit", "-q", "--allow-empty", "-m", subject)
	}
	commit("feat: add a thing")
	if doc, code := checkRun(t, dir); code != 0 {
		t.Fatalf("good subjects: exit %d %v", code, doc["failures"])
	}
	commit("Added stuff")
	commit("fix: one")
	commit("fix: two")
	doc, code := checkRun(t, dir)
	f, _ := doc["failures"].([]any)
	if code != 1 || len(f) == 0 || !strings.Contains(f[0].(map[string]any)["message"].(string), "Added stuff") {
		t.Errorf("a bad subject three commits back: exit %d %v", code, f)
	}
}

func TestConfigMigrateRefusesAnExistingFile(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"probaci.json": `{"project": {"test_cmd": "true"}, "docker": {"enabled": false}, "members": ["x"]}`})
	out, code := lci(t, dir, "config", "migrate", "--json")
	doc := oneJSON(t, out)
	if u, _ := doc["unmapped"].([]any); code != 0 || len(u) != 3 { // docker.enabled, members, and what test_cmd loses
		t.Fatalf("migrate: exit %d %s", code, out)
	}
	if out, code := lci(t, dir, "run", "--job", "test", "--json"); code != 0 {
		t.Errorf("the new config does not run the old command: exit %d %s", code, out)
	}
	before, _ := os.ReadFile(filepath.Join(dir, ".local-ci.yml"))
	if out, code := lci(t, dir, "config", "migrate", "--json"); code != 2 || !strings.Contains(out, "--force") {
		t.Errorf("an existing file: exit %d %s", code, out)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, ".local-ci.yml")); string(after) != string(before) {
		t.Error("the existing file was changed")
	}
	if _, code := lci(t, dir, "config", "migrate", "probaci.json", "--force", "--json"); code != 0 {
		t.Errorf("--force: exit %d", code)
	}
	if out, code := lci(t, t.TempDir(), "config", "migrate", "--json"); code != 2 {
		t.Errorf("nothing to migrate: exit %d %s", code, out)
	}
}
