package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/secrets"
)

// The guest sets $LOCAL_CI_OUT itself; the host's path means nothing there.
func TestVMJobScriptKeepsTheOutputVariable(t *testing.T) {
	f := &fakeVM{outTar: tgz(t, map[string]string{}, "./").Bytes()}
	s := vmSpec(t, "", "")
	dir := t.TempDir()
	e := &engine{cfg: &config.Config{}, rec: &report.Record{ID: "r"}, work: s.Work, runDir: dir, masker: &secrets.Masker{}}
	j := config.Job{Name: "vm-job", Kind: "test", Run: "go test -coverprofile=$LOCAL_CI_OUT/coverage.out", Timeout: "1m"}
	code, _, status, reason := e.attempt(context.Background(), VMExec{Run: f.run(), Locks: t.TempDir()}, j, nil, nil, s.VM, filepath.Join(dir, "log.txt"), s.Work, s.Out, 1)
	if code != 0 || status != report.StatusPass {
		t.Fatalf("attempt: %d %s %s", code, status, reason)
	}
	if len(f.remote) < 2 || !strings.Contains(f.remote[1], "\n"+j.Run+"\n") || strings.Contains(f.remote[1], s.Out) {
		t.Errorf("the guest was sent %q", f.remote)
	}
}
