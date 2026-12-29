package report

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ParseInput is what a parser sees.
type ParseInput struct {
	Job   string
	Kind  string
	Dir   string   // package dir, to make file paths project-relative
	Roots []string // where the project was while the job ran, besides a container's /work
	Log   string   // combined stdout+stderr, already secret-masked
	JUnit []string
	SARIF []string
}

// Parsed is a parser's output.
type Parsed struct {
	Failures []Failure
	Tests    []TestCase
	Unread   []string // declared reports that could not be read as what they are
}

// NothingRead is the message of a job that failed without a line that any parser knows.
const NothingRead = "exited non-zero with no recognisable error lines"

// NothingPrinted is the message of a job that failed without a word.
const NothingPrinted = "failed without printing anything; let its command say what is wrong"

// Parse dispatches on parser name. A failing job always yields at least one
// failure, even when no parser recognised anything, so nothing fails silently.
func Parse(parser string, in ParseInput, failed bool) Parsed {
	var p Parsed
	switch parser {
	case "go-test":
		p = parseGoTest(in, failed)
	case "cargo-test":
		p = parseCargoTest(in, failed)
	case "junit":
		p = Parsed{}
	case "sarif":
		p = Parsed{}
	case "none":
	default:
		if failed {
			p.Failures = parseGeneric(in)
		}
	}
	for _, f := range in.JUnit {
		jp, ok := parseJUnitFile(in, f)
		if !ok {
			p.Unread = append(p.Unread, filepath.Base(f))
		}
		p.Failures = append(p.Failures, jp.Failures...)
		p.Tests = append(p.Tests, jp.Tests...)
	}
	for _, f := range in.SARIF {
		fs, ok := parseSARIFFile(in, f)
		if !ok {
			p.Unread = append(p.Unread, filepath.Base(f))
		}
		p.Failures = append(p.Failures, fs...)
	}
	if failed && len(p.Failures) == 0 && parser == "junit" {
		p.Failures = parseGeneric(in) // the tests were never run, as the code does not compile
	}
	if failed && len(p.Failures) == 0 {
		p.Failures = []Failure{{Job: in.Job, Check: in.Kind, Message: NothingRead, Log: tail(in.Log, 8)}}
		if strings.TrimSpace(in.Log) == "" {
			p.Failures[0].Message = NothingPrinted
		}
	}
	return p
}

var genericRe = regexp.MustCompile(`^(?:\s*)([A-Za-z0-9_./\\@+-]+\.[A-Za-z0-9]+):(\d+)(?::(\d+))?:?\s*(?:(error|warning|note)[:\s]+)?(.+)$`)
var zigFrame = regexp.MustCompile(`^0x[0-9a-f]+ in `)
var bracketRule = regexp.MustCompile(`\s\(([A-Za-z0-9_./-]+)\)$|\s\[([A-Za-z0-9_./-]+)\]$|\s\[(?:Error|Warning)/([\w@./-]+\([\w@./-]+\))\]$`)

// parseGeneric reads "file:line[:col]: message" lines, which go vet, gofmt (via
// init's wrapper), ruff concise, phpstan raw, shellcheck gcc, rubocop emacs and most
// compilers emit, and the formats in compilers.go.
func parseGeneric(in ParseInput) []Failure {
	var out, warnings []Failure
	seen := map[string]bool{}
	add := func(f Failure, warning bool) {
		// MSBuild and Maven repeat every error in their summary.
		key := strings.Join([]string{f.File, strconv.Itoa(f.Line), f.Rule, f.Message}, "\x00")
		if seen[key] {
			return
		}
		seen[key] = true
		if warning {
			warnings = append(warnings, f)
		} else {
			out = append(out, f)
		}
	}
	lines := strings.Split(in.Log, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], "\r")
	}
	xo, sql, api, spotless := "", "", "", false
	for i, l := range lines {
		if len(out) >= 200 {
			break
		}
		if f, warning, ok := compilerLine(in, l); ok {
			add(f, warning)
			continue
		}
		if spotlessHead.MatchString(l) {
			spotless = true
			continue
		}
		if m := spotlessFile.FindStringSubmatch(l); m != nil && spotless {
			f := Failure{Job: in.Job, Check: in.Kind, File: in.rel(m[1]), Message: "not formatted as Spotless does it"}
			if i+1 < len(lines) {
				if at := spotlessLine.FindStringSubmatch(lines[i+1]); at != nil {
					f.Line, _ = strconv.Atoi(at[1])
				}
			}
			add(f, false)
			continue
		}
		if f, ok := nixBlock(in, lines, i); ok {
			add(f, false)
			continue
		}
		if f, warning, ok := denyBlock(in, lines, i); ok {
			add(f, warning)
			continue
		}
		if f, ok := testBlock(in, lines, i); ok {
			add(f, false)
			continue
		}
		if f, ok := hclBlock(in, lines, i); ok {
			add(f, false)
			continue
		}
		if m := apiFile.FindStringSubmatch(l); m != nil {
			api = m[1]
			continue
		}
		if m := apiLine.FindStringSubmatch(l); m != nil && api != "" {
			n, _ := strconv.Atoi(m[1])
			add(Failure{Job: in.Job, Check: in.Kind, File: in.rel(api), Line: n, Rule: m[3], Message: m[4]}, m[2] == "warning")
			continue
		}
		if m := sqlFile.FindStringSubmatch(l); m != nil {
			sql = m[1]
			continue
		}
		if m := sqlLine.FindStringSubmatch(l); m != nil && sql != "" {
			n, _ := strconv.Atoi(m[1])
			add(Failure{Job: in.Job, Check: in.Kind, File: in.rel(sql), Line: n, Rule: m[2], Message: m[3]}, false)
			continue
		}
		if f, warning, ok := rustBlock(in, lines, i); ok {
			add(f, warning)
			continue
		}
		if m := xoFile.FindStringSubmatch(l); m != nil {
			xo = m[1]
			continue
		}
		if m := xoLine.FindStringSubmatch(l); m != nil && xo != "" {
			n, _ := strconv.Atoi(m[1])
			add(Failure{Job: in.Job, Check: in.Kind, File: in.rel(xo), Line: n, Rule: m[3], Message: m[2]}, false)
			continue
		}
		m := genericRe.FindStringSubmatch(l)
		if m == nil || strings.HasPrefix(m[1], "http") || m[4] == "note" {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		msg := strings.TrimPrefix(strings.TrimSpace(m[5]), "- ")
		if msg == ":" || msg == "(test)" || zigFrame.MatchString(msg) { // a line of Sorbet's explanation, or of the stack of ExUnit or Zig
			continue
		}
		f := Failure{Job: in.Job, Check: in.Kind, File: in.rel(m[1]), Line: n, Message: msg}
		if r := bracketRule.FindStringSubmatch(msg); r != nil {
			f.Rule = r[1] + r[2] + r[3]
			f.Message = strings.TrimSpace(msg[:len(msg)-len(r[0])])
		}
		if r := rubocopMsg.FindStringSubmatch(msg); r != nil {
			f.Rule, f.Message = r[1], r[2]
		}
		if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") {
			f.Log = []string{strings.TrimSpace(lines[i+1])}
		}
		add(f, false)
	}
	if len(out) == 0 {
		return warnings[:min(len(warnings), 200)] // some checks fail on these alone
	}
	return out
}

type goEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
	Output  string `json:"Output"`
}

var goFileLine = regexp.MustCompile(`^\s+([A-Za-z0-9_./-]+\.go):(\d+): (.+)$`)

// parseGoTest reads `go test -json`. Build failures arrive as plain text (not
// JSON) on the same stream, so non-JSON lines go through the generic parser. Of a job that
// failed it also names the tests that never ended: one that hangs, or that ended the program.
func parseGoTest(in ParseInput, failed bool) Parsed {
	var p Parsed
	running := map[string]bool{}
	outputs := map[string][]string{}
	var plain []string
	sc := bufio.NewScanner(strings.NewReader(in.Log))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		var ev goEvent
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &ev) != nil {
			plain = append(plain, line)
			continue
		}
		key := ev.Package + "." + ev.Test
		switch test := ev.Package + "/" + ev.Test; ev.Action {
		case "run", "cont":
			running[test] = true
		case "pause", "pass", "fail", "skip":
			delete(running, test)
		}
		switch ev.Action {
		case "output":
			if ev.Test != "" {
				outputs[key] = append(outputs[key], strings.TrimRight(ev.Output, "\n"))
			} else if strings.Contains(ev.Output, ".go:") {
				plain = append(plain, strings.TrimRight(ev.Output, "\n"))
			}
		case "pass", "fail", "skip":
			if ev.Test == "" {
				continue
			}
			st := map[string]string{"pass": "pass", "fail": "fail", "skip": "skip"}[ev.Action]
			p.Tests = append(p.Tests, TestCase{Name: ev.Package + "/" + ev.Test, Status: st})
			if ev.Action == "fail" && !hasSubtestFailure(outputs, key) {
				f := Failure{Job: in.Job, Check: "test", Test: ev.Package + "/" + ev.Test, Message: "test failed"}
				for _, o := range outputs[key] {
					if m := goFileLine.FindStringSubmatch(o); m != nil && f.File == "" {
						f.File = pkgFile(in.Dir, ev.Package, m[1])
						f.Line, _ = strconv.Atoi(m[2])
						f.Message = m[3]
					} else if f.File != "" && strings.HasPrefix(o, "        ") && len(f.Log) < 4 {
						f.Log = append(f.Log, strings.TrimSpace(o))
					}
				}
				f.Next = "probaci run --only-failed"
				p.Failures = append(p.Failures, f)
			}
		}
	}
	if left := slices.Sorted(maps.Keys(running)); failed && len(left) > 0 {
		// Only the subtest, not the tests around it.
		left = slices.DeleteFunc(left, func(t string) bool {
			return slices.ContainsFunc(left, func(o string) bool { return strings.HasPrefix(o, t+"/") })
		})
		for _, t := range left[:min(len(left), 10)] {
			p.Failures = append(p.Failures, Failure{Job: in.Job, Check: "test", Test: t, Message: "was still running when the job ended", Next: "probaci run --only-failed"})
		}
	}
	if len(plain) > 0 {
		p.Failures = append(p.Failures, parseGeneric(ParseInput{Job: in.Job, Kind: "build", Dir: in.Dir, Roots: in.Roots, Log: strings.Join(plain, "\n")})...)
	}
	return p
}

// hasSubtestFailure avoids reporting a parent test whose failure is only that a
// subtest failed; the subtest's own entry carries the file and line.
func hasSubtestFailure(outputs map[string][]string, key string) bool {
	for _, o := range outputs[key] {
		if strings.Contains(o, "--- FAIL: ") && strings.Contains(o, "/") {
			return true
		}
	}
	return false
}

// pkgFile maps a test file name to a project path. Go prints only the base name,
// so the package directory is recovered from the module-relative import path.
func pkgFile(dir, pkg, file string) string {
	if strings.Contains(file, "/") {
		return rel(dir, file)
	}
	parts := strings.Split(pkg, "/")
	// Walk suffixes of the import path until one exists on disk under dir.
	for i := 0; i < len(parts); i++ {
		cand := filepath.Join(append([]string{dir}, append(parts[i:], file)...)...)
		if _, err := os.Stat(cand); err == nil {
			return filepath.ToSlash(cand)
		}
	}
	return rel(dir, file)
}

type junitSuites struct {
	Cases  []junitCase  `xml:"testcase"` // those of node --test outside a describe
	Suites []junitSuite `xml:"testsuite"`
}
type junitSuite struct {
	Name   string       `xml:"name,attr"`
	File   string       `xml:"file,attr"`
	Cases  []junitCase  `xml:"testcase"`
	Suites []junitSuite `xml:"testsuite"`
}
type junitCase struct {
	Name      string `xml:"name,attr"`
	Classname string `xml:"classname,attr"`
	File      string `xml:"file,attr"`
	Line      int    `xml:"line,attr"`
	Failure   *struct {
		Message string `xml:"message,attr"`
		Type    string `xml:"type,attr"`
		Body    string `xml:",chardata"`
	} `xml:"failure"`
	Error *struct {
		Message string `xml:"message,attr"`
		Body    string `xml:",chardata"`
	} `xml:"error"`
	Skipped *struct{} `xml:"skipped"`
}

var junitLoc = regexp.MustCompile(`([A-Za-z0-9_./-]+\.[a-z]+):(\d+)`)

// junitPlace finds the file and line of a failure in its text, first in the test's own file.
func junitPlace(file, body string) []string {
	if m := hclPlace.FindStringSubmatch(strings.Join(hclLines.FindStringSubmatch(body), "")); m != nil {
		return m
	}
	all := junitLoc.FindAllStringSubmatch(body, -1)
	for _, m := range all {
		if file != "" && path.Base(m[1]) == path.Base(filepath.ToSlash(file)) {
			return m
		}
	}
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

// parseJUnitFile reads a JUnit report, or the TRX one of .NET.
func parseJUnitFile(in ParseInput, name string) (Parsed, bool) {
	var p Parsed
	b, err := os.ReadFile(name)
	if err != nil {
		return p, false
	}
	if trx, ok := parseTRX(in, b); ok {
		return trx, true
	}
	// Deno colours what it writes there, and XML allows no such character.
	b = []byte(StripANSI(string(b)))
	var root junitSuites
	if xml.Unmarshal(b, &root) != nil || len(root.Suites)+len(root.Cases) == 0 {
		var single junitSuite
		if xml.Unmarshal(b, &single) != nil {
			return p, false
		}
		root = junitSuites{Suites: []junitSuite{single}}
	}
	if len(root.Cases) > 0 {
		root.Suites = append([]junitSuite{{Cases: root.Cases}}, root.Suites...)
	}
	var walk func(s junitSuite)
	walk = func(s junitSuite) {
		if file, _, ok := strings.Cut(s.Name, ".sol:"); ok && s.File == "" {
			s.File = file + ".sol" // forge names it there
		}
		for _, c := range s.Cases {
			test := c.Name
			if c.Classname != "" {
				test = c.Classname + "::" + c.Name
			}
			tc := TestCase{Name: test, Status: "pass", File: firstNonEmpty(c.File, s.File)}
			msg, body := "", ""
			switch {
			case c.Failure != nil:
				tc.Status, msg, body = "fail", c.Failure.Message, c.Failure.Body
			case c.Error != nil:
				tc.Status, msg, body = "fail", c.Error.Message, c.Error.Body
			case c.Skipped != nil:
				tc.Status = "skip"
			}
			p.Tests = append(p.Tests, tc)
			if tc.Status == "fail" {
				f := Failure{Job: in.Job, Check: "test", Test: test, File: in.rel(tc.File), Line: c.Line, Message: firstLine(firstNonEmpty(msg, body, "failed")), Next: "probaci run --only-failed"}
				file := tc.File
				if file == "" && strings.Contains(c.Classname, "/") {
					file = c.Classname // Deno names the file there
				}
				if f.Line == 0 || f.File == "" && file != "" {
					if m := junitPlace(file, body); m != nil {
						f.File = in.rel(m[1])
						f.Line, _ = strconv.Atoi(m[2])
					}
				}
				f.Log = head(strings.TrimSpace(body), 4)
				p.Failures = append(p.Failures, f)
			}
		}
		for _, sub := range s.Suites {
			walk(sub)
		}
	}
	for _, s := range root.Suites {
		walk(s)
	}
	return p, true
}

type sarifLog struct {
	Runs []struct {
		Tool struct {
			Driver struct {
				Name string `json:"name"`
			} `json:"driver"`
		} `json:"tool"`
		Results []struct {
			RuleID  string `json:"ruleId"`
			Level   string `json:"level"`
			Message struct {
				Text string `json:"text"`
			} `json:"message"`
			Locations []struct {
				PhysicalLocation struct {
					ArtifactLocation struct {
						URI string `json:"uri"`
					} `json:"artifactLocation"`
					Region struct {
						StartLine int `json:"startLine"`
					} `json:"region"`
				} `json:"physicalLocation"`
			} `json:"locations"`
		} `json:"results"`
	} `json:"runs"`
}

func parseSARIFFile(in ParseInput, path string) ([]Failure, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var log sarifLog
	if json.Unmarshal(b, &log) != nil {
		return nil, false
	}
	var out []Failure
	for _, r := range log.Runs {
		for _, res := range r.Results {
			if res.Level == "note" || res.Level == "none" {
				continue
			}
			f := Failure{Job: in.Job, Check: in.Kind, Rule: res.RuleID, Message: firstLine(res.Message.Text)}
			if len(res.Locations) > 0 {
				l := res.Locations[0].PhysicalLocation
				f.File = in.rel(strings.TrimPrefix(l.ArtifactLocation.URI, "file://"))
				f.Line = l.Region.StartLine
			}
			out = append(out, f)
		}
	}
	return out, true
}

// ExpandReports resolves report globs relative to the job's work directory.
func ExpandReports(workDir string, patterns []string) []string {
	var out []string
	for _, p := range patterns {
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(workDir, p)
		}
		if base, name, ok := strings.Cut(filepath.ToSlash(p), "/**/"); ok {
			out = append(out, under(filepath.FromSlash(base), name)...)
			continue
		}
		m, _ := filepath.Glob(p)
		out = append(out, m...)
	}
	sort.Strings(out)
	return out
}

// under lists the files at any depth below base whose last parts match name.
func under(base, name string) []string {
	var out []string
	parts := strings.Count(name, "/") + 1
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		r, err := filepath.Rel(base, p)
		if err != nil {
			return nil
		}
		f := strings.Split(filepath.ToSlash(r), "/")
		if len(f) < parts {
			return nil
		}
		if ok, _ := path.Match(name, strings.Join(f[len(f)-parts:], "/")); ok {
			out = append(out, p)
		}
		return nil
	})
	return out
}

var windowsPath = regexp.MustCompile(`^[A-Za-z]:\\`)

// rel makes a path that a tool printed relative to the project.
func (in ParseInput) rel(file string) string {
	if windowsPath.MatchString(file) {
		file = strings.ReplaceAll(file, `\`, "/")
	}
	if strings.HasPrefix(file, "//") { // of file:///work/a.js
		file = "/" + strings.TrimLeft(file, "/")
	}
	for _, root := range in.Roots {
		root = strings.TrimRight(filepath.ToSlash(root), "/") + "/"
		if len(file) > len(root) && len(root) > 1 && strings.EqualFold(file[:len(root)], root) {
			file = file[len(root):]
			break
		}
	}
	return rel(in.Dir, file)
}

func rel(dir, file string) string {
	file = filepath.ToSlash(file)
	file = strings.TrimPrefix(file, "/work/")
	file = strings.TrimPrefix(file, "./")
	if dir == "" || dir == "." || strings.HasPrefix(file, dir+"/") || filepath.IsAbs(file) {
		return file
	}
	return dir + "/" + file
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func head(s string, n int) []string {
	if s == "" {
		return nil
	}
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[:n]
	}
	for i := range l {
		l[i] = clip(strings.TrimRight(l[i], "\r"), 200)
	}
	return l
}

func tail(s string, n int) []string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	var out []string
	for _, x := range l {
		if strings.TrimSpace(x) != "" {
			out = append(out, clip(x, 200))
		}
	}
	return out
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
