package plan_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/plan"
)

func TestTIAChoosesFilesOrEveryTest(t *testing.T) {
	t.Parallel()
	j := config.Job{Name: "web:test", Dir: "web", Run: "all", TIA: "some"}
	for _, c := range []struct {
		changed, deleted, files []string
		every                   string
	}{
		{changed: []string{"web/src/a.ts", "README.md", "docs/x.png", ".probaci/runs/1/pid"}, files: []string{"./src/a.ts"}},
		{changed: []string{"web/-rf.js"}, files: []string{"./-rf.js"}},
		{changed: []string{"README.md"}},
		{changed: []string{"web/src/a.rs", "web/lib/a.ex", "web/test/a_test.exs"}, files: []string{"./src/a.rs", "./lib/a.ex", "./test/a_test.exs"}},
		{changed: []string{"web/test/test_helper.exs"}, every: "test_helper.exs"},
		{changed: []string{"web/Cargo.toml"}, every: "Cargo.toml"},
		{changed: []string{"web/src/a.ts"}, deleted: []string{"web/src/a.ts"}, every: "deleted"},
		{changed: []string{"shared/a.ts"}, every: "outside web"},
		{changed: []string{"web/src/a.ts", "web/package-lock.json"}, every: "package-lock.json"},
		{changed: []string{"web/vitest.config.ts"}, every: "vitest.config.ts"},
		{changed: []string{"web/test/setup.ts"}, every: "setup.ts"},
		{changed: []string{"web/test/fixtures/a.js"}, every: "fixtures"},
		{changed: []string{"web/types/x.d.ts"}, every: "x.d.ts"},
		{changed: []string{"web/.env.test"}, every: ".env.test"},
		{changed: []string{"web/testdata/a.md"}, every: "testdata"},
		{changed: []string{"web/requirements.txt"}, every: "requirements.txt"},
		{changed: []string{".probaci.yml"}, every: ".probaci.yml"},
	} {
		files, every := plan.Selectable(j, c.changed, c.deleted)
		if !slices.Equal(files, c.files) || (every == "") != (c.every == "") || !strings.Contains(every, c.every) {
			t.Errorf("%v: %v, %q", c.changed, files, every)
		}
	}
}

func TestTIARunsTheOtherCommandAndIsPartial(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{Jobs: []config.Job{
		{Name: "t", Kind: "test", Tiers: []string{"pre-push", "full"}, Run: "all", TIA: "some"},
		{Name: "vm", Kind: "test", Tiers: []string{"pre-push"}, Run: "all", TIA: "some", VM: "w"},
		{Name: "lint", Kind: "lint", Tiers: []string{"pre-push"}, Run: "lint"},
		{Name: "coverage", Kind: "coverage", Tiers: []string{"pre-push"}, Builtin: "coverage"},
	}}
	runs := func(req plan.Request) map[string]string {
		items, err := plan.Select(cfg, req)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, it := range items {
			if !it.Skip {
				out[it.Job.Name] = it.Job.Run
			}
		}
		return out
	}
	req := plan.Request{Tier: "pre-push", TIA: true, Changed: []string{"a.go"}}
	got := runs(req)
	if _, cov := got["coverage"]; got["t"] != "some" || got["vm"] != "all" || got["lint"] != "lint" || cov {
		t.Fatalf("a.go changed: %v", got)
	}
	if !plan.Partial(req) {
		t.Fatal("a run that leaves tests out counts as a whole one")
	}
	req.Changed = []string{"go.mod"}
	if got = runs(req); got["t"] != "all" {
		t.Fatalf("go.mod changed: %v", got)
	}
	req.Changed = nil
	if got = runs(req); got["t"] != "" || got["lint"] != "lint" {
		t.Fatalf("nothing changed: %v", got)
	}
	if _, err := plan.Select(cfg, plan.Request{Tier: "full", TIA: true}); err == nil {
		t.Fatal("the full tier left tests out")
	}
}
