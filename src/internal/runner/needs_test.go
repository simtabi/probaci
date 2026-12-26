package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const needsHead = "version: 1\nrunner: {isolation: host, parallel: 3}\nguardrails: {base_branch: main}\njobs:\n"

func needsRepo(t *testing.T, jobs string) string {
	t.Helper()
	return testutil.Repo(t, map[string]string{".probaci.yml": needsHead + jobs})
}

func TestAJobStartsAfterWhatItNeeds(t *testing.T) {
	t.Parallel()
	log := filepath.Join(t.TempDir(), "log")
	say := func(name string) string { return "echo " + name + " >> '" + log + "'" }
	// Listed before what it needs, with slots free for everything at once.
	dir := needsRepo(t, "  - {name: last, kind: custom, tiers: [full], needs: [mid, free], run: \""+say("last")+"\"}\n"+
		"  - {name: mid, kind: custom, tiers: [full], needs: [first], run: \""+say("mid")+"\"}\n"+
		"  - {name: first, kind: custom, tiers: [full], run: \"sleep 0.5; "+say("first")+"\"}\n"+
		"  - {name: free, kind: custom, tiers: [full], run: \""+say("free")+"\"}\n")
	res := run(t, dir, "full", nil)
	if res.Code != exitcode.Pass {
		t.Fatalf("%s: %+v", res.Code.Name(), res.Record.Jobs)
	}
	b, _ := os.ReadFile(log)
	if got := strings.Join(strings.Fields(string(b)), " "); got != "free first mid last" {
		t.Errorf("order: %s", got)
	}
}

func TestAJobWhoseNeedFailedIsSkipped(t *testing.T) {
	t.Parallel()
	dir := needsRepo(t, "  - {name: bad, kind: custom, tiers: [full], run: 'exit 1'}\n"+
		"  - {name: next, kind: custom, tiers: [full], needs: [bad], run: 'true'}\n"+
		"  - {name: after, kind: custom, tiers: [full], needs: [next], run: 'true'}\n"+
		"  - {name: other, kind: custom, tiers: [full], run: 'true'}\n")
	res := run(t, dir, "full", nil)
	if res.Code != exitcode.CheckFailed {
		t.Errorf("exit %s", res.Code.Name())
	}
	for name, want := range map[string]string{"next": "it needs bad", "after": "it needs next"} {
		if j := job(res.Record, name); j.Status != report.StatusSkipped || !strings.Contains(j.Reason, want) {
			t.Errorf("%s: %s, %q", name, j.Status, j.Reason)
		}
	}
	// Every report says so: a check that did not run must not go missing.
	agent, human := report.Compact(res.Record, 0), &strings.Builder{}
	report.Human(human, res.Record, func(_, s string) string { return s })
	xml := filepath.Join(t.TempDir(), "junit.xml")
	if err := report.JUnit(xml, res.Record); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(xml)
	if !strings.Contains(strings.Join(agent.Warnings, "\n"), "next: not run: it needs bad") || !strings.Contains(agent.Summary, "2 not run") {
		t.Errorf("agent report: %q %q", agent.Summary, agent.Warnings)
	}
	if !strings.Contains(human.String(), "not run: it needs bad") {
		t.Errorf("summary:\n%s", human)
	}
	if strings.Count(string(b), "<skipped>") != 2 || !strings.Contains(string(b), `<testsuite name="next"`) {
		t.Errorf("junit:\n%s", b)
	}
	if j := job(res.Record, "other"); j.Status != report.StatusPass {
		t.Errorf("other: %s", j.Status)
	}
	// What was skipped did not pass, so a second try runs it.
	again := run(t, dir, "full", func(r *plan.Request) { r.OnlyFailed, r.Last = true, res.Record })
	if j := job(again.Record, "next"); strings.Contains(j.Reason, "passed in run") {
		t.Errorf("next: %q", j.Reason)
	}
	if j := job(again.Record, "other"); !strings.Contains(j.Reason, "passed in run") {
		t.Errorf("other: %q", j.Reason)
	}
}

// A job that is not part of the run has nothing to say about it.
func TestANeedOutsideTheRunDoesNotHoldAJobBack(t *testing.T) {
	t.Parallel()
	dir := needsRepo(t, "  - {name: slow, kind: custom, tiers: [full], run: 'exit 1'}\n"+
		"  - {name: quick, kind: custom, tiers: [pre-push, full], needs: [slow], run: 'true'}\n")
	began := time.Now()
	res := run(t, dir, "pre-push", nil)
	if j := job(res.Record, "quick"); j.Status != report.StatusPass || res.Code != exitcode.Pass {
		t.Errorf("%s %q after %s", j.Status, j.Reason, time.Since(began))
	}
	if res := run(t, dir, "full", func(r *plan.Request) { r.Jobs = []string{"quick"} }); job(res.Record, "quick").Status != report.StatusPass {
		t.Error("--job quick alone")
	}
}
