package probaci

import (
	"testing"
	"time"
)

func TestRunningJobsGetTheTimeThatWasAskedFor(t *testing.T) {
	ctx, stop := RunnerOptions{}.hurry()
	defer stop()
	if until, ok := ctx.Deadline(); ok || ctx.Err() != nil {
		t.Errorf("without a limit it ends at %v, %v", until, ctx.Err())
	}
	ctx, stop = RunnerOptions{Wait: time.Hour}.hurry()
	defer stop()
	if until, ok := ctx.Deadline(); !ok || time.Until(until) < 59*time.Minute || time.Until(until) > time.Hour {
		t.Errorf("an hour ends at %v", until)
	}
}
