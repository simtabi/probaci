// Package plan selects which jobs a run executes.
package plan

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/guard"
	"github.com/simtabi/local-ci/src/internal/report"
)

// Request is what the caller asked for. Only selection lives here: nothing in a
// request can change what a job does or relax a guardrail.
type Request struct {
	Tier        string
	AnyTier     bool     // the jobs named in Jobs, or those that failed in Last, run whatever their tier
	Jobs        []string // --job, repeatable
	Skip        []string // --skip, repeatable
	Relaxed     []string // what a flag or setting outside the reviewed file changed; the run is partial
	ChangedOnly bool
	OnlyFailed  bool
	Changed     []string       // changed paths, when ChangedOnly
	Last        *report.Record // previous run, when OnlyFailed
}

// Item is a selected or skipped job.
type Item struct {
	Job    config.Job
	Skip   bool
	Reason string
}

// alwaysRun are builtins that a narrowed run still executes: skipping guardrails
// because "nothing relevant changed" is exactly the hole they exist to close.
var alwaysRun = map[string]bool{"guardrails": true, "secret-scan": true, "egress": true}

// withGuardrails adds the guardrails job when the config declares none: the config
// is part of the change under review, so leaving the job out must not leave the
// rules out.
func withGuardrails(jobs []config.Job) []config.Job {
	taken := map[string]bool{}
	for _, j := range jobs {
		if j.Builtin == "guardrails" {
			return jobs
		}
		taken[j.Name] = true
	}
	name := "guardrails"
	for taken[name] {
		name += "-builtin"
	}
	return append(append([]config.Job{}, jobs...), config.Job{Name: name, Kind: "guardrail", Builtin: "guardrails"})
}

// withEgress adds the egress check when a job can reach the proxy or a model and
// the config declares no check: without it, a refused paid call would pass unseen.
func withEgress(cfg *config.Config, jobs []config.Job) []config.Job {
	reaches := cfg.AIDeclared()
	taken := map[string]bool{}
	for _, j := range jobs {
		if j.Builtin == "egress" {
			return jobs
		}
		taken[j.Name] = true
		reaches = reaches || j.Install != "" || cfg.JobNetwork(j) == "registry" || cfg.JobNetwork(j) == "open"
	}
	if !reaches {
		return jobs
	}
	name := "egress"
	for taken[name] {
		name += "-builtin"
	}
	return append(append([]config.Job{}, jobs...), config.Job{Name: name, Kind: "guardrail", Builtin: "egress"})
}

const (
	passedIn = "passed in run "
	heldBack = "it needs " // begins what a run says of a job whose need did not pass
)

// named returns the job names --job asks for. A * stands for any text, so one
// workflow's jobs are gha:ci:*. A pattern without a job stays as it is, unknown.
func named(jobs []config.Job, asked []string) map[string]bool {
	out := map[string]bool{}
	for _, n := range asked {
		re := regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(n), `\*`, ".*") + "$")
		found := false
		for _, j := range jobs {
			if re.MatchString(j.Name) {
				out[j.Name], found = true, true
			}
		}
		if !found {
			out[n] = true
		}
	}
	return out
}

// Select applies tier, --job, --only-failed and --changed-only, in that order.
func Select(cfg *config.Config, req Request) ([]Item, error) {
	switch req.Tier {
	case "pre-commit", "pre-push", "full":
	default:
		return nil, fmt.Errorf("unknown tier %q (pre-commit, pre-push, full)", req.Tier)
	}
	passed, failed := map[string]bool{}, map[string]bool{}
	if req.OnlyFailed {
		if req.Last == nil {
			return nil, fmt.Errorf("--only-failed needs a previous run in this worktree")
		}
		for _, j := range req.Last.Jobs {
			// A job that was skipped did not pass, unless it was skipped because it had.
			if j.Status == report.StatusPass || j.Status == report.StatusFlaky || j.Status == report.StatusSkipped && strings.HasPrefix(j.Reason, passedIn) {
				passed[j.Name] = true
			}
			failed[j.Name] = !passed[j.Name] && (j.Status != report.StatusSkipped || strings.HasPrefix(j.Reason, heldBack))
		}
	}
	var items []Item
	found, chosen := map[string]bool{}, map[string]bool{}
	jobs := withEgress(cfg, withGuardrails(cfg.Jobs))
	wanted, left := named(jobs, req.Jobs), named(jobs, req.Skip)
	if err := skippable(jobs, left); err != nil {
		return nil, err
	}
	for _, j := range jobs {
		it := Item{Job: j}
		named := wanted[j.Name]
		inTier := req.AnyTier && (named || len(wanted) == 0 && failed[j.Name]) || contains(j.Tiers, req.Tier) || j.Builtin == "guardrails" || j.Builtin == "egress" || len(j.Tiers) == 0 // the added checks run in every tier
		found[j.Name] = found[j.Name] || len(wanted) == 0 || named
		chosen[j.Name] = chosen[j.Name] || named && inTier
		switch {
		case !inTier && req.AnyTier && len(wanted) > 0:
			it.Skip, it.Reason = true, "not selected by --job"
		case !inTier:
			it.Skip, it.Reason = true, "not in tier "+req.Tier
		case len(wanted) > 0 && !named && !alwaysRun[j.Builtin]:
			it.Skip, it.Reason = true, "not selected by --job"
		case req.OnlyFailed && passed[j.Name] && !alwaysRun[j.Builtin]:
			it.Skip, it.Reason = true, passedIn+req.Last.ID
		case left[j.Name]:
			it.Skip, it.Reason = true, "left out with --skip"
		case req.ChangedOnly && !failed[j.Name] && !alwaysRun[j.Builtin] && !Affected(j, req.Changed):
			it.Skip, it.Reason = true, "not affected by changed files"
		}
		items = append(items, it)
	}
	for n := range wanted {
		if !found[n] {
			names := make([]string, 0, len(jobs))
			for _, j := range jobs {
				names = append(names, j.Name)
			}
			sort.Strings(names)
			return nil, fmt.Errorf("unknown job %q; jobs: %s", n, strings.Join(names, ", "))
		}
	}
	for _, asked := range req.Jobs { // one left out in silence would look like one that passed
		some := false
		for n := range named(jobs, []string{asked}) {
			some = some || chosen[n]
		}
		if !some {
			return nil, fmt.Errorf("no job named by --job %s is in tier %s; leave the tier out to run it whatever its tier", asked, req.Tier)
		}
	}
	return items, nil
}

// skippable refuses a --skip that names no job, which would hide a spelling mistake,
// and one that names a check on the run itself.
func skippable(jobs []config.Job, left map[string]bool) error {
	for _, j := range jobs {
		if left[j.Name] && (j.Builtin == "guardrails" || j.Builtin == "egress") {
			return fmt.Errorf("--skip %s: this check judges the run itself and always runs", j.Name)
		}
	}
	for n := range left {
		if !slices.ContainsFunc(jobs, func(j config.Job) bool { return j.Name == n }) {
			return fmt.Errorf("--skip names unknown job %q", n)
		}
	}
	return nil
}

// Affected reports whether any changed path falls in the job's package and
// matches its path globs, or matches one of its affected_by globs (a workspace
// dependency). A job with no globs is affected by any change in its directory.
func Affected(j config.Job, changed []string) bool {
	for _, f := range changed {
		for _, g := range j.AffectedBy {
			if guard.GlobMatch(g, f) {
				return true
			}
		}
		rel := f
		if j.Dir != "" && j.Dir != "." {
			if !strings.HasPrefix(f, j.Dir+"/") {
				continue
			}
			rel = strings.TrimPrefix(f, j.Dir+"/")
		}
		if len(j.Paths) == 0 {
			return true
		}
		for _, g := range j.Paths {
			if g != "" && guard.GlobMatch(g, rel) {
				return true
			}
		}
	}
	return false
}

// Partial reports whether the selection narrowed the tier. A partial run can
// never be posted as a commit status or count as "last passing".
func Partial(req Request) bool {
	return len(req.Jobs) > 0 || len(req.Skip) > 0 || len(req.Relaxed) > 0 || req.ChangedOnly || req.OnlyFailed
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
