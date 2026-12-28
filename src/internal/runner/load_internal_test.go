package runner

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
)

func TestATimeoutOnABusyComputerSaysSo(t *testing.T) {
	t.Parallel()
	j := config.Job{Name: "test", Kind: "test"}
	if f := timedOut(j, 10*time.Minute, 294.4, 12); f.Message != "timed out after 10m0s; the computer was busy, with a load of 294 for 12 processors" || !strings.HasPrefix(f.Next, "run it again") {
		t.Errorf("%+v", f)
	}
	if f := timedOut(j, 10*time.Minute, 48, 12); f.Message != "timed out after 10m0s" || !strings.HasPrefix(f.Next, "find the hang") {
		t.Errorf("%+v", f)
	}
}

func TestTheLoadOfThisComputerIsRead(t *testing.T) {
	t.Parallel()
	load := systemLoad()
	// Linux shows an idle computer as 0.
	if load < 0 || load > 100_000 || runtime.GOOS == "darwin" && load == 0 || runtime.GOOS == "windows" && load != 0 {
		t.Errorf("a load of %f", load)
	}
	t.Log(load)
}
