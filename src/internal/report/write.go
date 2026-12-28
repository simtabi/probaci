package report

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// DefaultMaxBytes caps the compact agent report. Roughly 1,000 tokens.
const DefaultMaxBytes = 4000

// AgentReport is the compact failure report. Its JSON shape is public API
// (docs/schema/agent-report.schema.json).
type AgentReport struct {
	Status     string      `json:"status"`
	ExitCode   int         `json:"exit_code"`
	ExitName   string      `json:"exit_name"`
	RunID      string      `json:"run_id"`
	Tier       string      `json:"tier"`
	Summary    string      `json:"summary"`
	Failures   []Failure   `json:"failures"`
	Guardrails []Violation `json:"guardrails,omitempty"`
	Flaky      []string    `json:"flaky,omitempty"`
	Warnings   []string    `json:"warnings,omitempty"`
	Omitted    int         `json:"omitted_failures,omitempty"`
	OmittedG   int         `json:"omitted_guardrails,omitempty"`
	OmittedF   int         `json:"omitted_flaky,omitempty"`
	OmittedW   int         `json:"omitted_warnings,omitempty"`
	Truncated  bool        `json:"truncated,omitempty"`
	Record     string      `json:"record"`
	Logs       []string    `json:"logs,omitempty"`
	Next       []string    `json:"next,omitempty"`
}

// Compact builds the agent report and shrinks it until it fits maxBytes: first
// log excerpts go, then whole failures (counted in omitted_failures). The full
// record path is always kept so nothing is lost, only deferred.
func Compact(r *Record, maxBytes int) AgentReport {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	a := AgentReport{Status: r.Status, ExitCode: r.ExitCode, ExitName: r.ExitName, RunID: r.ID, Tier: r.Tier, Record: filepath.Join(r.Dir, "record.json"), Flaky: r.Flaky}
	var failed, passed, other, held int
	for _, j := range r.Jobs {
		for _, w := range j.Warnings {
			a.Warnings = append(a.Warnings, j.Name+": "+w)
		}
		switch j.Status {
		case StatusPass, StatusFlaky:
			passed++
		case StatusSkipped:
			if notRun(j) {
				held++
			}
		default:
			if j.Status == StatusFail || j.Status == StatusTimeout || j.Status == StatusError || j.Status == StatusGuardrail {
				failed++
			} else {
				other++
			}
			a.Failures = append(a.Failures, j.Failures...)
			if j.LogPath != "" {
				a.Logs = append(a.Logs, j.LogPath)
			}
		}
	}
	for _, v := range r.Guardrails {
		if !v.Approved {
			a.Guardrails = append(a.Guardrails, v)
		}
	}
	a.Summary = fmt.Sprintf("%d passed, %d failed of %d jobs; %d tests", passed, failed, passed+failed+other+held, r.TestCount)
	if held > 0 {
		a.Summary += fmt.Sprintf("; %d not run, because what they need did not pass", held)
	}
	if len(r.Flaky) > 0 {
		a.Summary += fmt.Sprintf("; %d flaky", len(r.Flaky))
	}
	switch {
	case r.ExitCode == 0:
		a.Next = nil
	case r.ExitName == "guardrail_violation":
		a.Next = []string{"undo the weakening listed under guardrails, or ask a human to approve it (probaci explain guardrails)", "probaci run --tier " + r.Tier}
	case r.ExitName == "environment":
		a.Next = []string{"probaci doctor"}
	default:
		a.Next = []string{"fix the failures above", "probaci run --only-failed", "probaci explain <job>"}
	}
	fits := func() bool { b, _ := json.Marshal(a); return len(b) <= maxBytes }
	for i := len(a.Failures) - 1; i >= 0 && !fits(); i-- {
		if a.Failures[i].Log != nil {
			a.Failures[i].Log = nil
			a.Truncated = true
		}
	}
	for !fits() && len(a.Warnings) > 1 {
		a.Warnings = a.Warnings[:len(a.Warnings)-1]
		a.OmittedW++
		a.Truncated = true
	}
	for !fits() && len(a.Failures) > 1 {
		a.Failures = a.Failures[:len(a.Failures)-1]
		a.Omitted++
		a.Truncated = true
	}
	for !fits() && len(a.Flaky) > 1 {
		a.Flaky = a.Flaky[:len(a.Flaky)-1]
		a.OmittedF++
		a.Truncated = true
	}
	for !fits() && len(a.Guardrails) > 1 {
		a.Guardrails = a.Guardrails[:len(a.Guardrails)-1]
		a.OmittedG++
		a.Truncated = true
	}
	for !fits() && len(a.Logs) > 1 {
		a.Logs = a.Logs[:1]
		a.Truncated = true
	}
	if !fits() && len(a.Failures) == 1 {
		a.Failures[0].Message = clip(a.Failures[0].Message, 120)
	}
	if a.Failures == nil {
		a.Failures = []Failure{}
	}
	return a
}

// notRun reports a job that was part of the run and was held back, unlike one that was
// never selected.
func notRun(j JobResult) bool { return j.Status == StatusSkipped && len(j.Warnings) > 0 }

// Human writes a short summary for people.
func Human(w io.Writer, r *Record, paint func(code, s string) string) {
	mark := map[string]string{StatusPass: paint("32", "ok  "), StatusFlaky: paint("33", "flky"), StatusFail: paint("31", "FAIL"), StatusError: paint("35", "ERR "), StatusTimeout: paint("31", "TIME"), StatusSkipped: paint("2", "skip"), StatusCancelled: paint("2", "cncl"), StatusGuardrail: paint("31", "GUARD")}
	for _, j := range r.Jobs {
		if notRun(j) {
			fmt.Fprintf(w, "%s %-40s not run: %s\n", mark[j.Status], j.Name, j.Reason)
		}
		if j.Status == StatusSkipped {
			continue
		}
		line := fmt.Sprintf("%s %-40s %6.1fs", mark[j.Status], j.Name, float64(j.DurationMS)/1000)
		if j.Reason != "" && j.Status != StatusPass {
			line += "  " + j.Reason
		}
		fmt.Fprintln(w, line)
		if j.Selected != "" {
			fmt.Fprintf(w, "       --tia ran %s", j.Selected)
			if len(j.Tests) > 0 { // not every tool names its tests
				fmt.Fprintf(w, ": %d test(s)", len(j.Tests))
			}
			fmt.Fprintln(w)
		}
		for _, s := range j.Warnings {
			fmt.Fprintf(w, "       %s %s\n", paint("33", "warning:"), s)
		}
		for i, t := range j.FlakyTests {
			if i == 5 {
				fmt.Fprintf(w, "       ... %d more, in record.json\n", len(j.FlakyTests)-5)
				break
			}
			fmt.Fprintf(w, "       failed at first: %s\n", t)
		}
		for i, f := range j.Failures {
			if i == 5 {
				fmt.Fprintf(w, "       ... %d more (probaci failures)\n", len(j.Failures)-5)
				break
			}
			loc := f.File
			if f.Line > 0 {
				loc += ":" + strconv.Itoa(f.Line)
			}
			what := f.Message
			if f.Test != "" {
				what = f.Test + ": " + what
			}
			fmt.Fprintf(w, "       %s %s\n", loc, what)
			if f.File == "" {
				for i, l := range f.Log {
					if i == 3 {
						break
					}
					fmt.Fprintf(w, "         | %s\n", l)
				}
			}
		}
	}
	for _, v := range r.Guardrails {
		if !v.Approved {
			fmt.Fprintf(w, "%s %s %s: %s\n", mark[StatusGuardrail], v.Rule, v.File, v.Message)
		}
	}
	verdict := paint("32", "PASS")
	if r.ExitCode != 0 {
		verdict = paint("31", strings.ToUpper(r.ExitName))
	}
	fmt.Fprintf(w, "%s  tier=%s run=%s %.1fs, %d tests\n", verdict, r.Tier, r.ID, float64(r.DurationMS)/1000, r.TestCount)
	if r.ExitCode != 0 {
		fmt.Fprintf(w, "details: probaci failures   record: %s\n", filepath.Join(r.Dir, "record.json"))
	}
}

// JUnit writes one aggregate JUnit XML for the run: one testsuite per job, one
// testcase per test (or one per job when the job produced no tests).
func JUnit(path string, r *Record) error {
	type failure struct {
		Message string `xml:"message,attr"`
		Body    string `xml:",chardata"`
	}
	type tc struct {
		XMLName   xml.Name  `xml:"testcase"`
		Name      string    `xml:"name,attr"`
		Classname string    `xml:"classname,attr"`
		File      string    `xml:"file,attr,omitempty"`
		Failure   *failure  `xml:"failure,omitempty"`
		Skipped   *struct{} `xml:"skipped,omitempty"`
	}
	type ts struct {
		XMLName  xml.Name `xml:"testsuite"`
		Name     string   `xml:"name,attr"`
		Tests    int      `xml:"tests,attr"`
		Failures int      `xml:"failures,attr"`
		Time     string   `xml:"time,attr"`
		Cases    []tc
	}
	type suites struct {
		XMLName xml.Name `xml:"testsuites"`
		Name    string   `xml:"name,attr"`
		Suites  []ts
	}
	out := suites{Name: "probaci " + r.Tier}
	for _, j := range r.Jobs {
		if notRun(j) {
			out.Suites = append(out.Suites, ts{Name: j.Name, Tests: 1, Time: "0.000", Cases: []tc{{Name: j.Name, Classname: j.Kind, Skipped: &struct{}{}}}})
		}
		if j.Status == StatusSkipped {
			continue
		}
		s := ts{Name: j.Name, Time: fmt.Sprintf("%.3f", float64(j.DurationMS)/1000)}
		if len(j.Tests) > 0 {
			fails := map[string]Failure{}
			for _, f := range j.Failures {
				if f.Test != "" {
					fails[f.Test] = f
				}
			}
			for _, t := range j.Tests {
				c := tc{Name: t.Name, Classname: j.Name, File: t.File}
				switch t.Status {
				case "fail":
					f := fails[t.Name]
					c.Failure = &failure{Message: f.Message, Body: strings.Join(f.Log, "\n")}
					s.Failures++
				case "skip":
					c.Skipped = &struct{}{}
				}
				s.Cases = append(s.Cases, c)
			}
		} else {
			c := tc{Name: j.Name, Classname: j.Kind}
			if j.Status != StatusPass && j.Status != StatusFlaky {
				var lines []string
				for _, f := range j.Failures {
					lines = append(lines, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Message))
				}
				c.Failure = &failure{Message: j.Status + ": " + j.Reason, Body: strings.Join(lines, "\n")}
				s.Failures++
			}
			s.Cases = append(s.Cases, c)
		}
		s.Tests = len(s.Cases)
		out.Suites = append(out.Suites, s)
	}
	b, err := xml.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append([]byte(xml.Header), b...), 0o644)
}

// SARIF writes every file-located failure as a SARIF 2.1.0 result, so editors and
// code-scanning tools can show them inline.
func SARIF(path string, r *Record, toolVersion string) error {
	type region struct {
		StartLine int `json:"startLine,omitempty"`
	}
	type loc struct {
		PhysicalLocation struct {
			ArtifactLocation struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
			Region *region `json:"region,omitempty"`
		} `json:"physicalLocation"`
	}
	type result struct {
		RuleID  string `json:"ruleId"`
		Level   string `json:"level"`
		Message struct {
			Text string `json:"text"`
		} `json:"message"`
		Locations []loc `json:"locations,omitempty"`
	}
	var results []result
	for _, j := range r.Jobs {
		for _, f := range j.Failures {
			if f.File == "" {
				continue
			}
			res := result{RuleID: firstNonEmpty(f.Rule, j.Kind+"/"+j.Name), Level: "error"}
			res.Message.Text = firstNonEmpty(f.Test+" "+f.Message, f.Message)
			var l loc
			l.PhysicalLocation.ArtifactLocation.URI = f.File
			if f.Line > 0 {
				l.PhysicalLocation.Region = &region{StartLine: f.Line}
			}
			res.Locations = []loc{l}
			results = append(results, res)
		}
	}
	for _, v := range r.Guardrails {
		if v.Approved || v.File == "" {
			continue
		}
		res := result{RuleID: "guardrail/" + v.Rule, Level: "error"}
		res.Message.Text = v.Message
		var l loc
		l.PhysicalLocation.ArtifactLocation.URI = v.File
		if v.Line > 0 {
			l.PhysicalLocation.Region = &region{StartLine: v.Line}
		}
		res.Locations = []loc{l}
		results = append(results, res)
	}
	if results == nil {
		results = []result{}
	}
	doc := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []any{map[string]any{
			"tool":    map[string]any{"driver": map[string]any{"name": "probaci", "version": toolVersion, "informationUri": "https://github.com/simtabi/probaci"}},
			"results": results,
		}},
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return os.WriteFile(path, b, 0o644)
}

// ---------- coverage ----------

// Coverage returns the percentage of covered statements/lines in a report.
func Coverage(path, format string) (float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	switch format {
	case "go", "":
		return goCoverage(f)
	case "lcov":
		return lcovCoverage(f)
	case "cobertura":
		b, _ := io.ReadAll(f)
		var c struct {
			LineRate string `xml:"line-rate,attr"`
		}
		if err := xml.Unmarshal(b, &c); err != nil {
			return 0, err
		}
		v, err := strconv.ParseFloat(c.LineRate, 64)
		return v * 100, err
	}
	return 0, fmt.Errorf("unknown coverage format %q", format)
}

func goCoverage(r io.Reader) (float64, error) {
	// mode: set|count|atomic, then "file:start,end numStmt count".
	type block struct{ stmts, hit int }
	blocks := map[string]block{}
	sc := bufio.NewScanner(r)
	first := true
	for sc.Scan() {
		line := sc.Text()
		if first {
			first = false
			if !strings.HasPrefix(line, "mode:") {
				return 0, errors.New("not a Go coverage profile")
			}
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		n, _ := strconv.Atoi(f[1])
		c, _ := strconv.Atoi(f[2])
		b := blocks[f[0]]
		b.stmts = n
		if c > 0 {
			b.hit = n
		}
		blocks[f[0]] = b
	}
	var total, hit int
	for _, b := range blocks {
		total += b.stmts
		hit += b.hit
	}
	if total == 0 {
		return 0, nil
	}
	return float64(hit) * 100 / float64(total), nil
}

func lcovCoverage(r io.Reader) (float64, error) {
	var lf, lh int
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		l := sc.Text()
		if v, ok := strings.CutPrefix(l, "LF:"); ok {
			n, _ := strconv.Atoi(v)
			lf += n
		} else if v, ok := strings.CutPrefix(l, "LH:"); ok {
			n, _ := strconv.Atoi(v)
			lh += n
		}
	}
	if lf == 0 {
		return 0, nil
	}
	return float64(lh) * 100 / float64(lf), nil
}

// ---------- record hashing and signing ----------

// Finalize computes RecordHash over the record with hash and signature empty,
// and signs it when key is non-nil.
func Finalize(r *Record, key ed25519.PrivateKey) {
	r.RecordHash, r.Signature = "", nil
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	r.RecordHash = "sha256:" + hex.EncodeToString(sum[:])
	if key != nil {
		sig := ed25519.Sign(key, []byte(r.RecordHash))
		r.Signature = &Signature{Algorithm: "ed25519", PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), Value: base64.StdEncoding.EncodeToString(sig)}
	}
}

// Verify recomputes the hash and checks the signature if present.
func Verify(r Record) error {
	want, sig := r.RecordHash, r.Signature
	cp := r
	cp.RecordHash, cp.Signature = "", nil
	b, _ := json.Marshal(cp)
	sum := sha256.Sum256(b)
	if got := "sha256:" + hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("record hash mismatch: record says %s, content is %s", want, got)
	}
	if sig == nil {
		return nil
	}
	pub, err := base64.StdEncoding.DecodeString(sig.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("bad public key in signature")
	}
	s, err := base64.StdEncoding.DecodeString(sig.Value)
	if err != nil || !ed25519.Verify(pub, []byte(want), s) {
		return errors.New("signature does not verify")
	}
	return nil
}

// KeyDir is where this user's signing key lives: outside every project, so an
// agent sandbox that mounts only the project cannot read it. "" if there is none.
func KeyDir() string {
	if d := os.Getenv("PROBACI_CONFIG_DIR"); d != "" {
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "probaci")
}

func keyFile(dir string) string { return filepath.Join(dir, "signing.key") }

func readKey(dir string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(keyFile(dir))
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(raw) != ed25519.SeedSize {
		return nil, errors.New("corrupt signing key at " + keyFile(dir))
	}
	return ed25519.NewKeyFromSeed(raw), nil
}

// PublicKey is the public half of the key in dir. It never creates a key.
func PublicKey(dir string) (ed25519.PublicKey, error) {
	key, err := readKey(dir)
	if err != nil {
		return nil, err
	}
	return key.Public().(ed25519.PublicKey), nil
}

// SignedBy reports whether r carries a signature made with pub's private half.
// Call Verify as well: this compares keys, it does not check the signature.
func SignedBy(r Record, pub ed25519.PublicKey) bool {
	return r.Signature != nil && len(pub) == ed25519.PublicKeySize && r.Signature.PublicKey == base64.StdEncoding.EncodeToString(pub)
}

// SigningKey loads the key in dir, or creates it on first use.
func SigningKey(dir string) (ed25519.PrivateKey, error) {
	if dir == "" {
		return nil, errors.New("no user config directory to keep a signing key in")
	}
	key, err := readKey(dir)
	if !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	// Several first runs may start at once. Link publishes a whole file and fails if
	// one is already there, so they all end up with the same key.
	tmp, err := os.CreateTemp(dir, "signing-*.tmp") // mode 0600
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n")
	if err := errors.Join(err, tmp.Close()); err != nil {
		return nil, err
	}
	if err := os.Link(tmp.Name(), keyFile(dir)); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return readKey(dir)
}

// TestsExecuted flattens job tests to sorted "job::test" identifiers.
func TestsExecuted(jobs []JobResult) []string {
	var out []string
	for _, j := range jobs {
		for _, t := range j.Tests {
			if t.Status != "skip" {
				out = append(out, j.Name+"::"+t.Name)
			}
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// ansi matches a terminal's control sequences: colours and cursor moves, titles
// and links (ended by BEL or ESC \), and the short ones of one or two characters.
var ansi = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b[\]PX^_][^\x07\x1b\n]*(?:\x07|\x1b\\)|\x1b[ -/]*[0-~]`)

// StripANSI removes terminal escapes from tool output before parsing.
func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// Plain makes text from a repository or a server safe to print: terminal escapes
// go, and so does every control character except newline and tab.
func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, StripANSI(s))
}
