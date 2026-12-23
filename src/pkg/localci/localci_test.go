package localci_test

import (
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
	"github.com/simtabi/local-ci/src/pkg/localci"
)

func TestRun(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n  - {name: good, kind: custom, tiers: [pre-push], run: 'true'}\n  - {name: bad, kind: custom, tiers: [pre-push], run: 'false'}\n"})
	events := 0
	rep, err := localci.Run(t.Context(), localci.Options{Path: dir, Events: func(localci.Event) { events++ }})
	if err != nil || rep.ExitCode != 1 || len(rep.Failures) != 1 || rep.Failures[0].Job != "bad" || events == 0 {
		t.Fatalf("%+v, %d events, %v", rep, events, err)
	}
	if rep, err := localci.Run(t.Context(), localci.Options{Path: dir, Skip: []string{"bad"}}); err != nil || rep.ExitCode != 0 {
		t.Errorf("%+v %v", rep, err)
	}
	if _, err := localci.Run(t.Context(), localci.Options{Path: dir, Tier: "never"}); localci.ExitCode(err) != 2 {
		t.Error(err)
	}
	if _, err := localci.Run(t.Context(), localci.Options{Path: t.TempDir()}); localci.ExitCode(err) != 3 {
		t.Error(err)
	}
}
