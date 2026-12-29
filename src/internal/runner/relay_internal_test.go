package runner

import (
	"context"
	"io"
	"runtime"
	"strings"
	"testing"
)

// The relay's container says why it failed on its standard error.
func TestAFailedRelayKeepsWhatTheRuntimeSaid(t *testing.T) {
	if runtime.GOOS == "windows" {
		return
	}
	err := attachCLI(context.Background(), strings.NewReader(""), io.Discard, "sh", "-c", "echo first >&2; for i in 1 2 3 4 5; do echo line$i >&2; done; exit 125")
	if err == nil || !strings.Contains(err.Error(), "exit status 125: line1; line2; line3; line4; line5") {
		t.Errorf("%v", err)
	}
}
