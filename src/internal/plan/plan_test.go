package plan_test

import (
	"slices"
	"strings"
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

// A refused paid call is reported by the egress check, so a config that lets jobs out
// but declares no check gets one, in every tier.
func TestAConfigWithoutAnEgressJobGetsOne(t *testing.T) {
	lint := config.Job{Name: "a", Kind: "lint", Tiers: []string{"pre-commit"}, Run: "true"}
	with := func(f func(*config.Job)) config.Job { j := lint; f(&j); return j }
	for name, c := range map[string]struct {
		jobs []config.Job
		want string
	}{
		"nothing gets out":  {[]config.Job{lint}, ""},
		"network":           {[]config.Job{with(func(j *config.Job) { j.Network = "registry" })}, "egress"},
		"install":           {[]config.Job{with(func(j *config.Job) { j.Install = "npm ci" })}, "egress"},
		"the name is taken": {[]config.Job{with(func(j *config.Job) { j.Name, j.Network = "egress", "open" })}, "egress-builtin"},
	} {
		items, err := plan.Select(&config.Config{Jobs: c.jobs}, plan.Request{Tier: "pre-commit"})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, it := range items {
			if it.Job.Builtin == "egress" && !it.Skip {
				got = it.Job.Name
			}
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// The job asks for none; the run gives every job a network.
	opened := &config.Config{Jobs: []config.Job{lint}, Runner: config.Runner{Network: "open"}}
	if items, _ := plan.Select(opened, plan.Request{Tier: "pre-commit"}); !slices.ContainsFunc(items, func(it plan.Item) bool { return it.Job.Builtin == "egress" }) {
		t.Error("no check when the run opens the network")
	}
	own := config.Job{Name: "mine", Builtin: "egress", Tiers: []string{"full"}}
	items, _ := plan.Select(&config.Config{Jobs: []config.Job{with(func(j *config.Job) { j.Network = "open" }), own}}, plan.Request{Tier: "pre-commit"})
	if n := len(items); n != 3 { // the two, and guardrails
		t.Errorf("a declared check was added again: %d items", n)
	}
	for _, it := range items {
		if it.Job.Name == "mine" && it.Skip {
			t.Errorf("a check declared for another tier is skipped: %s", it.Reason)
		}
	}
}

func TestANamedJobRunsWhateverItsTier(t *testing.T) {
	for _, name := range []string{"e2e", "e*e"} {
		s := skipped(mustSelect(t, plan.Request{Tier: "pre-push", AnyTier: true, Jobs: []string{name}}))
		if s["e2e"] || !s["api:test"] || s["guardrails"] {
			t.Errorf("%s: %v", name, s)
		}
		if _, err := plan.Select(cfg, plan.Request{Tier: "pre-push", Jobs: []string{name}}); err == nil || !strings.Contains(err.Error(), "in tier pre-push") {
			t.Errorf("%s is not in the tier asked for, so nothing would run: %v", name, err)
		}
	}
}

// Leaving one of several out in silence would look as if it had passed.
func TestEveryNamedJobMustBeInTheTierAskedFor(t *testing.T) {
	_, err := plan.Select(cfg, plan.Request{Tier: "pre-push", Jobs: []string{"api:test", "e2e"}})
	if err == nil || !strings.Contains(err.Error(), "--job e2e is in tier pre-push") {
		t.Error(err)
	}
	if s := skipped(mustSelect(t, plan.Request{Tier: "pre-push", Jobs: []string{"*e*"}})); s["api:test"] || !s["e2e"] {
		t.Errorf("a pattern means those of the tier: %v", s)
	}
}

func TestAStarInJobStandsForAnyText(t *testing.T) {
	s := skipped(mustSelect(t, plan.Request{Tier: "pre-push", Jobs: []string{"web:*"}}))
	if s["web:test"] || !s["api:test"] || s["guardrails"] {
		t.Errorf("web:*: %v", s)
	}
	if s := skipped(mustSelect(t, plan.Request{Tier: "pre-push", Jobs: []string{"*:test"}})); s["web:test"] || s["api:test"] {
		t.Errorf("*:test: %v", s)
	}
	for _, none := range []string{"mobile:*", "web.test", "web"} {
		if _, err := plan.Select(cfg, plan.Request{Tier: "pre-push", Jobs: []string{none}}); err == nil {
			t.Errorf("%s names no job and must be an error", none)
		}
	}
}
