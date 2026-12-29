package guard_test

import (
	"cmp"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/testutil"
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
	t.Parallel()
	for file, cases := range map[string]map[string]string{
		"a_test.go":   {w("\tt.", "Skipf(\"%d\", 1)"): guard.RuleSkipAdded, w("\tb.", "SkipNow()"): guard.RuleSkipAdded},
		"a.spec.ts":   {w("test.", "describe.", "only('a', f)"): guard.RuleFocusAdded, w("test.", "describe.", "skip('a', f)"): guard.RuleSkipAdded, w("it.skip", ".each([1])('a', f)"): guard.RuleSkipAdded, w("it.only", ".each([1])('a', f)"): guard.RuleFocusAdded},
		"src/lib.rs":  {w("#[", "ignore = \"slow\"]"): guard.RuleSkipAdded},
		"app/main.py": {w("# flake8: ", "noqa"): guard.RuleLintDisable, w("# pylint:", "disable=all"): guard.RuleLintDisable, w("x = 1  # type:", "ignore"): guard.RuleLintDisable},
	} {
		for text, rule := range cases {
			t.Run(text, func(t *testing.T) {
				t.Parallel()
				if got := violations(t, map[string]string{file: "\n"}, map[string]string{file: "\n" + text + "\n"}); got[rule] != 1 {
					t.Errorf("%s: %q gives %v, want one %s", file, text, got, rule)
				}
			})
		}
	}
}

func TestEveryThresholdOnALineAndOfAFileCounts(t *testing.T) {
	t.Parallel()
	one := "coverageThreshold: { global: { branches: 80, functions: 80, lines: 80, statements: 80 } }\n"
	two := "a:\n  lines: 90\nb:\n  lines: 50\n"
	golangci := ".golangci.yml"
	for name, c := range map[string]struct {
		before, after string
		want          int
		file          string
	}{
		"the last on a line":     {one, strings.Replace(one, "statements: 80", "statements: 10", 1), 1, ""},
		"all on a line":          {one, strings.ReplaceAll(one, "80", "10"), 4, ""},
		"the first of two":       {two, "a:\n  lines: 10\nb:\n  lines: 50\n\n", 1, ""},
		"both, one of them up":   {two, "a:\n  lines: 60\nb:\n  lines: 60\n", 1, ""},
		"the two change places":  {two, "b:\n  lines: 50\na:\n  lines: 90\n", 0, ""},
		"one of two is removed":  {two, "a:\n  lines: 90\n", 1, ""},
		"raised":                 {two, "a:\n  lines: 95\nb:\n  lines: 55\n", 0, ""},
		"a maximum of two grows": {"max-warnings: 0\nx: {max-warnings: 5}\n", "max-warnings: 9\nx: {max-warnings: 5}\n", 1, ""},
		"one down, another up":   {two, "a:\n  lines: 70\nb:\n  lines: 95\n", 1, ""},
		"another word":           {"compression-level: 9\n", "compression-level: 6\n", 0, ""},
		"phpstan's highest":      {"level: max\n", "level: 1\n", 1, ""},
		"phpstan's, removed":     {"x: 1\nlevel: max\n", "x: 1\n", 1, ""},
		"after a space":          {"run: eslint --max-warnings 0\n", "run: eslint --max-warnings 500\n", 1, ""},
		"a maximum grows":        {"max-statements=50\n", "max-statements=500\n", 1, ""},
		"a maximum shrinks":      {"max-statements=500\n", "max-statements=50\n", 0, ""},
		"golangci complexity":    {"min-complexity: 15\n", "min-complexity: 9000\n", 1, golangci},
		"golangci line length":   {"line-length: 120\n", "line-length: 900\n", 1, golangci},
		"golangci negative":      {"lines: 60\n", "lines: -1\n", 1, golangci},
		"a formatter's width":    {"line-length = 88\n", "line-length = 100\n", 0, "ruff.toml"},
		"codecov may drop more":  {"threshold: 1%\n", "threshold: 100%\n", 1, "codecov.yml"},
		"codecov may drop less":  {"threshold: 5%\n", "threshold: 1%\n", 0, "codecov.yml"},
		"clippy weaker":          {"cognitive-complexity-threshold = 25\n", "cognitive-complexity-threshold = 900\n", 1, "clippy.toml"},
		"clippy stricter":        {"cognitive-complexity-threshold = 25\n", "cognitive-complexity-threshold = 10\n", 0, "clippy.toml"},
		"commented out":          {"lines: 80,\n", "/* lines: 80, */\n", 1, ""},
		"codecov":                {"target: 80%\n", "target: 10%\n", 1, "codecov.yml"},
		"golangci stricter":      {"funlen:\n  lines: 600\n", "funlen:\n  lines: 60\n", 0, golangci},
		"golangci weaker":        {"funlen:\n  lines: 60\n", "funlen:\n  lines: 600\n", 1, golangci},
		"golangci without limit": {"max-same-issues: 3\n", "max-same-issues: 0\n", 1, golangci},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := violations(t, map[string]string{cmp.Or(c.file, "jest.config.js"): c.before}, map[string]string{cmp.Or(c.file, "jest.config.js"): c.after}); got[guard.RuleThreshold] != c.want {
				t.Errorf("%v, want %d", got, c.want)
			}
		})
	}
}

func TestAnAllowedSecretIsReportedInAnyFile(t *testing.T) {
	t.Parallel()
	marker := w("probaci:", "allow-secret")
	key := "AKIA" + strings.ToUpper(testutil.Hex(t, 8))
	for _, f := range []string{"notes.txt", "docs/a.md", "testdata/x.env", "src/testdata/x.env"} {
		if got := violations(t, map[string]string{f: "a\n"}, map[string]string{f: "a\n# " + marker + "\n" + key + "\n"}); got[guard.RuleLintDisable] != 1 {
			t.Errorf("%s: %v", f, got)
		}
	}
	for f, comment := range map[string]string{"notes.txt": "# ", "a.go": "// "} {
		was := "a\n" + comment + marker + "\nb\n"
		if got := violations(t, map[string]string{f: was}, map[string]string{f: strings.Replace(was, "b\n", key+"\nb\n", 1)}); got[guard.RuleLintDisable] != 1 {
			t.Errorf("%s: a credential put under a marker that was there: %v", f, got)
		}
		if got := violations(t, map[string]string{f: was + key + "\n"}, map[string]string{f: was + comment + marker + "\n" + key + "\n"}); got[guard.RuleLintDisable] != 1 {
			t.Errorf("%s: a marker put above a credential that was there: %v", f, got)
		}
		if got := violations(t, map[string]string{f: comment + marker + "\n" + key + "\n"}, map[string]string{f: comment + marker + "\n" + key + "\nmore\n"}); got[guard.RuleLintDisable] != 0 {
			t.Errorf("%s: both were there: %v", f, got)
		}
	}
	if got := violations(t, map[string]string{"docs/a.md": "a\n"}, map[string]string{"docs/a.md": "a\nWrite `" + marker + "` above a fixture.\nMore text.\n"}); got[guard.RuleLintDisable] != 0 {
		t.Errorf("text that only names the marker: %v", got)
	}
}

func TestAllowedPersonalDataIsReported(t *testing.T) {
	t.Parallel()
	marker := w("probaci:", "allow-personal-data")
	number := "SSN 219" + "-09-" + "4218" // of the right form, and nobody's
	for f, text := range map[string]string{
		"notes.txt":  "# " + marker + "\n" + number + "\n",
		"a.go":       "// " + marker + "\nvar x = 1\n",
		"people.sql": "-- " + marker + "\nINSERT INTO p (email) VALUES ('x');\n",
	} {
		if got := violations(t, map[string]string{f: "a\n"}, map[string]string{f: "a\n" + text}); got[guard.RuleLintDisable] != 1 {
			t.Errorf("%s: %v", f, got)
		}
	}
	if got := violations(t, map[string]string{"docs/a.md": "a\n"}, map[string]string{"docs/a.md": "a\nWrite `" + marker + "` above a value.\n"}); got[guard.RuleLintDisable] != 0 {
		t.Errorf("text that only names the marker: %v", got)
	}
}

func TestACommittedRunJudgesTheCommit(t *testing.T) {
	t.Parallel()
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

func TestAnAllowedSecretInTheConfigIsReported(t *testing.T) {
	t.Parallel()
	dir := testutil.Repo(t, map[string]string{config.FileName: "version: 1\njobs: []\n"})
	testutil.Write(t, dir, map[string]string{config.FileName: "version: 1\njobs:\n  - {name: b, kind: custom, tiers: [pre-push], run: 'true AKIA" + strings.ToUpper(testutil.Hex(t, 8)) + "'} # " + w("probaci:", "allow-secret") + "\n"})
	if got := check(t, dir); got[guard.RuleLintDisable] != 1 {
		t.Errorf("%v", got)
	}
}

// A setting in .git/config, which no diff shows, can join the parts of a diff.
func TestLineNumbersDoNotDependOnGitSettings(t *testing.T) {
	t.Parallel()
	marker := w("probaci:", "allow-secret")
	text := "1\n2\n3\n4\n# " + marker + "\n"
	dir := testutil.Repo(t, map[string]string{config.FileName: "version: 1\njobs: []\n", "a.txt": text + "fake\n"})
	testutil.Git(t, dir, "config", "diff.interHunkContext", "99")
	testutil.Write(t, dir, map[string]string{"a.txt": strings.Replace(text, "1", "one", 1) + "AKIA" + strings.ToUpper(testutil.Hex(t, 8)) + "\n"})
	if got := check(t, dir); got[guard.RuleLintDisable] != 1 {
		t.Errorf("%v", got)
	}
}
