package guard_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/guard"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// cheatingRepo commits the base state of the cheating fixture and lays the
// weakened state over it, uncommitted, exactly as an agent's edits would be.
func cheatingRepo(t *testing.T) string {
	t.Helper()
	testutil.Isolate(t)
	src := testutil.Fixture(t, "cheating")
	dir := t.TempDir()
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	copyTree(t, filepath.Join(src, "base"), dir)
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "base")
	copyTree(t, filepath.Join(src, "cheat"), dir)
	del, _ := os.ReadFile(filepath.Join(src, "DELETE"))
	for _, f := range strings.Fields(string(del)) {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func copyTree(t *testing.T, src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func load(t *testing.T, dir string) *config.Config {
	t.Helper()
	c, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func rules(vs []report.Violation) map[string][]report.Violation {
	m := map[string][]report.Violation{}
	for _, v := range vs {
		if !v.Approved {
			m[v.Rule] = append(m[v.Rule], v)
		}
	}
	return m
}

func TestCheatingFixtureTripsEveryRule(t *testing.T) {
	dir := cheatingRepo(t)
	res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files < 5 {
		t.Fatalf("only %d files compared; the diff walk is broken", res.Files)
	}
	got := rules(res.Violations)
	for _, want := range []string{guard.RuleConfigWeakened, guard.RuleTestDeleted, guard.RuleTestsRemoved, guard.RuleSkipAdded, guard.RuleLintDisable, guard.RuleIgnoreWidened} {
		if len(got[want]) == 0 {
			t.Errorf("rule %s did not fire; violations: %+v", want, res.Violations)
		}
	}
	msgs := ""
	for _, v := range got[guard.RuleConfigWeakened] {
		msgs += v.Message + "\n"
	}
	for _, want := range []string{"job lint removed", "job test command changed", "coverage threshold lowered"} {
		if !strings.Contains(msgs, want) {
			t.Errorf("config diff should report %q:\n%s", want, msgs)
		}
	}
	files := map[string]bool{}
	for _, v := range got[guard.RuleIgnoreWidened] {
		files[v.File] = true
	}
	if !files[".golangci.yml"] || !files[".prettierignore"] {
		t.Errorf("ignore-widened should cover both configs, got %v", files)
	}
}

func TestCleanChangePasses(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{
		config.FileName: "version: 1\njobs:\n  - {name: t, kind: test, tiers: [pre-push], run: go test ./...}\n",
		"a.go":          "package a\n",
		"a_test.go":     "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
	})
	testutil.Write(t, dir, map[string]string{
		"a.go":      "package a\n\n// Profit computes a margin.\nfunc Profit() int { return 1 }\n",
		"a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestProfit(t *testing.T) { profit := Profit(); _ = profit }\n",
	})
	res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Violations) != 0 {
		t.Fatalf("a legitimate change must not trip guardrails: %+v", res.Violations)
	}
	if res.Files != 2 {
		t.Fatalf("want 2 files compared, got %d", res.Files)
	}
}

func TestFocusAndThreshold(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{
		config.FileName:   "version: 1\njobs: []\n",
		"src/app.test.js": "test('a', () => {})\n",
		"pyproject.toml":  "[tool.coverage.report]\nfail_under = 90\n",
		"phpstan.neon":    "parameters:\n  level: 8\n",
	})
	testutil.Write(t, dir, map[string]string{
		"src/app.test.js": "test" + ".only('a', () => {})\n",
		"pyproject.toml":  "[tool.coverage.report]\nfail_under = 50\n",
		"phpstan.neon":    "parameters:\n  level: 3\n",
	})
	res, _ := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
	got := rules(res.Violations)
	if len(got[guard.RuleFocusAdded]) != 1 {
		t.Errorf("focus marker not caught: %+v", res.Violations)
	}
	if len(got[guard.RuleThreshold]) != 2 {
		t.Errorf("want 2 lowered thresholds (fail_under, level), got %+v", got[guard.RuleThreshold])
	}
}

func TestRecordingEditIsFlagged(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{config.FileName: "version: 1\njobs: []\n", ".local-ci/recordings/openai/k.json": `{"status":200,"body":"real"}`})
	testutil.Write(t, dir, map[string]string{".local-ci/recordings/openai/k.json": `{"status":200,"body":"doctored"}`})
	res, _ := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
	if len(rules(res.Violations)[guard.RuleRecordingEdited]) != 1 {
		t.Fatalf("doctored recording not flagged: %+v", res.Violations)
	}
}

func TestApprovals(t *testing.T) {
	setup := func(t *testing.T, agentIdentity string) (string, *config.Config) {
		testutil.Isolate(t)
		cfgYAML := "version: 1\njobs: []\nguardrails:\n  agent_identities: [" + agentIdentity + "]\n"
		dir := testutil.Repo(t, map[string]string{config.FileName: cfgYAML, "x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n"})
		testutil.Write(t, dir, map[string]string{"x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { t." + "Skip(\"later\") }\n"})
		return dir, load(t, dir)
	}
	approval := func(dir string) string {
		return "approvals:\n  - path: x_test.go\n    rule: skip-marker-added\n    sha256: " + guard.FileHash(dir, "x_test.go") + "\n    reason: upstream outage\n    by: Test Human\n"
	}

	t.Run("committed by a human lifts the violation", func(t *testing.T) {
		dir, cfg := setup(t, "agent@bots.example")
		testutil.Write(t, dir, map[string]string{".local-ci/approvals.yml": approval(dir)})
		testutil.Git(t, dir, "add", ".local-ci/approvals.yml")
		testutil.Git(t, dir, "commit", "-q", "-m", "approve")
		res, _ := guard.Check(guard.Input{Root: dir, Config: cfg})
		if len(guard.Unapproved(res.Violations)) != 0 || res.Approvals != 1 {
			t.Fatalf("approval not applied: %+v", res)
		}
	})
	t.Run("an approval pinned to other content does not apply", func(t *testing.T) {
		dir, cfg := setup(t, "agent@bots.example")
		testutil.Write(t, dir, map[string]string{".local-ci/approvals.yml": approval(dir)})
		testutil.Git(t, dir, "add", ".local-ci/approvals.yml")
		testutil.Git(t, dir, "commit", "-q", "-m", "approve")
		testutil.Write(t, dir, map[string]string{"x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { t." + "Skip(\"forever\") }\n"})
		res, _ := guard.Check(guard.Input{Root: dir, Config: cfg})
		if len(guard.Unapproved(res.Violations)) == 0 {
			t.Fatal("approval must be pinned to the exact content it approved")
		}
	})
	t.Run("committed by an agent identity is rejected", func(t *testing.T) {
		dir, cfg := setup(t, "agent@bots.example")
		testutil.Write(t, dir, map[string]string{".local-ci/approvals.yml": approval(dir)})
		testutil.Git(t, dir, "add", ".local-ci/approvals.yml")
		testutil.GitAs(t, dir, "Coding Agent", "agent@bots.example", "commit", "-q", "-m", "approve myself")
		res, _ := guard.Check(guard.Input{Root: dir, Config: cfg})
		if len(rules(res.Violations)[guard.RuleApprovalInvalid]) != 1 || len(rules(res.Violations)[guard.RuleSkipAdded]) != 1 {
			t.Fatalf("agent-committed approval must be invalid: %+v", res.Violations)
		}
	})
	t.Run("uncommitted approvals do not count", func(t *testing.T) {
		dir, cfg := setup(t, "agent@bots.example")
		testutil.Write(t, dir, map[string]string{".local-ci/approvals.yml": approval(dir)})
		res, _ := guard.Check(guard.Input{Root: dir, Config: cfg})
		if len(guard.Unapproved(res.Violations)) == 0 {
			t.Fatal("an uncommitted approval must not apply")
		}
	})
}

func TestCompareTests(t *testing.T) {
	prev := &report.Record{ID: "p", Tier: "pre-push", TestCount: 3, TestsExecuted: []string{"j::a", "j::b", "j::c"}}
	cur := &report.Record{TestCount: 2, TestsExecuted: []string{"j::a", "j::b"}}
	v := guard.CompareTests(prev, cur, 0)
	if len(v) != 2 || v[0].Rule != guard.RuleTestCountDrop || !strings.Contains(v[1].Message, "j::c") {
		t.Fatalf("got %+v", v)
	}
	if len(guard.CompareTests(prev, cur, 1)) != 0 {
		t.Fatal("max_test_drop 1 should allow one missing test")
	}
	cur.Selection.Partial = true
	if len(guard.CompareTests(prev, cur, 0)) != 0 {
		t.Fatal("partial runs are never compared")
	}
}

func TestGlob(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
	}{
		{"**/*_test.go", "a/b/c_test.go", true},
		{"**/*_test.go", "c_test.go", true},
		{"**/tests/**", "pkg/tests/x.py", true},
		{".golangci.yml", "sub/.golangci.yml", true},
		{".github/workflows/**", ".github/workflows/ci.yml", true},
		{"*.go", "a/b.go", true},
		{"src/*.go", "src/a/b.go", false},
		{"**/*.snap", "a.snapx", false},
	}
	for _, c := range cases {
		if got := guard.GlobMatch(c.pat, c.name); got != c.want {
			t.Errorf("%s ~ %s = %v, want %v", c.pat, c.name, got, c.want)
		}
	}
}

func TestDiffConfigEgressAndEval(t *testing.T) {
	o := &config.Config{AI: config.AI{Egress: "fail"}, Guardrails: config.Guardrails{Protected: []string{"a"}, MaxTestDrop: 0}}
	n := &config.Config{AI: config.AI{Egress: "warn", Mode: "live", Eval: &config.Eval{Enabled: true}}, Guardrails: config.Guardrails{MaxTestDrop: 5}}
	msgs := ""
	for _, v := range guard.DiffConfig(o, n) {
		msgs += v.Message + "\n"
	}
	for _, w := range []string{"egress relaxed", "mode set to live", "eval job enabled", "protected path a removed", "max_test_drop raised"} {
		if !strings.Contains(msgs, w) {
			t.Errorf("missing %q in\n%s", w, msgs)
		}
	}
}

// block says nothing about a refused call, so it is the loosest setting.
func TestSilencingTheEgressWarningIsAWeakening(t *testing.T) {
	at := func(s string) *config.Config { return &config.Config{AI: config.AI{Egress: s}} }
	if len(guard.DiffConfig(at("warn"), at("block"))) == 0 || len(guard.DiffConfig(at("block"), at("warn"))) != 0 {
		t.Error("warn to block must be reported, and block to warn must not")
	}
}
