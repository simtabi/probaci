package report_test

import (
	"crypto/ed25519"
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/simtabi/probaci/src/internal/report"
)

func TestGenericParser(t *testing.T) {
	log := strings.Join([]string{
		"main.go:12:3: undefined: foo",
		"src/app.ts(4,10): error TS2322: Type 'string' is not assignable to type 'number'.",
		"/work/web/src/a.js:7:1: Unexpected var [Error/no-var]",
		"lib/x.py:3:1: F401 `os` imported but unused",
		"see https://example.com:443/docs for help",
	}, "\n")
	fs := report.Parse("generic", report.ParseInput{Job: "j", Kind: "lint", Dir: "web", Log: log}, true).Failures
	if len(fs) != 4 {
		t.Fatalf("want 4 failures, got %d: %+v", len(fs), fs)
	}
	if fs[0].File != "web/main.go" || fs[0].Line != 12 {
		t.Errorf("first: %+v", fs[0])
	}
	if fs[1].Rule != "TS2322" || fs[1].File != "web/src/app.ts" || fs[1].Line != 4 {
		t.Errorf("tsc: %+v", fs[1])
	}
	if fs[2].Rule != "Error/no-var" || fs[2].File != "web/src/a.js" {
		t.Errorf("eslint unix: %+v", fs[2])
	}
}

func TestFailingJobAlwaysHasAFailure(t *testing.T) {
	fs := report.Parse("generic", report.ParseInput{Job: "j", Kind: "build", Log: "boom\nsomething broke\n"}, true).Failures
	if len(fs) != 1 || len(fs[0].Log) == 0 {
		t.Fatalf("an unrecognised failure must still be reported with log context: %+v", fs)
	}
	if fs := report.Parse("generic", report.ParseInput{Log: "fine"}, false).Failures; len(fs) != 0 {
		t.Fatalf("a passing job must have no failures: %+v", fs)
	}
}

func TestGoTestParser(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "calc"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "calc", "calc_test.go"), []byte("package calc"), 0o644)
	log := strings.Join([]string{
		`{"Action":"run","Package":"example.com/m/calc","Test":"TestAdd"}`,
		`{"Action":"output","Package":"example.com/m/calc","Test":"TestAdd","Output":"    calc_test.go:9: got 4, want 3\n"}`,
		`{"Action":"fail","Package":"example.com/m/calc","Test":"TestAdd"}`,
		`{"Action":"pass","Package":"example.com/m/calc","Test":"TestSub"}`,
		`{"Action":"skip","Package":"example.com/m/calc","Test":"TestMul"}`,
		`{"Action":"fail","Package":"example.com/m/calc"}`,
	}, "\n")
	p := report.Parse("go-test", report.ParseInput{Job: "t", Kind: "test", Dir: dir, Log: log}, true)
	if len(p.Tests) != 3 {
		t.Fatalf("tests: %+v", p.Tests)
	}
	if len(p.Failures) != 1 || p.Failures[0].Line != 9 || !strings.HasSuffix(p.Failures[0].File, "calc/calc_test.go") || p.Failures[0].Message != "got 4, want 3" {
		t.Fatalf("failure: %+v", p.Failures)
	}
}

func TestTheTestsThatHangAreNamed(t *testing.T) {
	event := func(action, test string) string {
		return `{"Action":"` + action + `","Package":"example.com/m/web","Test":"` + test + `"}`
	}
	log := strings.Join([]string{
		event("run", "TestDone"), event("pass", "TestDone"), event("run", "TestWaits"), event("pause", "TestWaits"),
		event("run", "TestHangs"), event("run", "TestHangs/at_the_door"),
	}, "\n")
	p := report.Parse("go-test", report.ParseInput{Job: "t", Kind: "test", Log: log}, true)
	if len(p.Failures) != 1 || p.Failures[0].Test != "example.com/m/web/TestHangs/at_the_door" || !strings.Contains(p.Failures[0].Message, "still running") {
		t.Errorf("%+v", p.Failures)
	}
	if p := report.Parse("go-test", report.ParseInput{Log: log}, false); len(p.Failures) != 0 {
		t.Errorf("a passing job has no failures: %+v", p.Failures)
	}
}

func TestAJobThatPrintsNothingSaysSo(t *testing.T) {
	for log, want := range map[string]string{" \n": report.NothingPrinted, "went wrong\n": report.NothingRead} {
		if fs := report.Parse("generic", report.ParseInput{Log: log}, true).Failures; len(fs) != 1 || fs[0].Message != want {
			t.Errorf("%q: %+v", log, fs)
		}
	}
}

func TestTheSummaryNamesTheTestsThatFailedAtFirst(t *testing.T) {
	r := &report.Record{Jobs: []report.JobResult{{Name: "test", Status: report.StatusFlaky, FlakyTests: []string{"A", "B", "C", "D", "E", "F", "G"}}}}
	var out strings.Builder
	report.Human(&out, r, func(_, s string) string { return s })
	if s := out.String(); strings.Count(s, "failed at first: ") != 5 || !strings.Contains(s, "failed at first: E\n") || !strings.Contains(s, "2 more") {
		t.Error(s)
	}
}

func TestJUnitAndSARIFInputs(t *testing.T) {
	dir := t.TempDir()
	junit := `<?xml version="1.0"?><testsuites><testsuite name="s"><testcase classname="Math" name="adds" file="tests/MathTest.php" line="14"><failure message="Failed asserting that 4 is 3">trace</failure></testcase><testcase classname="Math" name="subs"/><testcase name="later"><skipped/></testcase></testsuite></testsuites>`
	sarif := `{"runs":[{"tool":{"driver":{"name":"x"}},"results":[{"ruleId":"R1","level":"error","message":{"text":"bad thing"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"src/a.go"},"region":{"startLine":3}}}]},{"ruleId":"N","level":"note","message":{"text":"fyi"}}]}]}`
	_ = os.WriteFile(filepath.Join(dir, "j.xml"), []byte(junit), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "r.sarif"), []byte(sarif), 0o644)
	p := report.Parse("junit", report.ParseInput{Job: "j", Kind: "test", JUnit: []string{filepath.Join(dir, "j.xml")}, SARIF: []string{filepath.Join(dir, "r.sarif")}}, true)
	if len(p.Tests) != 3 || len(p.Failures) != 2 {
		t.Fatalf("got %+v", p)
	}
	if f := p.Failures[0]; f.Test != "Math::adds" || f.Line != 14 || f.File != "tests/MathTest.php" {
		t.Errorf("junit failure: %+v", f)
	}
	if f := p.Failures[1]; f.Rule != "R1" || f.Line != 3 {
		t.Errorf("sarif failure: %+v", f)
	}
}

func bigRecord(n int) *report.Record {
	r := &report.Record{ID: "r1", Tier: "pre-push", Status: "fail", ExitCode: 1, ExitName: "check_failed", Dir: "/tmp/run"}
	j := report.JobResult{Name: "lint", Kind: "lint", Status: report.StatusFail, LogPath: "/tmp/run/jobs/lint/log.txt"}
	for i := 0; i < n; i++ {
		j.Failures = append(j.Failures, report.Failure{Job: "lint", Check: "lint", File: "src/file.go", Line: i + 1, Message: strings.Repeat("problem ", 10), Log: []string{"line one of context", "line two of context"}})
	}
	r.Jobs = []report.JobResult{j, {Name: "ok", Status: report.StatusPass}}
	return r
}

func TestCompactHonoursCap(t *testing.T) {
	t.Parallel()
	for _, limit := range []int{1500, 4000, 20000} {
		a := report.Compact(bigRecord(200), limit)
		b, _ := json.Marshal(a)
		if len(b) > limit {
			t.Fatalf("report is %d bytes, cap %d", len(b), limit)
		}
		if a.Omitted == 0 || !a.Truncated || a.Record == "" || len(a.Failures) == 0 {
			t.Fatalf("truncation must be reported and keep the record path: %+v", a)
		}
		if a.Omitted+len(a.Failures) != 200 {
			t.Fatalf("shown %d + omitted %d != 200", len(a.Failures), a.Omitted)
		}
	}
	small := report.Compact(bigRecord(2), 4000)
	if small.Truncated || len(small.Failures[0].Log) != 2 {
		t.Fatalf("a small report must not be truncated: %+v", small)
	}
}

func validate(t *testing.T, schema []byte, v any) {
	t.Helper()
	s, _ := jsonschema.UnmarshalJSON(strings.NewReader(string(schema)))
	c := jsonschema.NewCompiler()
	_ = c.AddResource("s.json", s)
	sch, err := c.Compile("s.json")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	doc, _ := jsonschema.UnmarshalJSON(strings.NewReader(string(b)))
	if err := sch.Validate(doc); err != nil {
		t.Fatalf("output does not match its published schema: %v", err)
	}
}

func TestOutputsMatchSchemas(t *testing.T) {
	r := bigRecord(3)
	r.Started, r.Finished, r.ConfigHash, r.Tool, r.RecordVersion = "2026-11-04T10:00:00Z", "2026-11-04T10:01:00Z", "sha256:"+strings.Repeat("a", 64), "dev", 1
	r.TestsExecuted = []string{}
	for i := range r.Jobs {
		r.Jobs[i].Runner = "host"
		r.Jobs[i].Attempts = 1
	}
	report.Finalize(r, nil)
	validate(t, report.RecordSchema, r)
	validate(t, report.AgentReportSchema, report.Compact(r, 4000))
}

func TestWritersAndSigning(t *testing.T) {
	dir := t.TempDir()
	r := bigRecord(2)
	r.Jobs = append(r.Jobs, report.JobResult{Name: "unit", Kind: "test", Status: report.StatusFail, Tests: []report.TestCase{{Name: "a", Status: "pass"}, {Name: "b", Status: "fail"}}, Failures: []report.Failure{{Test: "b", Message: "nope"}}})
	if err := report.JUnit(filepath.Join(dir, "j.xml"), r); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "j.xml"))
	var parsed struct {
		Suites []struct {
			Failures int `xml:"failures,attr"`
		} `xml:"testsuite"`
	}
	if err := xml.Unmarshal(b, &parsed); err != nil || len(parsed.Suites) != 3 || parsed.Suites[2].Failures != 1 {
		t.Fatalf("junit: %v %+v", err, parsed)
	}
	if err := report.SARIF(filepath.Join(dir, "r.sarif"), r, "dev"); err != nil {
		t.Fatal(err)
	}
	var s struct {
		Runs []struct {
			Results []any `json:"results"`
		} `json:"runs"`
	}
	b, _ = os.ReadFile(filepath.Join(dir, "r.sarif"))
	if json.Unmarshal(b, &s) != nil || len(s.Runs[0].Results) != 2 {
		t.Fatalf("sarif: %s", b)
	}

	key, err := report.SigningKey(filepath.Join(dir, "keys"))
	if err != nil {
		t.Fatal(err)
	}
	report.Finalize(r, key)
	if err := report.Verify(*r); err != nil {
		t.Fatal(err)
	}
	r.Jobs[0].Status = report.StatusPass // tamper
	if err := report.Verify(*r); err == nil {
		t.Fatal("a tampered record must fail verification")
	}
	again, _ := report.SigningKey(filepath.Join(dir, "keys"))
	if !again.Equal(key) || len(key) != ed25519.PrivateKeySize {
		t.Fatal("signing key must persist")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "keys", "signing.key")); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", fi.Mode().Perm())
	}
}

func TestCoverage(t *testing.T) {
	dir := t.TempDir()
	goProf := "mode: set\na.go:1.1,2.2 3 1\na.go:3.1,4.2 1 0\n"
	lcov := "SF:a.js\nLF:10\nLH:7\nend_of_record\n"
	cob := `<coverage line-rate="0.55"></coverage>`
	for name, body := range map[string]string{"c.out": goProf, "l.info": lcov, "c.xml": cob} {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	for file, want := range map[string]float64{"c.out": 75, "l.info": 70, "c.xml": 55} {
		format := map[string]string{"c.out": "go", "l.info": "lcov", "c.xml": "cobertura"}[file]
		got, err := report.Coverage(filepath.Join(dir, file), format)
		if err != nil || got < want-0.01 || got > want+0.01 {
			t.Errorf("%s: got %v %v, want %v", file, got, err, want)
		}
	}
}
