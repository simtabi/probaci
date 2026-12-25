package runner

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
)

// The guest sets $PROBACI_OUT itself; the host's path means nothing there.
func TestVMJobScriptKeepsTheOutputVariable(t *testing.T) {
	f := &fakeVM{outTar: tgz(t, map[string]string{}, "./").Bytes()}
	s := vmSpec(t, "", "")
	dir := t.TempDir()
	e := &engine{cfg: &config.Config{}, rec: &report.Record{ID: "r"}, work: s.Work, runDir: dir, masker: &secrets.Masker{}}
	j := config.Job{Name: "vm-job", Kind: "test", Run: "go test -coverprofile=$PROBACI_OUT/coverage.out", Timeout: "1m"}
	code, _, status, reason := e.attempt(context.Background(), VMExec{Run: f.run(), Locks: t.TempDir()}, j, nil, nil, s.VM, filepath.Join(dir, "log.txt"), s.Work, s.Out, 1)
	if code != 0 || status != report.StatusPass {
		t.Fatalf("attempt: %d %s %s", code, status, reason)
	}
	if len(f.remote) < 2 || !strings.Contains(f.remote[1], "\n"+j.Run+"\n") || strings.Contains(f.remote[1], s.Out) {
		t.Errorf("the guest was sent %q", f.remote)
	}
}

// A member of a workspace installs from the root, and its job still runs in its own folder.
func TestAVMJobStaysInItsFolderAfterTheInstall(t *testing.T) {
	f := &fakeVM{outTar: tgz(t, map[string]string{}, "./").Bytes()}
	s := vmSpec(t, "", "packages/a")
	dir := t.TempDir()
	e := &engine{cfg: &config.Config{}, rec: &report.Record{ID: "r"}, work: s.Work, runDir: dir, masker: &secrets.Masker{}}
	j := config.Job{Name: "vm-job", Kind: "test", Dir: "packages/a", Install: "cd ../.. && true", Run: "pwd", Timeout: "1m"}
	if code, _, status, reason := e.attempt(context.Background(), VMExec{Run: f.run(), Locks: t.TempDir()}, j, nil, nil, s.VM, filepath.Join(dir, "log.txt"), s.Work, s.Out, 1); code != 0 {
		t.Fatalf("attempt: %d %s %s", code, status, reason)
	}
	_, script, _ := strings.Cut(f.remote[1], "&& {\n")
	script, _, _ = strings.Cut(script, "\n} 2>&1")
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = filepath.Join(s.Work, "packages", "a")
	if out, err := cmd.Output(); err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "/packages/a") {
		t.Errorf("it ran in %q (%v): %s", out, err, script)
	}
}
