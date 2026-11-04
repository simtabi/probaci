package plan_test

import (
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/report"
)

var cfg = &config.Config{Jobs: []config.Job{
	{Name: "web:lint", Dir: "web", Tiers: []string{"pre-commit", "pre-push"}, Paths: []string{"**/*.ts"}},
	{Name: "web:test", Dir: "web", Tiers: []string{"pre-push"}, AffectedBy: []string{"ui/**"}},
	{Name: "api:test", Dir: "api", Tiers: []string{"pre-push"}},
	{Name: "e2e", Tiers: []string{"full"}},
	{Name: "guardrails", Builtin: "guardrails", Tiers: []string{"pre-commit", "pre-push"}},
}}

func skipped(items []plan.Item) map[string]bool {
	m := map[string]bool{}
	for _, it := range items {
		m[it.Job.Name] = it.Skip
	}
	return m
}

func TestTierAndChangedOnly(t *testing.T) {
	items, err := plan.Select(cfg, plan.Request{Tier: "pre-push", ChangedOnly: true, Changed: []string{"ui/button.ts", "web/README.md"}})
	if err != nil {
		t.Fatal(err)
	}
	s := skipped(items)
	if !s["web:lint"] || s["web:test"] || !s["api:test"] || !s["e2e"] || s["guardrails"] {
		t.Fatalf("selection wrong: %v", s)
	}
}

func TestOnlyFailedAndJob(t *testing.T) {
	last := &report.Record{ID: "x", Jobs: []report.JobResult{{Name: "web:test", Status: report.StatusFail}, {Name: "api:test", Status: report.StatusPass}}}
	s := skipped(mustSelect(t, plan.Request{Tier: "pre-push", OnlyFailed: true, Last: last}))
	if s["web:test"] || !s["api:test"] || s["guardrails"] {
		t.Fatalf("only-failed: %v", s)
	}
	s = skipped(mustSelect(t, plan.Request{Tier: "pre-push", Jobs: []string{"api:test"}}))
	if !s["web:test"] || s["api:test"] || s["guardrails"] {
		t.Fatalf("--job: %v", s)
	}
	if _, err := plan.Select(cfg, plan.Request{Tier: "pre-push", Jobs: []string{"nope"}}); err == nil {
		t.Fatal("unknown job must be an error")
	}
	if _, err := plan.Select(cfg, plan.Request{Tier: "nightly"}); err == nil {
		t.Fatal("unknown tier must be an error")
	}
	if !plan.Partial(plan.Request{ChangedOnly: true}) || plan.Partial(plan.Request{Tier: "pre-push"}) {
		t.Fatal("partial flag")
	}
}

func mustSelect(t *testing.T, r plan.Request) []plan.Item {
	items, err := plan.Select(cfg, r)
	if err != nil {
		t.Fatal(err)
	}
	return items
}
