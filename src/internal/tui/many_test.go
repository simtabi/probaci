package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// Two projects have a job of the same name; each keeps its own row and output.
func TestSeveralProjectsShareOneScreen(t *testing.T) {
	testutil.Isolate(t)
	conf := func(run string) map[string]string {
		return map[string]string{".local-ci.yml": "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n  - {name: hello, kind: custom, tiers: [pre-push], run: '" + run + "'}\n"}
	}
	paths := []string{testutil.Repo(t, conf("echo from-one")), testutil.Repo(t, conf("echo from-two; exit 1"))}
	names := app.Labels(paths)
	if names[paths[0]] == names[paths[1]] {
		t.Fatalf("two projects have one name: %v", names)
	}
	m := feed(model{project: "2 projects", tier: "pre-push", cancel: func() {}}, tea.WindowSizeMsg{Width: 200, Height: 30})
	many, code := app.RunMany(context.Background(), paths, app.RunInput{Tier: "pre-push"}, 1, func(p string) func(runner.Event) {
		return func(ev runner.Event) { m = feed(m, ev.In(names[p])) }
	})
	m = feed(m, Result{Many: many, Code: code})
	s := plainScreen(m)
	for _, want := range []string{names[paths[0]] + " · hello pass", names[paths[1]] + " · hello fail", "from-one", "from-two", "1 of 2 projects passed"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
}
