package report

import (
	"regexp"
	"strconv"
	"strings"
)

// The ways compilers and linters name a file and a line that genericRe cannot read.
var (
	// MSBuild, dotnet format and tsc: App.cs(4,26): error CS0029: text [App.csproj]
	parenRe = regexp.MustCompile(`^\s*(.+?)\((\d+),(\d+)(?:,\d+,\d+)?\): (error|warning) ([A-Z]+\d*): (.+)$`)
	// Which project MSBuild was building.
	projectRe = regexp.MustCompile(`\s\[[^\]]+proj(?:::[^\]]+)?\]$`)
	// Maven: [ERROR] /work/App.java:[3,26] text
	mavenRe = regexp.MustCompile(`^\[(ERROR|WARNING)\] (.+?):\[(\d+),(\d+)\] (.+)$`)
	// Kotlin, by Gradle and by Maven: e: file:///work/App.kt:1:32 text
	kotlinRe = regexp.MustCompile(`^(?:([ew]): |\[(ERROR|WARNING)\] )file://(.+?):(\d+):(\d+) (.+)$`)
	// dart analyze: error - lib/a.dart:2:24 - text - rule
	dartRe = regexp.MustCompile(`^\s*(error|warning|info) - (.+?):(\d+):(\d+) - (.+) - (\w+)$`)
	// cargo fmt --check: Diff in /work/src/lib.rs:5:
	rustfmtRe = regexp.MustCompile(`^Diff in (.+?):(\d+):$`)
	// xo: the file on a line of its own, then an indented line for each finding.
	xoFile = regexp.MustCompile(`^\s+(\S+):\d+:\d+$`)
	xoLine = regexp.MustCompile(`^\s+[✖⚠]\s+(\d+):\d+\s+(.+?)\s{2,}(\S+)$`)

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
		return made(m[1], m[2], "", "not formatted as cargo fmt does it"), false, true
	}
	return f, false, false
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
