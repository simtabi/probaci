package runner_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/secrets"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestEventsArriveInOrderMaskedAndClean(t *testing.T) {
	testutil.Isolate(t)
	secret := randomHex(t)
	t.Setenv("PLANTED", secret)
	// The second line hides the secret behind an escape sequence in its middle.
	dir := testutil.Repo(t, map[string]string{config.FileName: `version: 1
runner: {isolation: host, parallel: 3}
guardrails: {base_branch: main}
secrets: {PLANTED: {from: env}}
jobs:
  - {name: one, kind: custom, tiers: [pre-push], secrets: [PLANTED], run: 'echo "key $PLANTED"; printf "%s\033[0m%s\n" "$(echo $PLANTED | cut -c1-9)" "$(echo $PLANTED | cut -c10-)"; printf "\033]0;title\007last, no newline"'}
  - {name: two, kind: custom, tiers: [pre-push], run: 'for i in 1 2 3 4 5; do echo "two $i"; done; exit 1'}
  - {name: three, kind: custom, tiers: [pre-push], run: 'echo three'}
`})
	cfg, err := config.Load(dir + "/" + config.FileName)
	if err != nil {
		t.Fatal(err)
	}
	var got []runner.Event // no lock: events must not overlap, and -race says so
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-push"}, Events: func(ev runner.Event) { got = append(got, ev) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].Type != runner.EventPlan || got[0].Total != len(got[0].Jobs) || len(got[0].Jobs) != len(res.Record.Jobs) {
		t.Fatalf("the first event is not the plan: %+v", got)
	}
	state, text, finished := map[string]string{}, map[string][]string{}, 0
	for i, ev := range got {
		b, err := json.Marshal(ev)
		if err != nil || strings.Contains(string(b), "\n") || strings.Contains(string(b), secret) {
			t.Errorf("event %d is not one clean line: %s %v", i, b, err)
		}
		if ev.RunID != res.Record.ID || ev.Time.IsZero() || ev.Time.Before(got[max(i-1, 0)].Time) {
			t.Errorf("event %d: %+v", i, ev)
		}
		switch ev.Type {
		case runner.EventStart:
			if state[ev.Job] != "" {
				t.Errorf("%s started in state %q", ev.Job, state[ev.Job])
			}
			state[ev.Job] = "started"
		case runner.EventLine:
			if state[ev.Job] != "started" {
				t.Errorf("a line of %s in state %q", ev.Job, state[ev.Job])
			}
			text[ev.Job] = append(text[ev.Job], ev.Text)
		case runner.EventFinish:
			finished++
			if state[ev.Job] != "started" || ev.Done != finished || ev.Total != got[0].Total || ev.Status != job(res.Record, ev.Job).Status || ev.ExitCode != job(res.Record, ev.Job).ExitCode || ev.DurationMS != job(res.Record, ev.Job).DurationMS {
				t.Errorf("finish %+v in state %q", ev, state[ev.Job])
			}
			state[ev.Job] = "finished"
		}
	}
	if finished != got[0].Total {
		t.Errorf("%d of %d jobs finished", finished, got[0].Total)
	}
	if want := []string{"key " + secrets.Mask, secrets.Mask, "last, no newline"}; !slices.Equal(text["one"], want) {
		t.Errorf("one printed %q, want %q", text["one"], want)
	}
	if want := []string{"two 1", "two 2", "two 3", "two 4", "two 5"}; !slices.Equal(text["two"], want) {
		t.Errorf("two printed %q", text["two"])
	}
}

func randomHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
