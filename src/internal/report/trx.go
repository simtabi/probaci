package report

import (
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
)

// trxRun is the report that dotnet test writes with --logger trx.
type trxRun struct {
	XMLName xml.Name    `xml:"TestRun"`
	Results []trxResult `xml:"Results>UnitTestResult"`
	Tests   []struct {
		ID     string `xml:"id,attr"`
		Method struct {
			Class string `xml:"className,attr"`
		} `xml:"TestMethod"`
	} `xml:"TestDefinitions>UnitTest"`
}

type trxResult struct {
	TestID  string `xml:"testId,attr"`
	Name    string `xml:"testName,attr"`
	Outcome string `xml:"outcome,attr"`
	Message string `xml:"Output>ErrorInfo>Message"`
	Stack   string `xml:"Output>ErrorInfo>StackTrace"`
}

var trxLoc = regexp.MustCompile(`(?m) in (.+):\D+ (\d+)\s*$`)

// parseTRX reads b when it is such a report.
func parseTRX(in ParseInput, b []byte) (Parsed, bool) {
	var p Parsed
	var run trxRun
	if xml.Unmarshal(b, &run) != nil {
		return p, false
	}
	class := map[string]string{}
	for _, t := range run.Tests {
		class[t.ID] = t.Method.Class
	}
	for _, r := range run.Results {
		name := r.Name // xUnit's holds the class, those of MSTest and NUnit do not
		if c := class[r.TestID]; c != "" && !strings.HasPrefix(name, c+".") {
			name = c + "." + name
		}
		status := "fail"
		switch r.Outcome {
		case "Passed", "Warning":
			status = "pass"
		case "NotExecuted", "NotRunnable", "Inconclusive":
			status = "skip"
		}
		p.Tests = append(p.Tests, TestCase{Name: name, Status: status})
		if status != "fail" {
			continue
		}
		f := Failure{Job: in.Job, Check: "test", Test: name, Message: firstLine(firstNonEmpty(r.Message, "failed")), Next: "probaci run --only-failed"}
		if m := trxLoc.FindStringSubmatch(r.Stack); m != nil {
			f.File = in.rel(m[1])
			f.Line, _ = strconv.Atoi(m[2])
		}
		f.Log = head(strings.TrimSpace(r.Message), 4)
		p.Failures = append(p.Failures, f)
	}
	return p, true
}
