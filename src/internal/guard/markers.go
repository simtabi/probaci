package guard

import "regexp"

// The marker strings below are assembled from pieces on purpose. Written whole,
// this file would itself contain every skip and lint-disable marker it looks for,
// and local-ci's own guardrail run would flag the guardrail's source.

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
	j("@pytest.mark.", "skip"), j("@pytest.mark.", "xfail"), j("@unittest.", "skip"), j("pytest.", "skip("), j("self.", "skipTest("),
	j("markTest", "Skipped("), j("markTest", "Incomplete("), j("->", "skip("), j("->", "todo("), j("#[", "Skip"),
	j("@", "Disabled"), j("@", "Ignore"), j("#[", "ignore]"),
	j("[Fact(", "Skip"), j("[Theory(", "Skip"), j("[", "Ignore"),
	j("XCT", "Skip"), j("@tag ", ":skip"), j("skip", ": true"),
	j("pending", "("), j("x", "context("),
	j("t.", "Skipf("), j("b.", "Skipf("), j("b.", "SkipNow("), j("f.", "Skip("), j("f.", "Skipf("), j("f.", "SkipNow("),
	j("it.skip", ".each"), j("test.skip", ".each"), j("describe.skip", ".each"), j("test.", "describe.skip("), j("test.", "fixme("), j("test.", "describe.fixme("),
	j("#[", "ignore ="), j("#[", "ignore="),
}

// focusMarkers run only one test, silently dropping the rest.
var focusMarkers = []string{
	j("it.", "only("), j("test.", "only("), j("describe.", "only("), j("f", "it("), j("f", "describe("), j("context.", "only("),
	j("->", "only("), j("@pytest.mark.", "only"),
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
	j("gitleaks:", "allow"), j("local-ci:", "allow-secret"), j("istanbul ", "ignore"), j("c8 ", "ignore"), j("v8 ", "ignore"), j("pragma: no ", "cover"),
	j("flake8: ", "noqa"), j("flake8:", "noqa"), j("# type:", "ignore"), j("#type: ", "ignore"), j("#type:", "ignore"),
	j("pylint:", "disable"), j("#pylint: ", "disable"), j("pyright:", "ignore"), j("#pyright: ", "ignore"), j("mypy:", "ignore"), j("#mypy: ", "ignore"),
	j("credo:", "disable"), j("tflint-", "ignore"), j("no", "semgrep"), j("yamllint ", "disable"),
}

// testDecl counts test declarations per language, for "tests removed from a file".
var testDecl = regexp.MustCompile(`^\s*(?:func (?:Test|Benchmark|Fuzz)[A-Z_]|(?:it|test|specify)\s*\(|def test_|async def test_|public function test|#\[test\]|@Test\b|\[Fact\]|\[Theory\]|it\s+['"]|test\s+['"]|func test[A-Z])`)

// thresholdKey matches config keys that hold a minimum the build must reach.
var thresholdKey = regexp.MustCompile(`(?i)(threshold|fail[_-]?under|min(?:imum)?(?:[_-]?coverage)?|coverage[_-]?min|branches|lines|functions|statements|level|max[_-]?(?:issues|warnings))\s*["']?\s*[:=]\s*["']?(-?[0-9]+(?:\.[0-9]+)?)`)

// ignoreWords mark a widened exclusion inside a lint or coverage config.
var ignoreWords = regexp.MustCompile(`(?i)\b(ignore|ignores|ignorePatterns|ignoreErrors|exclude|excludes|exclusions|omit|skip|skip-dirs|skip-files|disable|disabled|allowlist|baseline|per-file-ignores|extend-ignore)\b`)
