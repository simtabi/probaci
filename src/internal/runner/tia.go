package runner

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/store"
)

// ranAll reports whether each of the tests ran.
func ranAll(names []string, tests []report.TestCase) bool {
	for _, n := range names {
		if !slices.ContainsFunc(tests, func(t report.TestCase) bool { return t.Name == n && t.Status != "skip" }) {
			return false
		}
	}
	return true
}

// missed says of a whole run which of its failures the last --tia run of the same change
// had left out, so that nobody trusts a selection that does not see everything.
func (e *engine) missed() {
	if e.rec.Selection.Partial || !slices.ContainsFunc(e.rec.Jobs, func(j report.JobResult) bool { return len(j.Tests) > 0 && j.Status == report.StatusFail }) {
		return
	}
	last := e.lastTIA()
	if last == nil {
		return
	}
	ran := map[string]bool{}
	for _, t := range last.TestsExecuted {
		ran[t] = true
	}
	for i := range e.rec.Jobs {
		j := &e.rec.Jobs[i]
		if !slices.ContainsFunc(last.Jobs, func(l report.JobResult) bool { return l.Name == j.Name && l.Selected != "" }) {
			continue
		}
		n, first := 0, ""
		for _, t := range j.Tests {
			if id := j.Name + "::" + t.Name; t.Status == report.StatusFail && !ran[id] {
				if n++; first == "" {
					first = t.Name
				}
			}
		}
		if n > 0 {
			j.Warnings = append(j.Warnings, fmt.Sprintf("--tia did not choose %d of the failed test(s) in run %s of the same change, %s among them", n, last.ID, first))
		}
	}
}

// lastTIA is the newest --tia run of the commit and the changed files of this run.
func (e *engine) lastTIA() *report.Record {
	runs := e.st.Runs()
	slices.Reverse(runs)
	for _, id := range runs[:min(len(runs), 20)] {
		var r report.Record
		if store.ReadJSON(filepath.Join(e.st.RunDir(id), "record.json"), &r) != nil || !r.Selection.TIA {
			continue
		}
		if r.Commit == e.rec.Commit && r.BaseCommit == e.rec.BaseCommit && r.Dirty == e.rec.Dirty {
			return &r
		}
	}
	return nil
}
