package mcpserver_test

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/simtabi/local-ci/src/internal/mcpserver"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func connect(t *testing.T, onProgress func(*mcp.ProgressNotificationParams)) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := mcpserver.New().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	opts := &mcp.ClientOptions{}
	if onProgress != nil {
		opts.ProgressNotificationHandler = func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			onProgress(req.Params)
		}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, opts).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

type agentReport struct {
	Status   string `json:"status"`
	ExitCode int    `json:"exit_code"`
	RunID    string `json:"run_id"`
	Failures []struct {
		Job, File, Test, Message string
		Line                     int
	} `json:"failures"`
	Record string `json:"record"`
}

func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	params := &mcp.CallToolParams{Name: tool, Arguments: args}
	params.SetProgressToken("p-" + tool)
	res, err := cs.CallTool(context.Background(), params)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if res.IsError {
		b, _ := json.Marshal(res.Content)
		t.Fatalf("%s returned a tool error: %s", tool, b)
	}
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatalf("%s structured output: %v (%s)", tool, err, b)
	}
	return res
}

func TestToolsAreListedWithSchemas(t *testing.T) {
	cs := connect(t, nil)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range res.Tools {
		names[tool.Name] = true
		if tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Errorf("%s lacks typed input or output schema", tool.Name)
		}
	}
	for _, want := range []string{"detect", "run", "failures", "explain", "status", "doctor"} {
		if !names[want] {
			t.Errorf("tool %s missing", want)
		}
	}
	// The whole input of every tool, so that nothing that relaxes a check, whatever
	// it is called, can be added without changing this list.
	want := map[string]string{
		"detect": "path", "run": "changed_only committed jobs max_report_bytes only_failed path staged tier", "failures": "max_report_bytes path run_id",
		"explain": "path topic", "status": "path", "doctor": "path",
	}
	for _, tool := range res.Tools {
		b, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(b, &schema); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(slices.Sorted(maps.Keys(schema.Properties)), " "); got != want[tool.Name] {
			t.Errorf("%s takes %q, want %q", tool.Name, got, want[tool.Name])
		}
	}
}

// Drive local-ci the way an agent does: run, read failures, fix, re-run until it passes.
func TestAgentLoopOverMCP(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	testutil.Isolate(t)
	dir := testutil.CopyFixture(t, "go-app")
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "fixture")

	var progress []float64
	cs := connect(t, func(p *mcp.ProgressNotificationParams) { progress = append(progress, p.Progress) })

	var det struct {
		Ecosystems []string `json:"ecosystems"`
	}
	call(t, cs, "detect", map[string]any{"path": dir}, &det)
	if len(det.Ecosystems) != 1 || det.Ecosystems[0] != "go" {
		t.Fatalf("detect: %+v", det)
	}

	var rep agentReport
	call(t, cs, "run", map[string]any{"path": dir, "tier": "pre-push"}, &rep)
	if rep.ExitCode != 1 || len(rep.Failures) == 0 {
		t.Fatalf("first run should fail with failures: %+v", rep)
	}
	if len(progress) == 0 {
		t.Error("no progress notifications during the run")
	}

	var again agentReport
	call(t, cs, "failures", map[string]any{"path": dir}, &again)
	if again.RunID != rep.RunID || len(again.Failures) != len(rep.Failures) {
		t.Fatalf("failures must re-read the same run: %+v", again)
	}
	f := again.Failures[0]
	if f.File != "calc_test.go" || f.Line == 0 {
		t.Fatalf("agent needs a location: %+v", f)
	}

	var ex struct {
		Found bool `json:"found"`
		Entry struct {
			Never []string `json:"never"`
		} `json:"entry"`
	}
	call(t, cs, "explain", map[string]any{"path": dir, "topic": "test"}, &ex)
	if !ex.Found || len(ex.Entry.Never) == 0 {
		t.Fatalf("explain: %+v", ex)
	}

	// The fix an agent would make after reading the failure.
	testutil.Write(t, dir, map[string]string{"calc.go": "package goapp\n\n// Add returns a+b.\nfunc Add(a, b int) int { return a + b }\n"})
	var fixed agentReport
	call(t, cs, "run", map[string]any{"path": dir, "tier": "pre-push", "only_failed": true}, &fixed)
	if fixed.ExitCode != 0 || fixed.Status != "pass" {
		t.Fatalf("after the fix: %+v", fixed)
	}

	var st struct {
		LastStatus string `json:"last_status"`
		Partial    bool   `json:"last_partial"`
	}
	call(t, cs, "status", map[string]any{"path": dir}, &st)
	if st.LastStatus != "pass" || !st.Partial {
		t.Fatalf("status: %+v", st)
	}
	var doc struct {
		Checks []any `json:"checks"`
	}
	call(t, cs, "doctor", map[string]any{"path": dir}, &doc)
	if len(doc.Checks) == 0 {
		t.Fatal("doctor returned nothing")
	}
}

func TestRunCanBeCancelled(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".local-ci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: slow, kind: test, tiers: [pre-push], run: sleep 30}\n"})
	cs := connect(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "run", Arguments: map[string]any{"path": dir, "tier": "pre-push"}})
	if err == nil {
		t.Fatal("a cancelled call should return an error to the client")
	}
	// The server finishes the cancelled run and writes its record; wait for it
	// so the run is known to have stopped, and to have stopped cleanly.
	for time.Since(start) < 10*time.Second {
		if b, err := os.ReadFile(filepath.Join(dir, ".local-ci", "last")); err == nil && len(b) > 0 {
			var rec struct {
				ExitName string `json:"exit_name"`
			}
			raw, _ := os.ReadFile(filepath.Join(dir, ".local-ci", "runs", strings.TrimSpace(string(b)), "record.json"))
			_ = json.Unmarshal(raw, &rec)
			if rec.ExitName != "cancelled" {
				t.Fatalf("cancelled run recorded as %q", rec.ExitName)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("cancellation did not stop the run")
}
