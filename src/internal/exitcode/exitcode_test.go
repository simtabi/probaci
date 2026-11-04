package exitcode_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/simtabi/local-ci/src/internal/exitcode"
)

// The numbers are public API; this pins them.
func TestCodesAreStable(t *testing.T) {
	want := map[exitcode.Code]int{exitcode.Pass: 0, exitcode.CheckFailed: 1, exitcode.Usage: 2, exitcode.ConfigError: 3, exitcode.Environment: 4, exitcode.Guardrail: 5, exitcode.Timeout: 6, exitcode.Cancelled: 7, exitcode.Internal: 70}
	if len(exitcode.All()) != len(want) {
		t.Fatal("a code was added without pinning it here")
	}
	for c, n := range want {
		if int(c) != n || c.Name() == "" || c.Describe() == "unknown" {
			t.Errorf("%v", c)
		}
	}
	if exitcode.Worst(exitcode.CheckFailed, exitcode.Guardrail, exitcode.Timeout) != exitcode.Guardrail {
		t.Fatal("guardrail must outrank everything")
	}
	if exitcode.Worst() != exitcode.Pass {
		t.Fatal("no codes is a pass")
	}
	err := fmt.Errorf("wrapped: %w", exitcode.New(exitcode.ConfigError, "x"))
	if exitcode.Of(err) != exitcode.ConfigError || exitcode.Of(errors.New("plain")) != exitcode.Internal || exitcode.Of(nil) != exitcode.Pass {
		t.Fatal("Of")
	}
}
