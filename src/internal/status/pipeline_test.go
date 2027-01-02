package status_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/testutil"
)

type gitLabJob struct {
	Variables map[string]string `yaml:"variables"`
	Before    []string          `yaml:"before_script"`
	Script    []string          `yaml:"script"`
}

// gitLabJobs parses the file as GitLab would.
func gitLabJobs(t *testing.T, context, quickTest string) map[string]gitLabJob {
	t.Helper()
	var out map[string]gitLabJob
	text := status.Pipeline(context, quickTest)
	if err := yaml.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("context %q, quick test %q: %v\n%s", context, quickTest, err, text)
	}
	return out
}

// runGitLab runs one part of the job's script as GitLab's runner does, with bash.
func runGitLab(t *testing.T, dir string, part int, env ...string) (string, bool) {
	t.Helper()
	cmd := exec.Command("bash", "-c", "set -eo pipefail\n"+gitLabJobs(t, "probaci/pre-push", "")["probaci-verify"].Script[part])
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "CI_MERGE_REQUEST_TARGET_BRANCH_NAME=main", "CI_DEFAULT_BRANCH=main", "CONTEXT=probaci/pre-push"), env...)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return string(out), err == nil
}

func TestTheGitLabFileWantsAPostedStatusForThisCommit(t *testing.T) {
	testutil.RequireListen(t)
	token, sha := randomHex(t), strings.Repeat("ab", 20)
	var answer atomic.Value
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != token || r.URL.Path != "/api/v4/projects/7/repository/commits/"+sha+"/statuses" || r.URL.Query().Get("name") != "probaci/pre-push" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, answer.Load())
	}))
	defer api.Close()
	posted := func(id int, state string) string {
		return fmt.Sprintf(`{"id":%d,"name":"probaci/pre-push","status":%q,"description":"pre-push pass"}`, id, state)
	}
	env := []string{"NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1", "CI_API_V4_URL=" + api.URL + "/api/v4", "CI_PROJECT_ID=7", "CI_COMMIT_SHA=" + sha, "CI_MERGE_REQUEST_SOURCE_BRANCH_SHA="}
	with := append(env, "PROBACI_READ_TOKEN="+token)
	for _, c := range []struct {
		name, answer string
		ok           bool
	}{
		{"posted", "[" + posted(1, "success") + "]", true},
		{"none", "[]", false},
		{"failed", "[" + posted(1, "failed") + "]", false},
		{"failed after it passed", "[" + posted(5, "failed") + "," + posted(4, "success") + "]", false},
		{"another name", `[{"id":1,"name":"probaci/pre-commit","status":"success","description":"x"}]`, false},
		{"a job of the pipeline with that name", `[{"id":1,"name":"probaci/pre-push","status":"success","description":null}]`, false},
		{"such a job after a failure", "[" + posted(1, "failed") + `,{"id":2,"name":"probaci/pre-push","status":"success","description":null}]`, false},
		{"not JSON", "<html>", false},
	} {
		answer.Store(c.answer)
		if out, ok := runGitLab(t, t.TempDir(), 0, with...); ok != c.ok || strings.Contains(out, token) {
			t.Errorf("%s: %v\n%s", c.name, ok, out)
		}
	}
	answer.Store("[" + posted(1, "success") + "]")
	if out, ok := runGitLab(t, t.TempDir(), 0, append(env, "PROBACI_READ_TOKEN=")...); ok || !strings.Contains(out, "PROBACI_READ_TOKEN is not set") {
		t.Errorf("without a token: %s", out)
	}
	if out, ok := runGitLab(t, t.TempDir(), 0, append(env, "PROBACI_READ_TOKEN="+randomHex(t))...); ok || !strings.Contains(out, "cannot be read") {
		t.Errorf("with another token: %s", out)
	}
	// A pipeline for the merged result has a commit of its own; the status is on the branch's.
	merged := append(with, "CI_COMMIT_SHA="+strings.Repeat("cd", 20), "CI_MERGE_REQUEST_SOURCE_BRANCH_SHA="+sha)
	if out, ok := runGitLab(t, t.TempDir(), 0, merged...); !ok {
		t.Errorf("a merged result: %s", out)
	}
}

func TestTheGitLabFileRepeatsTheCheapChecks(t *testing.T) {
	t.Parallel()
	const secret, markers = 1, 2
	key := "AKIA" + strings.ToUpper(randomHex(t)[:16])
	skip := "it.sk" + "ip('a')\n"
	dir := pullRequest(t, map[string]string{"a.test.js": "it('a')\n"})
	base := testutil.Git(t, dir, "rev-parse", "HEAD")
	commit(t, dir, map[string]string{"b.js": "ok()\n"})
	for _, part := range []int{secret, markers} {
		if out, ok := runGitLab(t, dir, part); !ok {
			t.Fatalf("a clean change must pass: %s", out)
		}
	}
	commit(t, dir, map[string]string{"my notes.txt": "k=" + key + "\n", "a.test.js": skip})
	if out, ok := runGitLab(t, dir, secret); ok || !strings.Contains(out, "my notes.txt") {
		t.Errorf("a key must fail: %s", out)
	}
	if out, ok := runGitLab(t, dir, markers); ok || !strings.Contains(out, "ERROR: the diff adds a skip") {
		t.Errorf("a skip must fail: %s", out)
	}
	// In a fork the target branch can be missing.
	testutil.Git(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
	commit(t, dir, map[string]string{"c.js": "ok()\n"})
	if out, ok := runGitLab(t, dir, markers, "CI_MERGE_REQUEST_DIFF_BASE_SHA="+strings.TrimSpace(base)); ok {
		t.Errorf("a skip in a fork must fail: %s", out)
	}
	sum := sha256.Sum256([]byte(skip))
	commit(t, dir, map[string]string{".probaci/approvals.yml": "approvals:\n  - sha256: " + hex.EncodeToString(sum[:]) + "\n"})
	if out, ok := runGitLab(t, dir, markers, "CI_MERGE_REQUEST_DIFF_BASE_SHA="+strings.TrimSpace(base)); !ok || !strings.Contains(out, "WARNING: ") {
		t.Errorf("an approved skip must pass with a warning: %s", out)
	}
}

func TestTheGitLabFileQuotesConfigValues(t *testing.T) {
	for _, context := range []string{"probaci/pre-push", "a: b", "it's # \"x\"", "@at", "yes"} {
		if got := gitLabJobs(t, context, "true")["probaci-verify"].Variables["CONTEXT"]; got != context {
			t.Errorf("status context %q came back as %q", context, got)
		}
	}
	if got := gitLabJobs(t, "$CI", "")["probaci-verify"].Variables["CONTEXT"]; got != "$$CI" { // which GitLab turns into $CI
		t.Errorf("a variable in the context would be filled in: %q", got)
	}
	for _, quick := range []string{"go test -short ./...", "echo a: b # not a comment", "- x", "make a\n\nif true; then\n  make b\nfi"} {
		if got := gitLabJobs(t, "c", quick)["probaci-quick-test"].Script; len(got) != 1 || strings.TrimSpace(got[0]) != quick {
			t.Errorf("quick test %q came back as %q", quick, got)
		}
	}
	if _, has := gitLabJobs(t, "c", " ")["probaci-quick-test"]; has {
		t.Error("a job that tests nothing is in the file")
	}
}

// probaci's own check reads the file, and finds nothing for a pool to worry about.
func TestTheGitLabFileCanBeIncluded(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".gitlab-ci.yml": "include:\n  - local: .gitlab/probaci-verify.yml\n", ".gitlab/probaci-verify.yml": status.Pipeline("c", "make")})
	got, err := fleet.CheckGitLab(dir, nil)
	if err != nil || got.Files != 2 || got.Jobs != 0 || len(got.Findings) != 0 {
		t.Errorf("%+v, %v", got, err)
	}
}
