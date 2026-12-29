package guard

import "regexp"

// The marker strings below are assembled from pieces on purpose. Written whole,
// this file would itself contain every skip and lint-disable marker it looks for,
// and probaci's own guardrail run would flag the guardrail's source.

func j(parts ...string) string {
	s := ""
	for _, p := range parts {
		s += p
	}
	return s
}

// skipMarkers make a test not run.
var skipMarkers = []string{
	j("t.", "Skip("), j("t.", "SkipNow("), j("b.", "Skip("),
	j("it.", "skip("), j("test.", "skip("), j("describe.", "skip("), j("x", "it("), j("x", "describe("), j("x", "test("),
	j("it.", "todo("), j("test.", "todo("), j("it.skip", "If("), j("test.skip", "If("),
	j("this.", "skip("), j("suite.", "skip("), j("context.", "skip("), j("it.concurrent.", "skip"), j("test.concurrent.", "skip"), j("describe.concurrent.", "skip"),
	j("@pytest.mark.", "skip"), j("@pytest.mark.", "xfail"), j("pytest.mark.", "skip"), j("pytest.mark.", "xfail"), j("@unittest.", "skip"), j("unittest.", "SkipTest"), j("pytest.", "skip("), j("self.", "skipTest("),
	j("markTest", "Skipped("), j("markTest", "Incomplete("), j("->", "todo("), j("#[", "Skip"),
	j("@", "Disabled"), j("@", "Ignore"), j("#[", "ignore]"),
	j("[Fact(", "Skip"), j("[Theory(", "Skip"), j("[", "Ignore"),
	j("XCT", "Skip"), j("@tag ", ":skip"), j("@tag ", "skip:"), j("@moduletag ", ":skip"), j("@moduletag ", "skip:"),
	j("x", "context("),
	j("t.", "Skipf("), j("b.", "Skipf("), j("b.", "SkipNow("), j("f.", "Skip("), j("f.", "Skipf("), j("f.", "SkipNow("),
	j("tb.", "Skip("), j("tb.", "Skipf("), j("tb.", "SkipNow("), j(".T().", "Skip("), j(".T().", "Skipf("), j(".T().", "SkipNow("),
	j("it.skip", ".each"), j("test.skip", ".each"), j("describe.skip", ".each"), j("test.", "describe.skip("), j("test.", "fixme("), j("test.", "describe.fixme("),
	j("#[", "ignore ="), j("#[", "ignore="),
}

// focusMarkers run only one test, silently dropping the rest.
var focusMarkers = []string{
	j("it.", "only("), j("test.", "only("), j("describe.", "only("), j("f", "describe("), j("context.", "only("), j("suite.", "only("),
	j("it.concurrent.", "only"), j("test.concurrent.", "only"), j("describe.concurrent.", "only"), j("@pytest.mark.", "only"),
	j("it.only", ".each"), j("test.only", ".each"), j("describe.only", ".each"), j("test.", "describe.only("),
}

// lintDisables suppress a linter, type checker or scanner.
var lintDisables = []string{
	j("eslint-", "disable"), j("@ts-", "ignore"), j("@ts-", "nocheck"), j("@ts-", "expect-error"), j("biome-", "ignore"), j("deno-lint-", "ignore"), j("oxlint-", "disable"),
	j("//", "nolint"), j("// ", "nolint"), j("#", "nosec"), j("# ", "nosec"),
	j("# ", "noqa"), j("#", "noqa"), j("# type: ", "ignore"), j("# pylint: ", "disable"), j("# pyright: ", "ignore"), j("# mypy: ", "ignore"),
	j("@phpstan-", "ignore"), j("@psalm-", "suppress"), j("phpcs:", "ignore"), j("phpcs:", "disable"), j("@codeCoverage", "Ignore"),
	j("rubocop:", "disable"), j("#[", "allow("), j("#![", "allow("), j("@Suppress", "Warnings"), j("#pragma warning ", "disable"),
	j("swiftlint:", "disable"), j("// ", "ignore:"), j("// ignore_for_", "file:"), j("shellcheck ", "disable="), j("hadolint ", "ignore"),
	j("gitleaks:", "allow"), j("probaci:", "allow-secret"), j("probaci:", "allow-personal-data"), j("istanbul ", "ignore"), j("c8 ", "ignore"), j("v8 ", "ignore"), j("pragma: no ", "cover"),
	j("flake8: ", "noqa"), j("flake8:", "noqa"), j("# type:", "ignore"), j("#type: ", "ignore"), j("#type:", "ignore"),
	j("pylint:", "disable"), j("#pylint: ", "disable"), j("pyright:", "ignore"), j("#pyright: ", "ignore"), j("mypy:", "ignore"), j("#mypy: ", "ignore"),
	j("credo:", "disable"), j("tflint-", "ignore"), j("no", "semgrep"), j("yamllint ", "disable"),
	j("ruff: ", "noqa"), j("ruff:", "noqa"), j("//lint:", "ignore"), j("//lint:", "file-ignore"), j("stylelint-", "disable"), j("@Suppress", "("), j("@file:Suppress", "("),
}

// A form is a marker whose words mean something else in other places: `skip` and
// `only` are ordinary methods of a query and a request in PHP, and `fit` trains a
// model in Python. It counts only in the files and the position given here.
type form struct {
	name  string
	files *regexp.Regexp // the file's extension
	re    *regexp.Regexp
	not   *regexp.Regexp // and the line is not this; may be nil
}

var (
	php     = regexp.MustCompile(`\.php$`)
	ruby    = regexp.MustCompile(`\.rb$`)
	calls   = regexp.MustCompile(`\.(?:[cm]?[jt]sx?|rb|swift)$`)
	scripts = regexp.MustCompile(`\.[cm]?[jt]sx?$`)
	csharp  = regexp.MustCompile(`\.cs$`)
	anyFile = regexp.MustCompile(``)
)

// starts is where a statement can begin.
const starts = `(?:^|[;{]|=>|\bdo\b|\bthen\b)\s*`

// Pest puts these at the end of a test: on the line of the test, after its closing
// brace or bracket, or on a line of their own. A query's offset is a number or is called one.
const pest = `^\s*(?:(?:it|test|describe|arch)\(.*|[}\])].*)?->`

// offsets is what a query skips: a number, a variable with such a word in its name, or a
// sum with a variable that has "page" in its name.
const offsets = `(?:[0-9]|\$(?:\w+->)*(?:(?:\w*_)?(?:pages|pagesize)|(?:(?:\w*_)?(?:offset|page|start)|\w*(?:Offset|Page|Start))(?:[A-Z_]\w*)?)\s*[-+*)]|\$(?:\w+->)*\w*page\w*\s*(?:[+*]|-[^>]))`

const (
	// quoted is a string of JavaScript.
	quoted = `'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*"|\x60[^\x60]*\x60`
	// before is what can stand in the braces ahead of an option, with one level of braces.
	// The second form knows a brace in a string, the first an apostrophe that starts none.
	before = `(?:(?:[^{}]|\{[^{}]*\})*|(?:` + quoted + `|[^{}'"\x60]|\{(?:` + quoted + `|[^{}'"\x60])*\})*)`
	// options is where a test takes them, before its body: test('title', { skip: 'reason' }.
	options = `^\s*(?:it|test|describe|suite)\(\s*(?:(?:` + quoted + `|[\w.$]+)\s*,\s*)?\{` + before + `\bskip:\s*`
)

var skipForms = []form{
	{j("->", "skip("), php, regexp.MustCompile(pest + `skip\(`), regexp.MustCompile(`^\s*(?:[}\])].*)?->skip\(\s*` + offsets)},
	{j("skip", ": true"), anyFile, regexp.MustCompile(`(?:^|[^A-Za-z0-9_.$])skip: true`), regexp.MustCompile(`\buse[A-Z]\w*\([^()]*(?:\([^()]*\)[^()]*)*skip: true`)}, // a React hook's own option
	{j("skip", ": '"), scripts, regexp.MustCompile(options + `['"\x60]`), nil},                                                                                        // node:test takes the reason
	{j("skip", ": true"), scripts, regexp.MustCompile(options + `true`), nil},
	{j("pending", "("), calls, regexp.MustCompile(starts + `pending\(`), nil},
	{j("skip", " '"), ruby, regexp.MustCompile(starts + `(?:skip|pending|xit|xspecify|xdescribe|xcontext|xexample)(?:\s*\(?\s*['"]|\s+(?:if|unless)\b|\s*$)`), nil},
	{j("skip", ": '"), ruby, regexp.MustCompile(`^\s*(?:it|specify|describe|context|example)\b.*,\s*(?:skip|pending):\s*['"]`), nil},
	{j("[Fact(", "Skip"), csharp, regexp.MustCompile(`\[(?:Fact|Theory)\(.*\bSkip\s*=`), nil},
}

var focusForms = []form{
	{j("->", "only("), php, regexp.MustCompile(pest + `only\(\s*\)`), nil},
	{j("f", "it("), calls, regexp.MustCompile(starts + `fit\(`), nil},
	{j("f", "it '"), ruby, regexp.MustCompile(starts + `(?:fit|fspecify|fdescribe|fcontext|fexample)\s+['"]`), nil},
	{j(":", "focus"), ruby, regexp.MustCompile(`\b(?:it|specify|describe|context|example)\b.*(?:,\s*:focus\b|\bfocus: true|:focus\s*=>\s*true)`), nil},
}

// findForm names the form that a line of file holds, or "".
func findForm(file, s string, list []form) string {
	for _, f := range list {
		if f.files.MatchString(file) && f.re.MatchString(s) && (f.not == nil || !f.not.MatchString(s)) {
			return f.name
		}
	}
	return ""
}

// testDecl counts test declarations per language, for "tests removed from a file".
var testDecl = regexp.MustCompile(`^\s*(?:func (?:Test|Benchmark|Fuzz)[A-Z_]|TEST(?:_[FP])?\s*\(|(?:it|test|specify)\s*\(|def test_|async def test_|public function test|#\[test\]|@Test\b|\[Fact\]|\[Theory\]|it\s+['"]|test\s+['"]|func test[A-Z])`)

// thresholdKeys match config keys that hold a limit the build must keep, and its value.
var thresholdKeys = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(threshold|fail[_-]?under|min(?:imum)?(?:[_-]?coverage)?|coverage[_-]?min|min(?:covered)?msi)\s*["']?\s*[:=]\s*["']?(-?[0-9]+(?:\.[0-9]+)?)`),
	// These are ordinary words, so another name that ends in one, compression-level, is not meant.
	regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_-])(branches|lines|functions|statements|level)\s*["']?\s*[:=]\s*["']?(-?[0-9]+(?:\.[0-9]+)?|max\b)`),
	regexp.MustCompile(`(?i)(max[_-]?(?:issues|issues-per-linter|same-issues|warnings|errors|statements|lines|branches|functions|complexity|args|returns|locals|depth|params))(?:\s*["']?\s*[:=]\s*["']?|\s+)([0-9]+)`),
	regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_-])(target)\s*["']?\s*:\s*["']?([0-9]+(?:\.[0-9]+)?)%`), // codecov
}

// golangciKeys are limits only in golangci-lint's configuration. Elsewhere a line
// length is a formatter's setting.
var golangciKeys = regexp.MustCompile(`(?i)(min-complexity|line-length)\s*["']?\s*[:=]\s*["']?(-?[0-9]+)`)

// ignoreWords mark a widened exclusion inside a lint or coverage config.
var ignoreWords = regexp.MustCompile(`(?i)\b(ignore|ignores|ignorePatterns|ignoreErrors|exclude|excludes|exclusions|omit|skip|skip-dirs|skip-files|disable|disabled|allowlist|baseline|per-file-ignores|extend-ignore)\b`)
