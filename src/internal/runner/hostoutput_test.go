package runner_test

import (
	"bytes"
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/simtabi/local-ci/src/internal/runner"
)

// slowWriter takes its time over every chunk, as masking does on a busy machine.
type slowWriter struct {
	buf   bytes.Buffer // not embedded: io.Copy would use its ReadFrom instead of Write
	pause time.Duration
}

func (w *slowWriter) Write(p []byte) (int, error) {
	time.Sleep(w.pause)
	return w.buf.Write(p)
}

func hostRun(t *testing.T, out *slowWriter, script string) time.Duration {
	t.Helper()
	began := time.Now()
	if code, err := (runner.Host{}).Exec(context.Background(), runner.Spec{Script: script, Work: t.TempDir(), Out: t.TempDir(), Network: "open", Stdout: out}); code != 3 || err != nil {
		t.Fatalf("exit %d %v", code, err)
	}
	return time.Since(began)
}

// What a job printed used to be cut off two seconds after its process ended.
func TestSlowReadingLosesNoOutput(t *testing.T) {
	t.Parallel()
	out := &slowWriter{pause: 1500 * time.Millisecond}
	hostRun(t, out, "seq 1 20000; exit 3")
	if !bytes.HasSuffix(out.buf.Bytes(), []byte("\n20000\n")) {
		t.Errorf("the output ends with %q", out.buf.Bytes()[max(out.buf.Len()-20, 0):])
	}
}

func TestAnEscapedProcessDoesNotHoldTheJob(t *testing.T) {
	t.Parallel()
	if took := hostRun(t, &slowWriter{}, "sleep 60 & exit 3"); took > 10*time.Second {
		t.Errorf("a background process held the job for %s", took)
	}
	if _, err := exec.LookPath("perl"); err != nil {
		t.Log("perl is not installed: a process outside the job's group is not tried")
		return
	}
	for name, body := range map[string]string{"quiet": "sleep 60", "talking": "$| = 1; print \"x\" x 4096 while 1"} {
		out := &slowWriter{}
		if took := hostRun(t, out, "perl -MPOSIX=setsid -e 'fork and exit; setsid(); "+body+"'; exit 3"); took > 10*time.Second || out.buf.Len() > 8<<20 {
			t.Errorf("a %s process in its own group held the job for %s and %d bytes", name, took, out.buf.Len())
		}
	}
}

// A process that left the job's group and prints now and then used to hold the job
// past its timeout for as long as it lived.
func TestATimeoutHoldsWhateverStillPrints(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("perl"); err != nil {
		t.Log("perl is not installed: not tried")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	began := time.Now()
	script := "perl -MPOSIX=setsid -e 'fork and exit; setsid(); $| = 1; for (1..30) { print qq(x\\n); sleep 1 }'; sleep 60"
	_, err := (runner.Host{}).Exec(ctx, runner.Spec{Script: script, Work: t.TempDir(), Out: t.TempDir(), Network: "open", Stdout: &slowWriter{}})
	if took := time.Since(began); err == nil || took > 10*time.Second {
		t.Errorf("a timeout of 1s took %s: %v", took, err)
	}
}
