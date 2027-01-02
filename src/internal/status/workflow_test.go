package status_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/testutil"
)

type step struct {
	Name string            `yaml:"name"`
	Env  map[string]string `yaml:"env"`
	Run  string            `yaml:"run"`
}

// steps parses the generated workflow as GitHub would.
func steps(t *testing.T, context, quickTest string) []step {
	t.Helper()
	var wf struct {
		Jobs map[string]struct {
			Steps []step `yaml:"steps"`
		} `yaml:"jobs"`
	}
	text := status.Workflow(context, quickTest)
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		t.Fatalf("context %q, quick test %q: %v\n%s", context, quickTest, err, text)
	}
	return wf.Jobs["verify"].Steps
}

func namedStep(t *testing.T, list []step, prefix string) step {
	t.Helper()
	for _, s := range list {
		if strings.HasPrefix(s.Name, prefix) {
			return s
		}
	}
	t.Fatalf("no step %q", prefix)
	return step{}
}

// runStep runs a step as a GitHub Linux runner does by default: bash -e, on the
// checked-out branch, with the pull request's base as origin/main.
func runStep(t *testing.T, dir, prefix string) (string, bool) {
	t.Helper()
	cmd := exec.Command("bash", "-e", "-c", namedStep(t, steps(t, "probaci/pre-push", ""), prefix).Run)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GITHUB_BASE_REF=main", "RUNNER_TEMP="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return string(out), err == nil
}

// pullRequest is a repository whose main has files, checked out on a branch.
func pullRequest(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := testutil.Repo(t, files)
	testutil.Git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	testutil.Git(t, dir, "checkout", "-q", "-b", "change")
	return dir
}

func commit(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	testutil.Write(t, dir, files)
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "change")
}

func TestWorkflowSecretScan(t *testing.T) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	key := "AKIA" + strings.ToUpper(hex.EncodeToString(b))
	const name = "Secret scan"

	dir := pullRequest(t, map[string]string{"old.txt": "x\n", "keep.txt": "x\n"})
	commit(t, dir, map[string]string{"keep.txt": "y\n"})
	if out, ok := runStep(t, dir, name); !ok {
		t.Fatalf("a clean change must pass: %s", out)
	}
	if err := os.Remove(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal(err)
	}
	commit(t, dir, nil)
	if out, ok := runStep(t, dir, name); !ok {
		t.Fatalf("a deletion alone must pass: %s", out)
	}
	commit(t, dir, map[string]string{"my notes.txt": "k=" + key + "\n"})
	if out, ok := runStep(t, dir, name); ok || !strings.Contains(out, "my notes.txt") {
		t.Fatalf("a key in a branch that also deletes a file must fail: %s", out)
	}
	testutil.Git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	if out, ok := runStep(t, dir, name); !ok {
		t.Fatalf("an empty diff must pass: %s", out)
	}
}

func TestWorkflowAcceptsApprovedWeakenings(t *testing.T) {
	t.Parallel()
	const name = "Guardrail re-check"
	skip := "it.sk" + "ip('a')\n"
	approve := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return "approvals:\n  - path: a.test.js\n    rule: skip-marker-added\n    sha256: " + hex.EncodeToString(sum[:]) + "\n    reason: r\n    by: b\n"
	}

	dir := pullRequest(t, map[string]string{"a.test.js": "it('a')\n", "old name.js": skip + strings.Repeat("line\n", 20)})
	commit(t, dir, map[string]string{"b.js": "ok()\n"})
	testutil.Git(t, dir, "mv", "old name.js", "new name.js")
	commit(t, dir, nil)
	if out, ok := runStep(t, dir, name); !ok {
		t.Fatalf("no marker is added, and a rename adds none: %s", out)
	}
	commit(t, dir, map[string]string{"a.test.js": skip})
	if out, ok := runStep(t, dir, name); ok {
		t.Fatalf("an unapproved skip must fail: %s", out)
	}
	commit(t, dir, map[string]string{".probaci/approvals.yml": "approvals: []\n"})
	if out, ok := runStep(t, dir, name); ok {
		t.Fatalf("an approvals file that does not name this content must not help: %s", out)
	}
	commit(t, dir, map[string]string{".probaci/approvals.yml": approve(skip)})
	if out, ok := runStep(t, dir, name); !ok || !strings.Contains(out, "::warning::") {
		t.Fatalf("an approved skip must pass with a warning: %s", out)
	}
	commit(t, dir, map[string]string{"a.test.js": skip + skip})
	if out, ok := runStep(t, dir, name); ok {
		t.Fatalf("the approval covers one version of the file: %s", out)
	}
	commit(t, dir, map[string]string{".probaci/approvals.yml": approve(skip + skip), "c d.js": skip})
	if out, ok := runStep(t, dir, name); ok {
		t.Fatalf("approving one file must not cover another: %s", out)
	}
}

func TestWorkflowQuotesConfigValues(t *testing.T) {
	for _, context := range []string{"probaci/pre-push", "a: b", "it's # \"x\"", "@at", "*star", "yes"} {
		if got := namedStep(t, steps(t, context, "true"), "Local run").Env["CONTEXT"]; got != context {
			t.Errorf("status context %q came back as %q", context, got)
		}
	}
	for _, quick := range []string{"go test -short ./...", "echo a: b # not a comment", "- x", "make a\n\nif true; then\n  make b\nfi", "'quoted' start"} {
		if got := namedStep(t, steps(t, "c", quick), "Quick test").Run; strings.TrimSpace(got) != quick {
			t.Errorf("quick test %q came back as %q", quick, got)
		}
	}
}

// An attribute in the pull request makes git print "Binary files differ" for a test.
func TestWorkflowReadsFilesMarkedBinary(t *testing.T) {
	dir := pullRequest(t, map[string]string{"a.test.js": "it('a')\n"})
	commit(t, dir, map[string]string{"a.test.js": "it.sk" + "ip('a')\n", ".gitattributes": "*.test.js -diff\n"})
	if out, ok := runStep(t, dir, "Guardrail re-check"); ok {
		t.Errorf("the skip is not seen: %s", out)
	}
}

func TestAWorkflowWithoutQuickTestsClaimsNone(t *testing.T) {
	for _, s := range steps(t, "c", " ") {
		if strings.Contains(s.Name, "Quick") || strings.Contains(s.Run, "quick_test") {
			t.Errorf("%+v", s)
		}
	}
}
