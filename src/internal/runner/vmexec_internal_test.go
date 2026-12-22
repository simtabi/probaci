package runner

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/vm"
)

// fakeVM stands in for prlctl and ssh: lifecycle calls succeed, the copy-in and
// job commands are recorded, and the copy-out command answers with outTar.
type fakeVM struct {
	remote []string // the remote shell commands after the first contact, in order
	stdin  string   // what the job's command was given to read
	outTar []byte
}

func (f *fakeVM) run() vm.Commander {
	return func(_ context.Context, _ string, stdin io.Reader, w io.Writer, name string, args ...string) error {
		if name != "ssh" {
			return nil // prlctl snapshot-switch/start/stop
		}
		cmd := args[len(args)-1]
		if cmd == "true" {
			return nil
		}
		f.remote = append(f.remote, cmd)
		if stdin != nil {
			b, _ := io.ReadAll(stdin)
			f.stdin = string(b)
		}
		if strings.HasPrefix(cmd, "tar -czf -") && w != nil {
			_, _ = w.Write(f.outTar)
		}
		return nil
	}
}

func vmSpec(t *testing.T, workdir, subdir string) Spec {
	t.Helper()
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, subdir), 0o755); err != nil {
		t.Fatal(err)
	}
	return Spec{
		Job: "vm-job", Work: work, Subdir: subdir, Out: t.TempDir(), Script: "make test", Stdout: &bytes.Buffer{},
		VM: &config.VM{Provider: "parallels", Name: "ubuntu-ci", Snapshot: "{abc}", OS: "linux", SSH: "ci@10.0.0.9", Workdir: workdir},
	}
}

func TestVMExecCopiesTheGuestsOutputsBack(t *testing.T) {
	f := &fakeVM{outTar: tgz(t, map[string]string{"./junit.xml": "<testsuites/>"}, "./", "./junit.xml").Bytes()}
	s := vmSpec(t, "", "pkg")
	code, err := VMExec{Run: f.run(), Locks: os.TempDir()}.Exec(context.Background(), s)
	if err != nil || code != 0 {
		t.Fatalf("exec: %d %v", code, err)
	}
	got, err := os.ReadFile(filepath.Join(s.Out, "junit.xml"))
	if err != nil || string(got) != "<testsuites/>" {
		t.Fatalf("output not copied back: %q %v", got, err)
	}
}

func TestVMExecReportsAFailedCopyBack(t *testing.T) {
	f := &fakeVM{outTar: []byte("not a gzip stream")}
	_, err := VMExec{Run: f.run(), Locks: os.TempDir()}.Exec(context.Background(), vmSpec(t, "", "pkg"))
	if err == nil || !IsEnvironment(err) || !strings.Contains(err.Error(), "copy /tmp/local-ci/out back") {
		t.Fatalf("a broken copy-back must be an environment error, got %v", err)
	}
}

func TestVMExecQuotesWorkdirAndSubdirForTheRemoteShell(t *testing.T) {
	f := &fakeVM{outTar: tgz(t, nil, "./").Bytes()}
	if _, err := (VMExec{Run: f.run(), Locks: os.TempDir()}).Exec(context.Background(), vmSpec(t, "/tmp/ci dir;x", "my pkg")); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`rm -rf '/tmp/ci dir;x' && mkdir -p '/tmp/ci dir;x/out' && tar -xzf - -C '/tmp/ci dir;x'`,
		`eval "$(cat)" && cd '/tmp/ci dir;x/my pkg' && export LOCAL_CI_OUT='/tmp/ci dir;x/out' CI=true && {` + "\nmake test\n} 2>&1",
		`tar -czf - -C '/tmp/ci dir;x/out' .`,
	}
	if strings.Join(f.remote, "\n") != strings.Join(want, "\n") {
		t.Fatalf("remote commands:\n%s\nwant\n%s", strings.Join(f.remote, "\n"), strings.Join(want, "\n"))
	}
}

func TestVMExecKeepsATildeWorkdirInTheGuestsHome(t *testing.T) {
	f := &fakeVM{outTar: tgz(t, nil, "./").Bytes()}
	if _, err := (VMExec{Run: f.run(), Locks: os.TempDir()}).Exec(context.Background(), vmSpec(t, "~/ci", "")); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.remote[0], `rm -rf "$HOME"/'ci' && mkdir -p "$HOME"/'ci/out'`) || !strings.HasPrefix(f.remote[1], `eval "$(cat)" && cd "$HOME"/'ci' && export LOCAL_CI_OUT="$HOME"/'ci/out'`) {
		t.Fatalf("remote commands: %q", f.remote)
	}
}
