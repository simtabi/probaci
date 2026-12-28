package report_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/report"
)

// sample is what a tool really printed for a project with planted faults, on 2026-12-28.
func sample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func lines(fs []report.Failure) []string {
	var out []string
	for _, f := range fs {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s:%d %s %s", f.File, f.Line, f.Rule, f.Message)))
	}
	return out
}

func compare(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Each error once, with its file and line, and no warning beside an error.
func TestTheErrorsOfCompilersAndLinters(t *testing.T) {
	for file, want := range map[string][]string{
		"rustc.txt":   {"src/lib.rs:2 E0308 mismatched types", "src/lib.rs:3 E0425 cannot find function `missing` in this scope"},
		"clippy.txt":  {"src/lib.rs:5 unused_variables unused variable: `y`", "src/lib.rs:2 clippy::needless_return unneeded `return` statement"},
		"rustfmt.txt": {"src/lib.rs:5  not formatted as cargo fmt does it"},
		"msbuild.txt": {"Bad.cs:4 CS0029 Cannot implicitly convert type 'int' to 'string'", "Bad.cs:4 CS0103 The name 'missing' does not exist in the current context"},
		"maven.txt": {
			"src/main/java/x/App.java:3  incompatible types: int cannot be converted to java.lang.String", "src/main/java/x/App.java:3  cannot find symbol",
		},
		"maven-kotlin.txt":  {"src/main/kotlin/App.kt:1  Initializer type mismatch: expected 'String', actual 'Int'.", "src/main/kotlin/App.kt:1  Unresolved reference 'missing'."},
		"gradle-kotlin.txt": {"src/main/kotlin/App.kt:1  Initializer type mismatch: expected 'String', actual 'Int'.", "src/main/kotlin/App.kt:1  Unresolved reference 'missing'."},
		"gradle-java.txt":   {"src/main/java/x/App.java:3  incompatible types: int cannot be converted to String", "src/main/java/x/App.java:3  cannot find symbol"},
		"dart-analyze.txt": {
			"lib/sample.dart:2 invalid_assignment A value of type 'int' can't be assigned to a variable of type 'String'. Try changing the type of the variable, or casting the right-hand type to 'String'.",
			"lib/sample.dart:2 undefined_function The function 'missing' isn't defined. Try importing the library that defines 'missing', correcting the name to the name of an existing function, or defining a function named 'missing'.",
			"lib/sample.dart:2 unused_local_variable The value of the local variable 's' isn't used. Try removing the variable or using it.",
			"lib/sample.dart:2 unused_local_variable The value of the local variable 'unused' isn't used. Try removing the variable or using it.",
		},
	} {
		t.Run(file, func(t *testing.T) {
			compare(t, lines(report.Parse("generic", report.ParseInput{Log: sample(t, file)}, true).Failures), want)
		})
	}
	for file, want := range map[string]struct {
		n     int
		first string
	}{
		"dotnet-format.txt": {8, "A.Tests/T.cs:3 WHITESPACE Fix whitespace formatting. Insert '\\n'."},
		"oxlint.txt":        {5, "a.js:1 eslint(no-unused-vars) Function 'f' is declared but never used."},
		"standard.txt":      {7, "a.js:1 no-unused-vars 'f' is defined but never used."},
		"xo.txt":            {11, "a.js:1 no-unused-vars f is defined but never used. Allowed unused vars must match /^_/u."},
	} {
		got := lines(report.Parse("generic", report.ParseInput{Log: sample(t, file)}, true).Failures)
		if len(got) != want.n || got[0] != want.first {
			t.Errorf("%s: %d findings, want %d, the first %q:\n%s", file, len(got), want.n, want.first, strings.Join(got, "\n"))
		}
	}
}

func TestWarningsCountWhenNothingElseFailed(t *testing.T) {
	log := "/work/Bad.cs(5,20): warning CS0219: The variable 'unused' is assigned but its value is never used [/work/App.csproj]\n"
	compare(t, lines(report.Parse("generic", report.ParseInput{Log: log}, true).Failures), []string{"Bad.cs:5 CS0219 The variable 'unused' is assigned but its value is never used"})
}

// A job of a test runner whose code does not compile writes no report.
func TestATestJobThatDoesNotCompileSaysWhere(t *testing.T) {
	got := report.Parse("junit", report.ParseInput{Dir: "api", Log: sample(t, "maven.txt")}, true).Failures
	if len(got) != 2 || got[0].File != "api/src/main/java/x/App.java" || got[0].Line != 3 {
		t.Errorf("%+v", got)
	}
}

// On this computer or in a VM, tools print the folder the project is in there.
func TestPathsAreThoseOfTheProject(t *testing.T) {
	roots := []string{"/var/folders/x/work", "C:/probaci", "/private/var/folders/x/work"}
	for _, file := range []string{"/work/api/a.cs", "/var/folders/x/work/api/a.cs", "/private/var/folders/x/work/api/a.cs", `C:\probaci\api\a.cs`, `c:\probaci\api\a.cs`, "a.cs"} {
		got := report.Parse("generic", report.ParseInput{Dir: "api", Roots: roots, Log: file + "(4,26): error CS0029: no"}, true).Failures
		if len(got) != 1 || got[0].File != "api/a.cs" {
			t.Errorf("%s: %+v", file, got)
		}
	}
}

func results(p report.Parsed) []string {
	var out []string
	for _, c := range p.Tests {
		out = append(out, c.Status+" "+c.Name)
	}
	return out
}

func TestEveryTestOfCargoTest(t *testing.T) {
	p := report.Parse("cargo-test", report.ParseInput{Log: sample(t, "cargo-test.txt")}, true)
	compare(t, results(p), []string{"skip sample::tests::later", "pass sample::tests::adds", "fail sample::tests::plain_panic", "fail sample::tests::fails", "pass api::outside"})
	compare(t, lines(p.Failures), []string{"src/lib.rs:21  two", "src/lib.rs:14  assertion `left == right` failed: sum is wrong"})
	if f := p.Failures[1]; f.Test != "sample::tests::fails" || !slices.Equal(f.Log, []string{"left: 3", "right: 4"}) {
		t.Errorf("%+v", f)
	}
	p = report.Parse("cargo-test", report.ParseInput{Log: sample(t, "rustc.txt")}, true)
	if len(p.Tests) != 0 || len(p.Failures) != 2 || p.Failures[0].Rule != "E0308" {
		t.Errorf("code that does not compile: %+v", p)
	}
}

// The names tell the same test of two crates apart, or the guardrail that misses a test
// would see one for both.
func TestTheSameTestOfTwoCrates(t *testing.T) {
	log := strings.Repeat("     Running tests/api.rs (target/debug/deps/api-f95838b2f580766d)\n\nrunning 2 tests\ntest works ... ok\ntest panics - should panic ... ok\n\n", 2) +
		"   Doc-tests sample\n\nrunning 1 test\ntest src/lib.rs - add (line 5) ... FAILED\n\nfailures:\n\n---- src/lib.rs - add (line 5) stdout ----\nTest executable failed (exit status: 101).\n\nfailures:\n"
	p := report.Parse("cargo-test", report.ParseInput{Log: log}, true)
	compare(t, results(p), []string{"pass api::works", "pass api::panics", "pass api#2::works", "pass api#2::panics", "fail doc:sample::src/lib.rs - add (line 5)"})
	compare(t, lines(p.Failures), []string{"src/lib.rs:5  test failed"})
}

func TestTheReportsOfOtherTestRunners(t *testing.T) {
	for file, want := range map[string]struct{ tests, failures []string }{
		"bun.xml":        {[]string{"pass adds", "fail group::fails", "skip group::later"}, []string{"math.test.ts:4  expect(received).toBe(expected)"}},
		"node.xml":       {[]string{"pass test::adds", "fail group::fails", "skip group::later"}, []string{"math.test.js:6  3 == 4"}},
		"playwright.xml": {[]string{"pass tests/a.spec.ts::adds", "fail tests/a.spec.ts::group › fails", "skip tests/a.spec.ts::group › later"}, []string{"tests/a.spec.ts:4  expect(received).toBe(expected) // Object.is equality"}},
		"xunit.trx": {
			[]string{"fail App.Tests.MathTests.Fails", "pass App.Tests.MathTests.Adds", "pass App.Tests.MathTests.IsOne(n: 1)", "skip App.Tests.MathTests.Later", "fail App.Tests.MathTests.IsOne(n: 2)"},
			[]string{"MathTests.cs:6  Assert.Equal() Failure: Values differ", "MathTests.cs:8  Assert.Equal() Failure: Values differ"},
		},
		"nunit.trx": {
			[]string{"fail B.Tests.One.Row(2)", "fail B.Tests.One.Fails", "skip B.Tests.One.Later", "pass B.Tests.One.Adds"},
			[]string{"B.Tests/T.cs:3  Assert.That(n, Is.EqualTo(1))", "B.Tests/T.cs:3  Assert.That(1 + 2, Is.EqualTo(4))"},
		},
		"mstest.trx": {
			[]string{"pass A.Tests.One.Adds", "fail A.Tests.One.Row (2)", "skip A.Tests.One.Later", "fail A.Tests.One.Fails", "pass A.Tests.One.Row (1)"},
			[]string{"A.Tests/T.cs:4  Assert.AreEqual failed. Expected:<1>. Actual:<2>.", "A.Tests/T.cs:3  Assert.AreEqual failed. Expected:<4>. Actual:<3>."},
		},
	} {
		t.Run(file, func(t *testing.T) {
			p := report.Parse("junit", report.ParseInput{JUnit: []string{filepath.Join("testdata", file)}}, true)
			if len(p.Unread) > 0 {
				t.Fatal("not read")
			}
			compare(t, results(p), want.tests)
			compare(t, lines(p.Failures), want.failures)
		})
	}
}
