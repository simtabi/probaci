package guard_test

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/guard"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// w puts a marker together, so that this file does not hold one.
func w(parts ...string) string { return strings.Join(parts, "") }

func violations(t *testing.T, before, after map[string]string) map[string]int {
	t.Helper()
	before[config.FileName] = "version: 1\njobs: []\n"
	dir := testutil.Repo(t, before)
	testutil.Write(t, dir, after)
	return check(t, dir)
}

func TestEverySpellingOfAMarkerIsSeen(t *testing.T) {
	testutil.Isolate(t)
	for file, cases := range map[string]map[string]string{
		"a_test.go":   {w("\tt.", "Skipf(\"%d\", 1)"): guard.RuleSkipAdded, w("\tb.", "SkipNow()"): guard.RuleSkipAdded},
		"a.spec.ts":   {w("test.", "describe.", "only('a', f)"): guard.RuleFocusAdded, w("test.", "describe.", "skip('a', f)"): guard.RuleSkipAdded, w("it.skip", ".each([1])('a', f)"): guard.RuleSkipAdded, w("it.only", ".each([1])('a', f)"): guard.RuleFocusAdded},
		"src/lib.rs":  {w("#[", "ignore = \"slow\"]"): guard.RuleSkipAdded},
		"app/main.py": {w("# flake8: ", "noqa"): guard.RuleLintDisable, w("# pylint:", "disable=all"): guard.RuleLintDisable, w("x = 1  # type:", "ignore"): guard.RuleLintDisable},
	} {
		for text, rule := range cases {
			if got := violations(t, map[string]string{file: "\n"}, map[string]string{file: "\n" + text + "\n"}); got[rule] != 1 {
				t.Errorf("%s: %q gives %v, want one %s", file, text, got, rule)
			}
		}
	}
}

func TestEveryThresholdOnALineAndOfAFileCounts(t *testing.T) {
	testutil.Isolate(t)
	one := "coverageThreshold: { global: { branches: 80, functions: 80, lines: 80, statements: 80 } }\n"
	two := "a:\n  lines: 90\nb:\n  lines: 50\n"
	for name, c := range map[string]struct {
		before, after string
		want          int
	}{
		"the last on a line":     {one, strings.Replace(one, "statements: 80", "statements: 10", 1), 1},
		"all on a line":          {one, strings.ReplaceAll(one, "80", "10"), 4},
		"the first of two":       {two, "a:\n  lines: 10\nb:\n  lines: 50\n\n", 1},
		"both, one of them up":   {two, "a:\n  lines: 60\nb:\n  lines: 60\n", 1},
		"the two change places":  {two, "b:\n  lines: 50\na:\n  lines: 90\n", 0},
		"one of two is removed":  {two, "a:\n  lines: 90\n", 1},
		"raised":                 {two, "a:\n  lines: 95\nb:\n  lines: 55\n", 0},
		"a maximum of two grows": {"max-warnings: 0\nx: {max-warnings: 5}\n", "max-warnings: 9\nx: {max-warnings: 5}\n", 1},
	} {
		if got := violations(t, map[string]string{"jest.config.js": c.before}, map[string]string{"jest.config.js": c.after}); got[guard.RuleThreshold] != c.want {
			t.Errorf("%s: %v, want %d", name, got, c.want)
		}
	}
}

func TestAnAllowedSecretIsReportedInAnyFile(t *testing.T) {
	testutil.Isolate(t)
	marker := w("local-ci:", "allow-secret")
	key := "AKIA" + strings.ToUpper(testutil.Hex(t, 8))
	for _, f := range []string{"notes.txt", "docs/a.md", "testdata/x.env", "src/testdata/x.env"} {
		if got := violations(t, map[string]string{f: "a\n"}, map[string]string{f: "a\n# " + marker + "\n" + key + "\n"}); got[guard.RuleLintDisable] != 1 {
			t.Errorf("%s: %v", f, got)
		}
	}
	if got := violations(t, map[string]string{"docs/a.md": "a\n"}, map[string]string{"docs/a.md": "a\nWrite `" + marker + "` above a fixture.\nMore text.\n"}); got[guard.RuleLintDisable] != 0 {
		t.Errorf("text that only names the marker: %v", got)
	}
}

func TestACommittedRunJudgesTheCommit(t *testing.T) {
	testutil.Isolate(t)
	clean := "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n"
	dir := testutil.Repo(t, map[string]string{config.FileName: "version: 1\njobs: []\n", "a_test.go": clean})
	base := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Write(t, dir, map[string]string{"a_test.go": strings.Replace(clean, "{}", "{ "+w("t.", "Skip()")+" }", 1), "b_test.go": w("func TestB(t *testing.T) { t.", "Skip() }")})
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "weaker")
	// Put right on disk only: the commit is what would be pushed.
	testutil.Write(t, dir, map[string]string{"a_test.go": clean, "b_test.go": ""})
	res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir), Base: strings.TrimSpace(base), Committed: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := rules(res.Violations); len(got[guard.RuleSkipAdded]) != 2 {
		t.Errorf("the commit's two markers: %+v", res.Violations)
	}
}
