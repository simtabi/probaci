package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestRunnersFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	file := filepath.Join(os.Getenv("LOCAL_CI_CONFIG_DIR"), "runners.yml")
	secret := testutil.Hex(t, 20)
	t.Setenv("LCI_TEST_RUNNERS", secret)

	out, code := lci(t, dir, "runners", "connections", "--json")
	if code != 0 || len(oneJSON(t, out)["connections"].([]any)) != 0 {
		t.Fatalf("%d %s", code, out)
	}
	// Nothing answers there, so nothing may be kept.
	out, code = lci(t, dir, "runners", "connect", "github", "acme/widgets", "--token-from", "env:LCI_TEST_RUNNERS", "--api-url", "https://127.0.0.1:1/api/v3", "--json")
	if code != 4 || strings.Contains(out, secret) {
		t.Errorf("%d %s", code, out)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a connection that failed was kept")
	}
	if out, code = lci(t, dir, "runners", "connect", "github", "acme/widgets", "--token-from", secret, "--json"); code != 2 || strings.Contains(out, secret) {
		t.Errorf("a token on the command line: %d, shown again: %v", code, strings.Contains(out, secret))
	}

	testutil.Write(t, filepath.Dir(file), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:LCI_TEST_RUNNERS'}\n"})
	add := []string{"runners", "pool", "add", "fast", "--on", "widgets", "--max", "1", "--cpus", "1", "--labels", "linux"}
	if out, code = lci(t, dir, append(add, "--backend", "host")...); code != 2 {
		t.Errorf("jobs directly on this computer without the second flag: %d %s", code, out)
	}
	if out, code = lci(t, dir, append(add, "--backend", "container", "--dry-run")...); code != 0 {
		t.Errorf("%d %s", code, out)
	}
	if out, _ = lci(t, dir, "runners", "pools", "--json"); len(oneJSON(t, out)["pools"].([]any)) != 0 {
		t.Errorf("--dry-run kept the pool: %s", out)
	}
	if out, code = lci(t, dir, append(add, "--backend", "container")...); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if out, code = lci(t, dir, "runners", "disconnect", "widgets"); code != 2 {
		t.Errorf("a connection in use was removed: %d %s", code, out)
	}

	out, code = lci(t, dir, "runners", "snippet", "fast")
	if code != 0 || !strings.Contains(out, "runs-on: [self-hosted, linux]") {
		t.Fatalf("%d %s", code, out)
	}
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: pull_request\n" + out})
	if out, code = lci(t, dir, "runners", "check"); code != 0 {
		t.Errorf("the snippet does not pass: %d %s", code, out)
	}
	testutil.Write(t, dir, map[string]string{".github/workflows/bad.yml": "on: pull_request\njobs: {a: {runs-on: [self-hosted, linux], timeout-minutes: 5}}\n"})
	out, code = lci(t, dir, "runners", "check", "--json")
	doc := oneJSON(t, out)
	if code != 1 || doc["files"] != 2.0 || len(doc["findings"].([]any)) != 1 {
		t.Errorf("%d %s", code, out)
	}
}
