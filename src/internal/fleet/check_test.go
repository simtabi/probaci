package fleet_test

import (
	"fmt"
	"testing"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const guard = "github.event.pull_request.head.repo.full_name == github.repository"

func TestAForkCannotReachARunnerUnseen(t *testing.T) {
	const pr, target, push, review, call = "pull_request", "pull_request_target", "push", "pull_request_review", "workflow_call"
	for _, c := range []struct {
		on, cond string
		safe     bool
	}{
		{push, "", true},
		{pr, "", false},
		{pr, guard, true},
		{pr, "${{ " + guard + " }}", true},
		{pr, "github.event_name != 'pull_request' || " + guard, true},
		{pr, "(" + guard + " || github.event_name != 'pull_request')", true},
		{pr, "vars.RUNS_ON != '' && (github.event_name != 'pull_request' || " + guard + ")", true},
		{pr, "github.event.pull_request.head.repo.fork == false", true},
		{pr, guard + " || true", false},
		{pr, "vars.A == 'b' || " + guard, false},
		{pr, "vars.A && vars.B || " + guard, false},
		{pr, "!(" + guard + ")", false},
		{pr, "github.event.pull_request.head.repo.full_name != github.repository", false},
		{pr, "contains('" + "x && " + guard + " && y', 'x')", false},
		{target, "github.event_name != 'pull_request' || " + guard, false},
		{target, guard, true},
		{pr, guard + " && vars.A || true", false},
		{pr, "'x && " + guard + " && y' != ''", false},
		{pr, "${{ vars.A }} && " + guard, false}, // text around an expression is always true
		{pr, guard + " && ${{ vars.A }}", false},
		{review, "", false},
		{review, "github.event_name != 'pull_request' || " + guard, false},
		{review, guard, true},
		{call, "", false},
		{call, "github.event_name != 'pull_request' || " + guard, true},
	} {
		dir := t.TempDir()
		job := "    runs-on: [self-hosted, linux]\n    timeout-minutes: 5\n    steps: [{run: make}]\n"
		if c.cond != "" {
			job = fmt.Sprintf("    if: %q\n", c.cond) + job
		}
		testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: [" + c.on + "]\njobs:\n  test:\n" + job})
		got, err := fleet.CheckWorkflows(dir, nil)
		must(t, err)
		if got.Files != 1 || got.Jobs != 1 {
			t.Fatalf("looked at %d files and %d jobs", got.Files, got.Jobs)
		}
		if unsafe := has(got, "fork"); unsafe == c.safe {
			t.Errorf("on %s, if %q: safe is %v, want %v", c.on, c.cond, !unsafe, c.safe)
		}
	}
}

func TestWhichJobsUseOnesOwnRunners(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yaml": `on: {pull_request: {branches: [main]}}
jobs:
  hosted: {runs-on: ubuntu-latest, steps: []}
  called: {uses: ./.github/workflows/other.yml}
  word: {runs-on: self-hosted, steps: []}
  group: {runs-on: {group: big, labels: [gpu]}, steps: []}
  variable: {runs-on: "${{ fromJSON(vars.RUNS_ON) }}", steps: []}
  matrix-own:
    strategy: {matrix: {os: [ubuntu-latest, self-hosted]}}
    runs-on: ${{ matrix.os }}
  matrix-label:
    strategy: {matrix: {include: [{os: ubuntu-latest}, {os: office}]}}
    runs-on: ${{ matrix.os }}
  matrix-unknown:
    strategy: {matrix: "${{ fromJSON(needs.a.outputs.m) }}"}
    runs-on: ${{ matrix.os }}
  part: {runs-on: [self-hosted, "${{ matrix.arch }}"], strategy: {matrix: {arch: [arm64]}}}
  own-label: {runs-on: office, steps: []}
  matrix-chosen:
    strategy: {matrix: {os: [ubuntu-latest, macos-latest]}}
    runs-on: "${{ matrix.os == 'ubuntu-latest' && 'self-hosted' || matrix.os }}"
  elsewhere: {uses: acme/shared/.github/workflows/x.yml@v1}
  matrix-hosted:
    strategy: {matrix: {os: [ubuntu-latest, macos-latest], node: [22, 24]}}
    runs-on: ${{ matrix.os }}
`})
	got, err := fleet.CheckWorkflows(dir, nil)
	must(t, err)
	if !has(got, "called") {
		t.Error("nothing is said of a workflow in another repository")
	}
	own := map[string]bool{}
	for _, f := range got.Findings {
		if f.Kind == "fork" {
			own[f.Job] = true
			if f.Line == 0 {
				t.Errorf("%s has no line", f.Job)
			}
		}
	}
	for job, want := range map[string]bool{"hosted": false, "called": false, "word": true, "group": true, "variable": true, "matrix-own": true, "matrix-label": true, "matrix-unknown": true, "part": true, "own-label": true, "matrix-hosted": false, "matrix-chosen": true, "elsewhere": false} {
		if own[job] != want {
			t.Errorf("%s: %v, want %v", job, own[job], want)
		}
	}
}

func TestLabelsNoPoolHasAreReported(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": `on: push
jobs:
  ok: {runs-on: [self-hosted, Linux], timeout-minutes: 5, steps: []}
  gpu: {runs-on: [self-hosted, gpu], steps: []}
`})
	got, err := fleet.CheckWorkflows(dir, []fleet.Pool{{Name: "a", Labels: []string{"self-hosted", "linux"}}})
	must(t, err)
	if len(got.Findings) != 2 || got.Findings[0].Job != "gpu" || !has(got, "labels") || !has(got, "timeout") {
		t.Errorf("%+v", got.Findings)
	}
	if _, err := fleet.CheckWorkflows(t.TempDir(), nil); err == nil {
		t.Error("a folder without workflows was called fine")
	}
}

// The lines probaci hands out must pass its own check.
func TestTheSnippetPassesTheCheck(t *testing.T) {
	p := fleet.Pool{Name: "a", Labels: []string{"self-hosted", "linux", "arm64"}, Timeout: "30m"}
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: [pull_request, push]\n" + fleet.Snippet(p, fleet.Connection{Platform: "github"})})
	got, err := fleet.CheckWorkflows(dir, []fleet.Pool{p})
	must(t, err)
	if got.Jobs != 1 || len(got.Findings) != 0 {
		t.Errorf("%+v", got)
	}
}

func has(r *fleet.Report, kind string) bool {
	for _, f := range r.Findings {
		if f.Kind == kind {
			return true
		}
	}
	return false
}
