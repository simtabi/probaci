package detect_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func sastCheck(t *testing.T, dir string) detect.Check {
	t.Helper()
	res, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Packages {
		for _, c := range p.Checks {
			if c.Name == "sast" {
				return c
			}
		}
	}
	t.Fatal("no sast check")
	return detect.Check{}
}

// The job looked for its report in the project while the command wrote it to
// $LOCAL_CI_OUT, and left git to list the files of a folder git ignores.
func TestSASTReadsTheReportItWritesAndDoesNotAskGit(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".semgrep.yml": "rules: []\n", "a.py": "x = 1\n"})
	c := sastCheck(t, dir)
	m := regexp.MustCompile(`--sarif-output "([^"]+)"`).FindStringSubmatch(c.Run)
	if m == nil || m[1] != c.SARIF {
		t.Errorf("writes %v, reads %q", m, c.SARIF)
	}
	if !strings.Contains(c.Run, " --no-git-ignore ") {
		t.Errorf("a snapshot is in an ignored folder: %s", c.Run)
	}
}

// With Semgrep installed, the command runs the way a run does: in a folder that
// git ignores.
func TestSASTFindsWhatTheRulesForbid(t *testing.T) {
	if _, err := exec.LookPath("semgrep"); err != nil {
		t.Log("semgrep is not installed; only the command's text is tested")
		return
	}
	repo := t.TempDir()
	testutil.Write(t, repo, map[string]string{".gitignore": "/runs/\n"})
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	work := filepath.Join(repo, "runs", "work")
	testutil.Write(t, work, map[string]string{
		".semgrep.yml": "rules:\n  - id: no-eval\n    pattern: eval(...)\n    message: no eval\n    languages: [python]\n    severity: ERROR\n",
		"a.py":         "def f(x):\n    return eval(x)\n",
	})
	c := sastCheck(t, work)
	out := t.TempDir()
	cmd := exec.Command("sh", "-c", c.Run)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "LOCAL_CI_OUT="+out, "HOME="+t.TempDir())
	log, err := cmd.CombinedOutput()
	b, readErr := os.ReadFile(strings.ReplaceAll(c.SARIF, "$LOCAL_CI_OUT", out))
	if err == nil || readErr != nil || !strings.Contains(string(b), `"ruleId":"`) {
		t.Errorf("run %v, report %v: %s", err, readErr, log)
	}
}
