package guard_test

import (
	"testing"

	"github.com/simtabi/probaci/src/internal/guard"
)

// added is what one line added to a file is reported as.
func added(t *testing.T, file, line string) map[string]int {
	t.Helper()
	return violations(t, map[string]string{file: "a\n"}, map[string]string{file: "a\n" + line + "\n"})
}

func TestTheDocumentedFormsAreSeen(t *testing.T) {
	t.Parallel()
	skip, focus, lint := guard.RuleSkipAdded, guard.RuleFocusAdded, guard.RuleLintDisable
	for _, c := range []struct{ rule, file, line string }{
		{skip, "test_a.py", "pytestmark = " + w("pytest.mark.", "skip") + "(reason='x')"},
		{skip, "test_a.py", "raise " + w("unittest.", "SkipTest") + "('x')"},
		{skip, "a.test.js", w("this.", "skip()")},
		{skip, "a.test.js", w("suite.", "skip('a', f)")},
		{skip, "a.test.js", w("context.", "skip('a', f)")},
		{skip, "a.test.js", w("test.concurrent.", "skip('a', f)")},
		{skip, "a.test.js", "test('a', { " + w("skip", ": true") + " }, f)"},
		{skip, "a.test.js", "test('a', { env: { A: 1 }, " + w("skip", ": 'why'") + " }, f)"},
		{skip, "a.test.js", "test('a', { name: '{', " + w("skip", ": 'why'") + " }, f)"},
		{skip, "a.test.js", "test('a', { env: { A: '}' }, " + w("skip", ": 'why'") + " }, f)"},
		{skip, "a.test.js", "it('a', () => { " + w("pending", "()") + " })"},
		{focus, "a.test.js", w("test.concurrent.", "only('a', f)")},
		{focus, "a.test.js", w("f", "it('a', f)")},
		{skip, "a.test.mjs", w("it.", "skip('a', f)")},
		{skip, "a.spec.mts", w("it.", "skip('a', f)")},
		{skip, "a.cy.ts", w("it.", "skip('a', f)")},
		{skip, "a_spec.rb", w("skip", " 'later'")},
		{skip, "a_spec.rb", w("x", "it 'later' do")},
		{skip, "foo_test.rb", w("skip", " 'later'")},
		{focus, "a_spec.rb", w("f", "it 'later' do")},
		{focus, "a_spec.rb", "it 'a', " + w(":", "focus") + " do"},
		{skip, "a_test.go", w("s.T().", "Skip('x')")},
		{skip, "a_test.go", w("tb.", "Skip('x')")},
		{skip, "a_test.exs", w("@tag ", "skip: \"why\"")},
		{skip, "a_test.exs", w("@moduletag ", ":skip")},
		{skip, "ATest.cs", w("[Fact(", "DisplayName=\"a\", ", "Skip=\"b\")]")},
		{skip, "tests/ATest.php", w("it('a', f)", "->", "skip();")},
		{skip, "tests/ATest.php", w("})", "->", "skip($later);")},
		{skip, "tests/ATest.php", w("    ->", "skip('later')")},
		{skip, "tests/ATest.php", w("    ->", "skip($later);")},
		{skip, "tests/ATest.php", w("])", "->", "skip();")},
		{skip, "tests/ATest.php", w(")", "->", "skip();")},
		{skip, "tests/ATest.php", w("    ->", "skip($notStarted);")},
		{skip, "tests/ATest.php", w("})", "->", "skip($homepage);")},
		{skip, "tests/ATest.php", w("    ->", "skip($pagesAreBroken)")},
		{skip, "tests/ATest.php", w("    ->", "skip($pagebroken)")},
		{skip, "tests/ATest.php", w("    ->", "skip($pager)")},
		{skip, "tests/ATest.php", w("    ->", "skip($homepage->broken)")},
		{skip, "a.test.js", "test('useCart( adds', { " + w("skip", ": true") + " }, () => {});"},
		{skip, "a.test.js", "describe('it\\'s => slow', { timeout: 1, " + w("skip", ": 'later'") + " }, () => {});"},
		{focus, "tests/ATest.php", w("])", "->", "only();")},
		{skip, "a.test.js", "test('useCart() adds', { " + w("skip", ": true") + " }, () => {});"},
		{skip, "a.test.js", "test('adds', { " + w("skip", ": true") + " }, () => { useFakeTimers(); });"},
		{skip, "a.test.js", "test('adds', { " + w("skip", ": 'later'") + " }, () => {});"},
		{focus, "FooSpec.swift", w("f", "it(\"a\") { }")},
		{skip, "FooSpec.swift", w("pending", "(\"a\") { }")},
		{skip, "a_spec.rb", w("skip", "('later')")},
		{skip, "a_spec.rb", w("skip", " if slow?")},
		{skip, "a_spec.rb", "it 'a', " + w("skip", ": 'later'") + " do"},
		{focus, "tests/ATest.php", w("})", "->", "only();")},
		{lint, "a.py", w("# ruff: ", "noqa")},
		{lint, "a.go", w("//lint:", "ignore SA1 x")},
		{lint, "a.go", w("//lint:", "file-ignore SA1 x")},
		{lint, "a.css", w("/* stylelint-", "disable */")},
		{lint, "a.kt", w("@Suppress", "(\"X\")")},
	} {
		t.Run(c.line, func(t *testing.T) {
			t.Parallel()
			if got := added(t, c.file, c.line); got[c.rule] != 1 {
				t.Errorf("%s in %s: %v, want %s", c.line, c.file, got, c.rule)
			}
		})
	}
	for _, f := range []string{"a.test.mjs", "a.test.cjs", "a.spec.mts", "foo_test.rb", "foo_test.cc", "a.cy.ts"} {
		if !guard.IsTestFile(f) {
			t.Errorf("%s is no test file", f)
		}
	}
}

func TestOrdinaryCodeIsNoSkip(t *testing.T) {
	t.Parallel()
	for _, c := range [][2]string{
		{"tests/ATest.php", w("$q->", "skip(10)->take(5);")},
		{"tests/ATest.php", w("    ->", "skip(10)")},
		{"tests/ATest.php", w("    ->", "skip($offset)")},
		{"tests/ATest.php", w(")", "->", "skip(10)->take(5)->get();")},
		{"tests/ATest.php", w("])", "->", "skip($request->pageSize * 2)->get();")},
		{"tests/ATest.php", w("    ->", "skip($page_start - 1)")},
		{"a.test.js", "it('pages', async () => { await list({ take: 1, " + w("skip", ": 'abc'") + " }); });"},
		{"tests/ATest.php", w("    ->", "skip($pages * 10)")},
		{"tests/ATest.php", w("    ->", "skip($homepage * 10)")},
		{"tests/ATest.php", w("    ->", "skip($pagesize)")},
		{"a.test.js", "test('a', { name: 'b' }, () => { const c = '}'; list({ " + w("skip", ": 'x'") + " }); });"},
		{"tests/ATest.php", w("$r->", "only(['a']);")},
		{"tests/ATest.php", w("    ->", "only(['a', 'b'])")},
		{"a.test.tsx", "useQuery(Q, { " + w("skip", ": true") + " })"},
		{"a.test.tsx", "const { data } = useQuery(Q, { variables: f(x), " + w("skip", ": true") + " });"},
		{"tests/fixtures/app/.eslintignore", "dist"},
		{"a.test.js", "const p = " + w("pending", "()")},
		{"test_a.py", "    def " + w("f", "it(self, X):")},
		{"a_spec.rb", "let(:x) { " + w("list.", "skip 'a'") + " }"},
	} {
		t.Run(c[1], func(t *testing.T) {
			t.Parallel()
			if got := added(t, c[0], c[1]); len(got) != 0 {
				t.Errorf("%s in %s: %v", c[1], c[0], got)
			}
		})
	}
}

func TestAConfigInATestFolderKeepsItsLimits(t *testing.T) {
	t.Parallel()
	for f, c := range map[string][2]string{"test/vitest.config.ts": {"lines: 90\n", "lines: 1\n"}, "tests/pyproject.toml": {"fail_under = 90\n", "fail_under = 1\n"}, "tests/infection.json5": {"\"minMsi\": 90\n", "\"minMsi\": 1\n"}, "tests/infection.json": {"\"minCoveredMsi\": 90\n", "\"minCoveredMsi\": 1\n"}} {
		if got := violations(t, map[string]string{f: c[0]}, map[string]string{f: c[1]}); got[guard.RuleThreshold] != 1 {
			t.Errorf("%s: %v", f, got)
		}
	}
}

func TestAnEntryOfAnIgnoreListIsAnExclusion(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, before, after string
		want                int
	}{
		"eslint":        {"eslint.config.js", "x = [{\n  ignores: [\n    'dist',\n  ],\n}]\n", "x = [{\n  ignores: [\n    'dist',\n    'src',\n  ],\n}]\n", 1},
		"toml":          {"pyproject.toml", "exclude = [\n  \"a\",\n]\n", "exclude = [\n  \"a\",\n  \"src\",\n]\n", 1},
		"yaml":          {".golangci.yml", "linters:\n  disable:\n    - a\n", "linters:\n  disable:\n    - a\n    - gosec\n", 1},
		"yaml, at key":  {".golangci.yml", "disable:\n- a\n", "disable:\n- a\n- gosec\n", 1},
		"another list":  {".golangci.yml", "linters:\n  enable:\n    - a\n", "linters:\n  enable:\n    - a\n    - gosec\n", 0},
		"after a list":  {"pyproject.toml", "exclude = [\n  \"a\",\n]\nselect = [\n  \"E\",\n]\n", "exclude = [\n  \"a\",\n]\nselect = [\n  \"E\",\n  \"F\",\n]\n", 0},
		"workflow step": {".github/workflows/a.yml", "steps:\n  - run: a\n", "steps:\n  - run: a\n  - run: b\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := violations(t, map[string]string{c.file: c.before}, map[string]string{c.file: c.after}); got[guard.RuleIgnoreWidened] != c.want {
				t.Errorf("%v, want %d", got, c.want)
			}
		})
	}
}

// git reads a file name with brackets as a pattern, and app/i is one of its matches.
func TestAFileNameIsNotAPattern(t *testing.T) {
	t.Parallel()
	one, two := "it('a', f)\n", "it('a', f)\nit('b', f)\n"
	got := violations(t, map[string]string{"app/[id]/a.test.ts": two, "app/i/a.test.ts": one}, map[string]string{"app/[id]/a.test.ts": one, "app/i/a.test.ts": two})
	if got[guard.RuleTestsRemoved] != 1 {
		t.Errorf("%v", got)
	}
}
