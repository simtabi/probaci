package report

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// The ways compilers and linters name a file and a line that genericRe cannot read.
var (
	// MSBuild, dotnet format and tsc: App.cs(4,26): error CS0029: text [App.csproj]
	parenRe = regexp.MustCompile(`^\s*(.+?)\((\d+),(\d+)(?:,\d+,\d+)?\): (error|warning) ([A-Z]+\d*): (.+)$`)
	// Bicep: /work/main.bicep(2,7) : Error BCP055: text [https://aka.ms/...]
	bicepRe = regexp.MustCompile(`^(.+?)\((\d+),\d+\) : (Error|Warning) ([\w-]+): (.+?)(?: \[https?://[^\]]+\])?$`)
	// cfn-lint: a.yaml:6:7:6:16:E3002:text, with where it ends as well
	cfnRe = regexp.MustCompile(`^(.+?):(\d+):\d+:\d+:\d+:([EWI]\d{4}):(.+)$`)
	// Which project MSBuild was building.
	projectRe = regexp.MustCompile(`\s\[[^\]]+proj(?:::[^\]]+)?\]$`)
	// Maven: [ERROR] /work/App.java:[3,26] text
	mavenRe = regexp.MustCompile(`^\[(ERROR|WARNING)\] (.+?):\[(\d+),(\d+)\] (.+)$`)
	// Kotlin, by Gradle and by Maven: e: file:///work/App.kt:1:32 text
	kotlinRe = regexp.MustCompile(`^(?:([ew]): |\[(ERROR|WARNING)\] )file://(.+?):(\d+):(\d+) (.+)$`)
	// dart analyze: error - lib/a.dart:2:24 - text - rule
	dartRe = regexp.MustCompile(`^\s*(error|warning|info) - (.+?):(\d+):(\d+) - (.+) - (\w+)$`)
	// cargo fmt --check: Diff in /work/src/lib.rs:5:
	rustfmtRe = regexp.MustCompile(`^Diff in (.+?)(?::(\d+))?:$`)
	// gosec: [/work/a.go:234] - G704 (CWE-918): text (Confidence: HIGH, Severity: HIGH)
	gosecRe = regexp.MustCompile(`^\[(.+?):(\d+)(?:-\d+)?\] - (G\d+)(?: \([^)]*\))?: (.+?)(?: \(Confidence: \w+, Severity: \w+\))?$`)
	// Checkstyle, by Gradle: [ant:checkstyle] [ERROR] /work/A.java:3:8: text [UnusedImports]
	checkstyleRe = regexp.MustCompile(`^\[ant:checkstyle\] \[(ERROR|WARN)\] (.+?):(\d+)(?::\d+)?: (.+?)(?: \[(\w+)\])?$`)
	// SpotBugs, by Maven, names the class and its file without the folder.
	spotbugsRe = regexp.MustCompile(`^\[ERROR\] ((?:High|Medium|Low): .+?) \[([\w.$]+)\] .*?\b(\w+\.\w+):\[lines? (\d+)[^\]]*\] (\w+)$`)
	// Spotless, by either: a heading, each file on a line of its own, and what to change in it.
	spotlessHead = regexp.MustCompile(`The following files had format violations:$|^\W*Violations also present in:$`)
	spotlessFile = regexp.MustCompile(`^(?:\[ERROR\] {5}| {6})(\S.*\.\w+)$`)
	spotlessLine = regexp.MustCompile(`^(?:\[ERROR\])?\s+@@ -(\d+)`)
	// cargo-deny: error[banned]: text, then where, below it.
	denyHead  = regexp.MustCompile(`^(error|warning)\[([a-z][\w-]+)\]: (.+)$`)
	denyPlace = regexp.MustCompile(`^\s*┌─ (.+?):(\d+):\d+$`)
	// Nix: error: text, then its place on the next line.
	nixHead  = regexp.MustCompile(`^\s*error: (.+)$`)
	nixPlace = regexp.MustCompile(`^\s+at (/.+?|\S+\.nix):(\d+):\d+:$`)
	// Infection: 1) /work/src/Cart.php:14    [M] GreaterThanOrEqualTo [ID] 5bb6e9
	mutantRe = regexp.MustCompile(`^\d+\) (\S.*?):(\d+)\s+\[M\] (\w+)`)
	// xo: the file on a line of its own, then an indented line for each finding.
	xoFile = regexp.MustCompile(`^\s+(\S+):\d+:\d+$`)
	xoLine = regexp.MustCompile(`^\s+[✖⚠]\s+(\d+):\d+\s+(.+?)\s{2,}(\S+)$`)

	// sqlfluff: == [models/a.sql] FAIL, then L:   2 | P:   1 | CP01 | text
	sqlFile = regexp.MustCompile(`^== \[(.+)\] FAIL$`)
	sqlLine = regexp.MustCompile(`^L:\s*(\d+) \| P:\s*\d+ \|\s*(\w+) \| (.+)$`)
	// Perl's Test::More: a test, then its place on the next line.
	perlTest  = regexp.MustCompile(`^\s*#\s+Failed test(?: '(.+)')?$`)
	perlPlace = regexp.MustCompile(`^\s*#\s+at (.+) line (\d+)\.$`)
	// rebar3 eunit: 1) shop_tests:add_test/0: module 'shop_tests', then why and where.
	eunitTest  = regexp.MustCompile(`^\s+\d+\) (\w+:\w+/\d+)\b`)
	eunitWhy   = regexp.MustCompile(`^\s+Failure/Error: (.+)$`)
	eunitPlace = regexp.MustCompile(`^\s+%% (.+?):(\d+):in `)

	// RSpec, at its end: rspec ./spec/sum_spec.rb:8 # sum fails
	rspecRe    = regexp.MustCompile(`^(?:rspec|crystal spec) (\S+?):(\d+) # (.+)$`)
	rubocopMsg = regexp.MustCompile(`^[CWEFIR]: (?:\[\w+\] )?([A-Z]\w*(?:/\w+)+): (.+)$`)
	// ExUnit: 1) test fails (ShopTest), then the file and line, then why.
	exunitTest  = regexp.MustCompile(`^\s+\d+\) test (.+) \(([\w.]+)\)$`)
	exunitPlace = regexp.MustCompile(`^\s+(\S+\.exs):(\d+)$`)
	// zig build test: error: 'shop.test.adds' failed, then the frames it came through.
	zigTest  = regexp.MustCompile(`^error: '(.+)' failed:?\s*(.*)$`)
	zigPlace = regexp.MustCompile(`^\s+(\S+\.zig):(\d+):\d+: 0x[0-9a-f]+ in test\.`)

	nimPlace = regexp.MustCompile(`^\s*(?:\.\.\.\s+)?(\S+\.nims?)\((\d+), \d+\):? (Check failed|Error): (.+)$`)
	nimTest  = regexp.MustCompile(`^\s*(?:\.\.\.\s+)?\[FAILED\] (.+)$`)

	ocamlPlace  = regexp.MustCompile(`^File "(.+?)", lines? (\d+)`)
	alcotestRe  = regexp.MustCompile(`^\s+\[FAIL\]\s+(\S.*?)\s+\d+\s+(.+?)\.?\s*$`)
	alcotestWhy = regexp.MustCompile(`^FAIL (.+)$`)
	ocamlError  = regexp.MustCompile(`^Error(?: \(([^)]+)\))?: (.+)$`)

	// gleeunit: assert test/shop_test.gleam:9, then its name and what it asserted.
	gleamPlace = regexp.MustCompile(`^(?:assert|let assert|panic|todo) (\S+\.gleam):(\d+)$`)
	gleamTest  = regexp.MustCompile(`^\s*test: (\S+)$`)
	gleamCode  = regexp.MustCompile(`^\s*code: (.+)$`)

	// Julia: Shop: Test Failed at test/runtests.jl:4, then the expression.
	juliaPlace = regexp.MustCompile(`^(?:.+: )?(?:Test Failed|Error During Test) at (\S+\.jl):(\d+)$`)
	juliaWhat  = regexp.MustCompile(`^\s+(?:Expression|Test threw exception): (.+)$`)
	// clojure.test: FAIL in (adds) (shop_test.clj:6), then what it expected.
	cljPlace = regexp.MustCompile(`^(?:FAIL|ERROR) in \((\S+)\) \((\S+\.cljc?):(\d+)\)$`)
	cljWhat  = regexp.MustCompile(`^(expected: .+)$`)
	// R CMD check: Running the tests in ‘tests/add.R’ failed., then what R said.
	rPlace = regexp.MustCompile(`^Running the tests in ‘(\S+)’ failed\.$`)
	rWhat  = regexp.MustCompile(`^\s+Error(?: in .+? )?: (.+)$`)

	// Terraform and OpenTofu: Error: text, then on main.tf line 5, in run "names":
	hclError = regexp.MustCompile(`^[│\s]*Error: (.+)$`)
	hclPlace = regexp.MustCompile(`^[│\s]*on (\S+) line (\d+)(?:, in (.+?))?:`)
	hclLines = regexp.MustCompile(`(?m)^[│ ]*on \S+ line \d+.*:$`)
	// Redocly: the file on a line of its own, then an indented line for each finding.
	apiFile = regexp.MustCompile(`^(\S+\.(?:ya?ml|json)):$`)
	apiLine = regexp.MustCompile(`^\s+(\d+):\d+\s+(error|warning)\s+([\w./-]+)\s+(.+)$`)

	// rustc and clippy put the place on a line below the message.
	rustHead   = regexp.MustCompile(`^(error|warning)(?:\[(E\d+)\])?: (.+)$`)
	rustPlace  = regexp.MustCompile(`^\s*--> (.+?):(\d+):\d+$`)
	clippyRule = regexp.MustCompile(`rust-clippy/\S+/index\.html#(\w+)`)
	rustcRule  = regexp.MustCompile(`#\[(?:allow|deny|warn|forbid)\(([\w:]+)\)\]`)
)

// compilerLine reads one line in a compiler's own format. warning is true for what did
// not make the command fail.
func compilerLine(in ParseInput, l string) (f Failure, warning, ok bool) {
	made := func(file, line, rule, msg string) Failure {
		n, _ := strconv.Atoi(line)
		return Failure{Job: in.Job, Check: in.Kind, File: in.rel(file), Line: n, Rule: rule, Message: strings.TrimSpace(msg)}
	}
	if m := parenRe.FindStringSubmatch(l); m != nil {
		return made(m[1], m[2], m[5], projectRe.ReplaceAllString(m[6], "")), m[4] == "warning", true
	}
	if m := bicepRe.FindStringSubmatch(l); m != nil {
		return made(m[1], m[2], m[4], m[5]), m[3] == "Warning", true
	}
	if m := cfnRe.FindStringSubmatch(l); m != nil {
		return made(m[1], m[2], m[3], m[4]), m[3][0] != 'E', true
	}
	if m := mavenRe.FindStringSubmatch(l); m != nil {
		return made(m[2], m[3], "", m[5]), m[1] == "WARNING", true
	}
	if m := kotlinRe.FindStringSubmatch(l); m != nil {
		return made(m[3], m[4], "", m[6]), m[1] == "w" || m[2] == "WARNING", true
	}
	if m := dartRe.FindStringSubmatch(l); m != nil {
		return made(m[2], m[3], m[6], m[5]), m[1] == "info", true // it fails on a warning too
	}
	if m := rustfmtRe.FindStringSubmatch(l); m != nil {
		return made(m[1], m[2], "", "not formatted as "+map[bool]string{true: "forge", false: "cargo"}[strings.HasSuffix(m[1], ".sol")]+" fmt does it"), false, true
	}
	if m := gosecRe.FindStringSubmatch(l); m != nil {
		return made(m[1], m[2], m[3], m[4]), false, true
	}
	if m := mutantRe.FindStringSubmatch(l); m != nil {
		return made(m[1], m[2], m[3], "no test fails when this line is changed"), false, true
	}
	if m := checkstyleRe.FindStringSubmatch(l); m != nil {
		return made(m[2], m[3], m[5], m[4]), m[1] == "WARN", true
	}
	if m := spotbugsRe.FindStringSubmatch(l); m != nil {
		folder := ""
		if i := strings.LastIndex(m[2], "."); i >= 0 {
			folder = strings.ReplaceAll(m[2][:i], ".", "/") + "/"
		}
		return made(folder+m[3], m[4], m[5], m[1]), false, true
	}
	return f, false, false
}

// nixBlock reads a fault that Nix found at lines[i], and its place on the next line.
func nixBlock(in ParseInput, lines []string, i int) (f Failure, ok bool) {
	head := nixHead.FindStringSubmatch(lines[i])
	if head == nil || i+1 == len(lines) {
		return f, false
	}
	at := nixPlace.FindStringSubmatch(lines[i+1])
	if at == nil {
		return f, false
	}
	line, _ := strconv.Atoi(at[2])
	return Failure{Job: in.Job, Check: in.Kind, File: in.rel(at[1]), Line: line, Message: head[1]}, true
}

// denyBlock reads what cargo-deny found at lines[i], and its place on the next line.
func denyBlock(in ParseInput, lines []string, i int) (f Failure, warning, ok bool) {
	head := denyHead.FindStringSubmatch(lines[i])
	if head == nil || i+1 == len(lines) {
		return f, false, false
	}
	place := denyPlace.FindStringSubmatch(lines[i+1])
	if place == nil {
		return f, false, false
	}
	n, _ := strconv.Atoi(place[2])
	return Failure{Job: in.Job, Check: in.Kind, File: in.rel(place[1]), Line: n, Rule: head[2], Message: head[3]}, head[1] == "warning", true
}

// rustBlock reads the message that starts at lines[i], down to its place and its rule.
func rustBlock(in ParseInput, lines []string, i int) (f Failure, warning, ok bool) {
	head := rustHead.FindStringSubmatch(lines[i])
	if head == nil {
		return f, false, false
	}
	f = Failure{Job: in.Job, Check: in.Kind, Rule: head[2], Message: head[3]}
	for _, l := range lines[i+1 : min(len(lines), i+60)] {
		if rustHead.MatchString(l) {
			break
		}
		if m := rustPlace.FindStringSubmatch(l); m != nil && f.File == "" {
			f.File = in.rel(m[1])
			f.Line, _ = strconv.Atoi(m[2])
		}
		if f.File == "" && strings.TrimSpace(l) != "" {
			break // the place is always the next line
		}
		if m := clippyRule.FindStringSubmatch(l); m != nil && f.Rule == "" {
			f.Rule = "clippy::" + m[1]
		} else if m := rustcRule.FindStringSubmatch(l); m != nil && f.Rule == "" {
			f.Rule = m[1]
		}
	}
	return f, head[1] == "warning", f.File != ""
}

var (
	cargoSuite  = regexp.MustCompile(`^\s+Running .+\(\S*?([\w-]+)-[0-9a-f]{16}(?:\.exe)?\)$`)
	cargoDocs   = regexp.MustCompile(`^\s+Doc-tests (\S+)$`)
	cargoTest   = regexp.MustCompile(`^test (.+?)(?: - should panic)?(?: - compile(?: fail)?)? \.\.\. (ok|FAILED|ignored)\b`)
	cargoOutput = regexp.MustCompile(`^---- (.+?)(?: - should panic)?(?: - compile(?: fail)?)? stdout ----$`)
	cargoPanic  = regexp.MustCompile(`panicked at (.+?):(\d+):\d+:$`)
	cargoDoc    = regexp.MustCompile(`^(\S+) - .*\(line (\d+)\)$`)
)

// parseCargoTest reads what cargo test prints: the stable toolchain has no other format.
func parseCargoTest(in ParseInput, failed bool) Parsed {
	var p Parsed
	suite, seen := "", map[string]int{}
	name := func(test string) string { return suite + "::" + test }
	enter := func(s string) {
		// Two crates can both have tests/api.rs.
		if suite = s; seen[s] > 0 {
			suite += "#" + strconv.Itoa(seen[s]+1)
		}
		seen[s]++
	}
	lines := strings.Split(in.Log, "\n")
	for i, l := range lines {
		l = strings.TrimRight(l, "\r")
		if m := cargoSuite.FindStringSubmatch(l); m != nil {
			enter(m[1])
			continue
		}
		if m := cargoDocs.FindStringSubmatch(l); m != nil {
			enter("doc:" + m[1])
			continue
		}
		if m := cargoTest.FindStringSubmatch(l); m != nil {
			p.Tests = append(p.Tests, TestCase{Name: name(m[1]), Status: map[string]string{"ok": "pass", "FAILED": "fail", "ignored": "skip"}[m[2]]})
			if m[2] == "FAILED" {
				p.Failures = append(p.Failures, Failure{Job: in.Job, Check: "test", Test: name(m[1]), Message: "test failed", Next: "probaci run --only-failed"})
			}
			continue
		}
		m := cargoOutput.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		for k := range p.Failures {
			if f := &p.Failures[k]; f.Test == name(m[1]) {
				cargoDetail(in, f, m[1], lines[i+1:])
			}
		}
	}
	if failed {
		p.Failures = append(p.Failures, parseGeneric(ParseInput{Job: in.Job, Kind: "build", Dir: in.Dir, Roots: in.Roots, Log: in.Log})...)
	}
	return p
}

// cargoDetail fills in where a test failed and with what, from its output.
func cargoDetail(in ParseInput, f *Failure, test string, output []string) {
	if m := cargoDoc.FindStringSubmatch(test); m != nil {
		f.File = in.rel(m[1])
		f.Line, _ = strconv.Atoi(m[2])
	}
	for i, l := range output {
		if cargoOutput.MatchString(l) || l == "failures:" {
			return
		}
		m := cargoPanic.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if f.File == "" {
			f.File = in.rel(m[1])
			f.Line, _ = strconv.Atoi(m[2])
		}
		for k, more := range output[i+1:] {
			if strings.TrimSpace(more) == "" || strings.HasPrefix(more, "note: ") {
				return
			}
			if k == 0 {
				f.Message = firstLine(more)
			} else if len(f.Log) < 4 {
				f.Log = append(f.Log, clip(strings.TrimSpace(more), 200))
			}
		}
		return
	}
}

// hclBlock reads the error that starts at lines[i], down to its place.
func hclBlock(in ParseInput, lines []string, i int) (f Failure, ok bool) {
	head := hclError.FindStringSubmatch(lines[i])
	if head == nil {
		return f, false
	}
	for _, l := range lines[i+1 : min(len(lines), i+4)] {
		if m := hclPlace.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[2])
			text := head[1]
			if m[3] != "" {
				text += " in " + m[3]
			}
			return Failure{Job: in.Job, Check: in.Kind, File: in.rel(m[1]), Line: n, Message: text}, true
		}
	}
	return f, false
}

// testBlock reads a failed test of Perl, Erlang, Gleam or RSpec that starts at lines[i].
func testBlock(in ParseInput, lines []string, i int) (f Failure, ok bool) {
	f = Failure{Job: in.Job, Check: "test", Message: "test failed", Next: "probaci run --only-failed"}
	if m := rspecRe.FindStringSubmatch(lines[i]); m != nil {
		f.File, f.Test = in.rel(m[1]), m[3]
		f.Line, _ = strconv.Atoi(m[2])
		return f, true
	}
	if m := exunitTest.FindStringSubmatch(lines[i]); m != nil && i+2 < len(lines) {
		if at := exunitPlace.FindStringSubmatch(lines[i+1]); at != nil {
			f.File, f.Test, f.Message = in.rel(at[1]), m[2]+" "+m[1], strings.TrimSpace(lines[i+2])
			f.Line, _ = strconv.Atoi(at[2])
			return f, true
		}
	}
	if m := zigTest.FindStringSubmatch(lines[i]); m != nil {
		f.Test, f.Message = m[1], cmp.Or(m[2], f.Message)
		for k, l := range lines[i+1 : min(len(lines), i+60)] {
			if at := zigPlace.FindStringSubmatch(l); at != nil {
				f.File = in.rel(at[1])
				f.Line, _ = strconv.Atoi(at[2])
				break
			}
			if k == 0 && m[2] == "" {
				f.Message = strings.TrimSpace(l)
			}
		}
		return f, true
	}
	if m := nimPlace.FindStringSubmatch(lines[i]); m != nil {
		f.File, f.Message = in.rel(m[1]), m[4]
		f.Line, _ = strconv.Atoi(m[2])
		if m[3] == "Error" {
			f.Check, f.Next = in.Kind, "" // it does not compile
			return f, true
		}
		for _, l := range lines[i+1 : min(len(lines), i+30)] {
			if at := nimTest.FindStringSubmatch(l); at != nil {
				f.Test = at[1]
				break
			}
		}
		return f, true
	}
	if m := ocamlPlace.FindStringSubmatch(lines[i]); m != nil {
		f.File = in.rel(m[1])
		f.Line, _ = strconv.Atoi(m[2])
		for _, l := range lines[i+1 : min(len(lines), i+30)] {
			if ocamlPlace.MatchString(l) {
				break
			}
			if at := ocamlError.FindStringSubmatch(l); at != nil {
				f.Check, f.Rule, f.Message, f.Next = in.Kind, at[1], at[2], ""
				return f, true
			}
		}
		f.File, f.Line = "", 0 // a warning, or where the test that failed is declared
	}
	if m := alcotestRe.FindStringSubmatch(lines[i]); m != nil {
		f.Test = m[1] + " " + m[2]
		for _, l := range lines[i+1 : min(len(lines), i+20)] {
			if at := alcotestWhy.FindStringSubmatch(l); at != nil {
				f.Message = at[1]
				break
			}
		}
		for k := i - 1; k >= max(0, i-20); k-- {
			if at := ocamlPlace.FindStringSubmatch(lines[k]); at != nil {
				f.File = in.rel(at[1])
				f.Line, _ = strconv.Atoi(at[2])
				break
			}
		}
		return f, true
	}
	what := juliaWhat
	if m := juliaPlace.FindStringSubmatch(lines[i]); m != nil {
		f.File = in.rel(m[1])
		f.Line, _ = strconv.Atoi(m[2])
	} else if m := cljPlace.FindStringSubmatch(lines[i]); m != nil {
		f.Test, f.File, what = m[1], in.rel(m[2]), cljWhat
		f.Line, _ = strconv.Atoi(m[3])
	} else if m := rPlace.FindStringSubmatch(lines[i]); m != nil {
		f.File, what = m[1], rWhat
	}
	if f.File != "" {
		f.Message = "test failed"
		for _, l := range lines[i+1 : min(len(lines), i+20)] {
			if m := what.FindStringSubmatch(l); m != nil {
				f.Message = m[1]
				break
			}
		}
		return f, true
	}
	if m := gleamPlace.FindStringSubmatch(lines[i]); m != nil {
		f.File = in.rel(m[1])
		f.Line, _ = strconv.Atoi(m[2])
		for _, l := range lines[i+1 : min(len(lines), i+3)] {
			if m := gleamTest.FindStringSubmatch(l); m != nil {
				f.Test = m[1]
			} else if m := gleamCode.FindStringSubmatch(l); m != nil {
				f.Message = m[1]
			}
		}
		return f, true
	}
	place := eunitPlace
	if m := perlTest.FindStringSubmatch(lines[i]); m != nil {
		f.Test, place = m[1], perlPlace
	} else if m := eunitTest.FindStringSubmatch(lines[i]); m != nil {
		f.Test = m[1]
	} else {
		return f, false
	}
	for _, l := range lines[i+1 : min(len(lines), i+12)] {
		if perlTest.MatchString(l) || eunitTest.MatchString(l) {
			break
		}
		if m := eunitWhy.FindStringSubmatch(l); m != nil {
			f.Message = m[1]
		}
		if m := place.FindStringSubmatch(l); m != nil {
			f.File = in.rel(m[1])
			f.Line, _ = strconv.Atoi(m[2])
			break
		}
	}
	return f, f.File != ""
}
