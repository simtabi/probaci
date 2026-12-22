package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestEveryAnswerWithJSONIsOneDocument(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	for _, args := range [][]string{
		{"--bogus", "--json"}, {"nope", "--json"}, {"run", "--bogus", "--json"},
		{"remote", "workflow", "--json"}, {"remote", "protection", "--json"},
		{"status", "post", "--if-configured", "--json"}, {"vm", "list", "--json"}, {"clean", "--json"},
	} {
		out, _ := lci(t, dir, args...)
		if doc := oneJSON(t, out); args[0] == "vm" && doc["vms"] == nil {
			t.Errorf("vms must be a list: %s", out)
		}
	}
	if out, _ := lci(t, dir, "remote", "workflow"); !strings.HasPrefix(out, "#") && !strings.HasPrefix(out, "name:") {
		t.Errorf("without --json it is the workflow file: %.60q", out)
	}
}

func TestSetupErrorsAreNotReportedAsBugs(t *testing.T) {
	testutil.Isolate(t)
	if out, code := lci(t, t.TempDir(), "init", "--hooks"); code != 4 {
		t.Errorf("hooks outside git: exit %d %s", code, out)
	}
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	testutil.Write(t, dir, map[string]string{".claude/settings.json": "{not json"})
	if out, code := lci(t, dir, "init", "--agent-hooks"); code != 3 {
		t.Errorf("broken agent settings: exit %d %s", code, out)
	}
}

func TestAnAgentCannotStopByBreakingTheConfig(t *testing.T) {
	testutil.Isolate(t)
	stop := func(dir string) int {
		cmd := exec.Command(bin, "hook", "claude", "stop")
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader("{}")
		_ = cmd.Run()
		return cmd.ProcessState.ExitCode()
	}
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": "version: 1\njobs: []\n"})
	path := filepath.Join(dir, ".local-ci.yml")
	if err := os.WriteFile(path, []byte("jobs: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := stop(dir); code != 2 {
		t.Errorf("a config that does not parse: exit %d", code)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if code := stop(dir); code != 2 {
		t.Errorf("a deleted config: exit %d", code)
	}
	if code := stop(testutil.Repo(t, map[string]string{"a": "1"})); code != 0 {
		t.Errorf("a project without local-ci: exit %d", code)
	}
}
