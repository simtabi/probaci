package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheRemoteWorkflowForGitLabIsOnlyPrinted(t *testing.T) {
	dir := t.TempDir()
	out, code := pbc(t, dir, "remote", "workflow", "--gitlab")
	if code != 0 || !strings.Contains(out, "\nprobaci-verify:\n") || strings.Contains(out, "runs-on") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, _ := pbc(t, dir, "remote", "workflow"); !strings.Contains(out, "runs-on") {
		t.Errorf("without the flag it is GitHub's:\n%s", out)
	}
	for _, name := range []string{".gitlab", ".gitlab-ci.yml", ".github"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s was written", name)
		}
	}
}
