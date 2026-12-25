package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/fleet"
)

func TestTheRunnerAndTheClockAreJudged(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	days := func(n int) time.Time { return now.AddDate(0, 0, n) }
	for what, c := range map[string]struct {
		u    fleet.Upstream
		err  error
		want []string // the status of each check
	}{
		"newest":     {fleet.Upstream{Clock: now}, nil, []string{"ok", "ok"}},
		"behind":     {fleet.Upstream{Clock: now, Deadline: days(30)}, nil, []string{"ok", "ok"}},
		"soon":       {fleet.Upstream{Clock: now, Deadline: days(3)}, nil, []string{"ok", "warn"}},
		"refused":    {fleet.Upstream{Clock: now, Deadline: days(-1)}, nil, []string{"ok", "fail"}},
		"changed":    {fleet.Upstream{Clock: now, Wrong: []string{"x"}}, nil, []string{"ok", "fail"}},
		"own image":  {fleet.Upstream{Clock: now, Deadline: days(-1)}, nil, []string{"ok", "ok"}},
		"no clock":   {fleet.Upstream{}, nil, []string{"ok", "ok"}},
		"a bit off":  {fleet.Upstream{Clock: now.Add(2 * time.Minute)}, nil, []string{"warn", "ok"}},
		"far off":    {fleet.Upstream{Clock: now.Add(-time.Hour)}, nil, []string{"fail", "ok"}},
		"no network": {fleet.Upstream{}, errors.New("away"), []string{"warn"}},
	} {
		got := upstreamChecks(c.u, c.err, now, what != "own image")
		if len(got) != len(c.want) {
			t.Errorf("%s: %+v", what, got)
			continue
		}
		for i, one := range got {
			if one.Status != c.want[i] || (one.Status != "ok") != (one.Fix != "") {
				t.Errorf("%s: %+v, want %s", what, one, c.want[i])
			}
		}
	}
	if spaceCheck(50<<30).Status != "ok" || spaceCheck(3<<30).Status != "warn" {
		t.Error("the space is not judged")
	}
}
