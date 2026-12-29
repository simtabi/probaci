// Package report holds the run record, the parsers that turn tool output into
// failures, and the writers for every output format.
package report

// Job statuses.
const (
	StatusPass      = "pass"
	StatusFail      = "fail"
	StatusFlaky     = "flaky" // failed once, passed on the single retry; always reported
	StatusError     = "error" // environment problem: missing tool, image, runtime
	StatusTimeout   = "timeout"
	StatusSkipped   = "skipped" // not selected (tier, --changed-only); never used to hide a failure
	StatusCancelled = "cancelled"
	StatusGuardrail = "guardrail"
)

// Failure is one actionable problem, sized for an agent's context window.
type Failure struct {
	Job     string   `json:"job"`
	Check   string   `json:"check"` // kind of check: lint, test, ...
	File    string   `json:"file,omitempty"`
	Line    int      `json:"line,omitempty"`
	Rule    string   `json:"rule,omitempty"`
	Test    string   `json:"test,omitempty"`
	Message string   `json:"message"`
	Log     []string `json:"log,omitempty"`
	Next    string   `json:"next,omitempty"`
}

// TestCase is one executed test.
type TestCase struct {
	Name   string `json:"name"`
	Status string `json:"status"` // pass | fail | skip
	File   string `json:"file,omitempty"`
}

// JobResult is one job's outcome.
type JobResult struct {
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Dir        string     `json:"dir,omitempty"`
	Status     string     `json:"status"`
	Reason     string     `json:"reason,omitempty"`
	Runner     string     `json:"runner"`
	Image      string     `json:"image,omitempty"`
	Platform   string     `json:"platform,omitempty"`
	Emulated   bool       `json:"emulated,omitempty"`
	ExitCode   int        `json:"exit_code"`
	Attempts   int        `json:"attempts"`
	DurationMS int64      `json:"duration_ms"`
	LogPath    string     `json:"log_path,omitempty"`
	OutDir     string     `json:"out_dir,omitempty"`
	Selected   string     `json:"selected,omitempty"` // under --tia and --only-failed: which tests ran, and why
	Failures   []Failure  `json:"failures,omitempty"`
	Tests      []TestCase `json:"tests,omitempty"`
	FlakyTests []string   `json:"flaky_tests,omitempty"`
	Warnings   []string   `json:"warnings,omitempty"` // worth reading; never fails the job
	Coverage   *float64   `json:"coverage,omitempty"`
}

// Violation is a guardrail finding.
type Violation struct {
	Rule     string `json:"rule"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
	Approved bool   `json:"approved,omitempty"`
}

// EgressEvent is an outbound request seen by the egress proxy.
type EgressEvent struct {
	Job     string `json:"job,omitempty"`
	Host    string `json:"host"`
	Allowed bool   `json:"allowed"`
	Paid    bool   `json:"paid"`
	Reason  string `json:"reason,omitempty"`
}

// Selection records what was asked for, so a partial run is never mistaken for a full one.
type Selection struct {
	Jobs        []string `json:"jobs,omitempty"`
	Skip        []string `json:"skip,omitempty"`
	Relaxed     []string `json:"relaxed,omitempty"` // what changed the reviewed configuration for this run
	ChangedOnly bool     `json:"changed_only,omitempty"`
	OnlyFailed  bool     `json:"only_failed,omitempty"`
	TIA         bool     `json:"tia,omitempty"` // tests a change cannot break were left out
	Staged      bool     `json:"staged_only,omitempty"`
	Committed   string   `json:"committed,omitempty"` // the system and revision tested instead of the files on disk
	Partial     bool     `json:"partial"`
	Changed     []string `json:"changed_files,omitempty"`
}

// Host describes where the run happened.
type Host struct {
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Runtime string `json:"runtime,omitempty"`
}

// Signature is an ed25519 signature over RecordHash.
type Signature struct {
	Algorithm string `json:"algorithm"`
	PublicKey string `json:"public_key"`
	Value     string `json:"value"`
}

// Record is the JSON run record: the evidence a reviewer reads.
type Record struct {
	RecordVersion int               `json:"record_version"`
	ID            string            `json:"id"`
	Tool          string            `json:"tool_version"`
	Project       string            `json:"project"`
	Root          string            `json:"root"`
	Tier          string            `json:"tier"`
	Commit        string            `json:"commit,omitempty"`
	Branch        string            `json:"branch,omitempty"`
	Dirty         bool              `json:"dirty"`
	BaseCommit    string            `json:"base_commit,omitempty"`
	ConfigHash    string            `json:"config_hash"`
	Started       string            `json:"started"`
	Finished      string            `json:"finished"`
	DurationMS    int64             `json:"duration_ms"`
	Status        string            `json:"status"`
	ExitCode      int               `json:"exit_code"`
	ExitName      string            `json:"exit_name"`
	Selection     Selection         `json:"selection"`
	Host          Host              `json:"host"`
	Images        map[string]string `json:"images,omitempty"`
	Jobs          []JobResult       `json:"jobs"`
	TestsExecuted []string          `json:"tests_executed"`
	TestCount     int               `json:"test_count"`
	Flaky         []string          `json:"flaky,omitempty"`
	Guardrails    []Violation       `json:"guardrails,omitempty"`
	Egress        []EgressEvent     `json:"egress,omitempty"`
	AISpendUSD    float64           `json:"ai_spend_usd,omitempty"`
	RecordHash    string            `json:"record_hash,omitempty"`
	Signature     *Signature        `json:"signature,omitempty"`
	Dir           string            `json:"run_dir"`
}
