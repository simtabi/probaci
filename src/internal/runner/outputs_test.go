package runner_test

import (
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func randomValue(t *testing.T, format string) string {
	t.Helper()
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(format, "#", hex.EncodeToString(b))
}

// A job can put its secret into a test name, a file name or a failure message,
// raw or XML-escaped, and it can do so before it times out. No file the run
// leaves behind may hold it.
func TestSecretsInTestReportsAreMaskedEverywhere(t *testing.T) {
	testutil.Isolate(t)
	secret := randomValue(t, "a&b<#")
	lines := randomValue(t, "first-#") + "\n" + randomValue(t, "second-#")
	t.Setenv("REPORT_SECRET", secret)
	t.Setenv("LINES_SECRET", lines)
	escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(secret)
	jsonEscaped := strings.NewReplacer("&", `\u0026`, "<", `\u003c`).Replace(secret)
	dir := testutil.Repo(t, map[string]string{
		".gitignore": ".local-ci/runs/\n",
		"write.sh": `esc=$(printf '%s' "$S" | sed 's/&/\&amp;/g; s/</\&lt;/g')
printf '<testsuites><testsuite name="s"><testcase classname="c" name="T[%s]" file="%s.go"><failure message="got %s">%s</failure></testcase></testsuite></testsuites>' "$esc" "$esc" "$esc" "$esc" > "$LOCAL_CI_OUT/junit.xml"
printf '%s' "$S" > "$LOCAL_CI_OUT/raw.txt"
printf '%s\n' "$L"
`,
		config.FileName: `version: 1
project: demo
runner: {isolation: host}
secrets:
  S: {from: env, ref: REPORT_SECRET}
  L: {from: env, ref: LINES_SECRET}
jobs:
  - {name: fails, kind: test, tiers: [pre-commit], secrets: [S, L], junit: $LOCAL_CI_OUT/junit.xml, run: 'sh write.sh; exit 1'}
  - {name: hangs, kind: test, tiers: [pre-commit], secrets: [S, L], junit: $LOCAL_CI_OUT/junit.xml, timeout: 2s, run: 'sh write.sh; sleep 30'}
`,
	})
	res := run(t, dir, "pre-commit", nil)
	if job(res.Record, "fails").Status != report.StatusFail || job(res.Record, "hangs").Status != report.StatusTimeout {
		t.Fatalf("jobs: %+v", res.Record.Jobs)
	}
	if len(job(res.Record, "fails").Tests) != 1 {
		t.Fatalf("the report was not read: %+v", job(res.Record, "fails"))
	}
	files := 0
	err := filepath.WalkDir(res.Record.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(p)
		for _, s := range append([]string{secret, escaped, jsonEscaped}, strings.Split(lines, "\n")...) {
			if strings.Contains(string(b), s) {
				t.Errorf("a secret is in %s", strings.TrimPrefix(p, res.Record.Dir))
				break
			}
		}
		return err
	})
	if err != nil || files < 9 {
		t.Fatalf("looked at %d files, %v", files, err)
	}
}

// The runner reads report files on the host. A report path that is a link out of
// the run, or a pipe, must not be followed or waited for.
func TestReportLinksAndPipesAreNotFollowed(t *testing.T) {
	testutil.Isolate(t)
	outside := filepath.Join(t.TempDir(), "outside.xml")
	content := `<testsuites><testsuite name="s"><testcase classname="c" name="Outside"/></testsuite></testsuites>`
	if err := os.WriteFile(outside, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := testutil.Repo(t, map[string]string{
		".gitignore": ".local-ci/runs/\n",
		config.FileName: `version: 1
project: demo
runner: {isolation: host}
jobs:
  - {name: link, kind: test, tiers: [pre-commit], junit: $LOCAL_CI_OUT/junit.xml, run: 'ln -s "` + outside + `" "$LOCAL_CI_OUT/junit.xml"'}
  - {name: pipe, kind: test, tiers: [pre-commit], junit: $LOCAL_CI_OUT/junit.xml, run: 'mkfifo "$LOCAL_CI_OUT/junit.xml"'}
`,
	})
	res := run(t, dir, "pre-commit", nil)
	if n := len(job(res.Record, "link").Tests); n != 0 {
		t.Errorf("read %d tests from outside the run", n)
	}
	if b, _ := os.ReadFile(outside); string(b) != content {
		t.Error("the file outside the run was changed")
	}
}

// The output directory reaches a job as a variable, never as text pasted into
// its script: a project path may hold spaces and shell characters.
func TestOutputsSurviveAnyProjectPath(t *testing.T) {
	testutil.Isolate(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "my app$(touch INJECTED)")
	if err := os.WriteFile(filepath.Join(parent, "my"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{
		config.FileName: "version: 1\nproject: demo\nrunner: {isolation: host}\njobs:\n  - {name: out, kind: lint, tiers: [pre-commit], run: 'echo x > $LOCAL_CI_OUT/c.out; ls'}\n",
	})
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "base")
	res := run(t, dir, "pre-commit", nil)
	j := job(res.Record, "out")
	if b, err := os.ReadFile(filepath.Join(j.OutDir, "c.out")); err != nil || string(b) != "x\n" {
		t.Errorf("output: %q %v (job %s %s)", b, err, j.Status, j.Reason)
	}
	if b, _ := os.ReadFile(filepath.Join(parent, "my")); string(b) != "mine" {
		t.Errorf("a file beside the project now holds %q", b)
	}
	if log, _ := os.ReadFile(j.LogPath); strings.Contains(string(log), "INJECTED") {
		t.Error("the project path ran as shell")
	}
}
