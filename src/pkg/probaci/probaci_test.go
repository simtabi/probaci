package probaci_test

import (
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
	"github.com/simtabi/probaci/src/pkg/probaci"
)

func TestRun(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n  - {name: good, kind: custom, tiers: [pre-push], run: 'true'}\n  - {name: bad, kind: custom, tiers: [pre-push], run: 'false'}\n"})
	events := 0
	rep, err := probaci.Run(t.Context(), probaci.Options{Path: dir, Events: func(probaci.Event) { events++ }})
	if err != nil || rep.ExitCode != 1 || len(rep.Failures) != 1 || rep.Failures[0].Job != "bad" || events == 0 {
		t.Fatalf("%+v, %d events, %v", rep, events, err)
	}
	if rep, err := probaci.Run(t.Context(), probaci.Options{Path: dir, Skip: []string{"bad"}}); err != nil || rep.ExitCode != 0 {
		t.Errorf("%+v %v", rep, err)
	}
	if _, err := probaci.Run(t.Context(), probaci.Options{Path: dir, Tier: "never"}); probaci.ExitCode(err) != 2 {
		t.Error(err)
	}
	if _, err := probaci.Run(t.Context(), probaci.Options{Path: t.TempDir()}); probaci.ExitCode(err) != 3 {
		t.Error(err)
	}
}
