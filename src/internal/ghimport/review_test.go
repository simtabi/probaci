package ghimport

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

// A matrix value keeps its YAML type: false is not the text "false".
func TestMatrixValuesKeepTheirType(t *testing.T) {
	res := importFile(t, `on: push
jobs:
  a:
    strategy: {matrix: {quick: [false], cov: [true], n: [0], none: [null], v: [3.10], q: ["3.10"]}}
    steps:
      - {if: "!matrix.quick", run: echo r1}
      - {if: "${{ !matrix.quick }}", run: echo r2}
      - {if: matrix.cov == true, run: echo r3}
      - {if: matrix.quick == false, run: echo r4}
      - {if: "contains(matrix.v, '3.1')", run: echo r5}
      - {if: matrix.quick, run: echo x1}
      - {if: matrix.n, run: echo x2}
      - {if: matrix.none, run: echo x3}
      - {if: matrix.q == '3.1', run: echo x4}
      - {run: 'echo "[${{ matrix.none }}] [${{ matrix.v }}] [${{ matrix.q }}] [${{ matrix.quick }}]"'}
`)
	run := jobNamed(t, res, "gha:ci:a").Run
	for _, want := range []string{"echo r1", "echo r2", "echo r3", "echo r4", "echo r5", "[] [3.1] [3.10] [false]"} {
		if !strings.Contains(run, want) {
			t.Errorf("no %q in\n%s", want, run)
		}
	}
	if strings.Contains(run, "echo x") {
		t.Errorf("a step whose condition is false runs:\n%s", run)
	}
}

func TestAliasesAreFollowed(t *testing.T) {
	res := importFile(t, `on: push
x-list: &vs [1, 2]
x-matrix: &m {v: [a, b]}
x-inc: &i {v: c, extra: more}
x-run: &r 'echo run-${{ matrix.v }}'
x-never: &never "false"
x-need: &n [first]
x-base: &base {runs-on: ubuntu-latest, timeout-minutes: 7}
jobs:
  first: {steps: [{run: echo first}]}
  whole: {strategy: {matrix: *m}, needs: *n, steps: [{run: *r}]}
  axis: {strategy: {matrix: {w: *vs, z: [x]}}, steps: [{run: 'echo w${{ matrix.w }}'}]}
  more: {strategy: {matrix: {v: [a], include: [*i]}}, steps: [{run: 'echo ${{ matrix.v }}${{ matrix.extra }}'}]}
  off: {if: *never, steps: [{run: echo off}]}
  merged:
    <<: *base
    steps: [{run: echo merged}]
`)
	want := []string{"gha:ci:axis:1-x", "gha:ci:axis:2-x", "gha:ci:first", "gha:ci:merged", "gha:ci:more:a", "gha:ci:more:c-more", "gha:ci:whole:a", "gha:ci:whole:b"}
	if got := names(res); !slices.Equal(got, want) {
		t.Fatalf("jobs %v\n%s", got, reasons(res))
	}
	if j := jobNamed(t, res, "gha:ci:whole:b"); !strings.Contains(j.Run, "echo run-b") || !slices.Equal(j.Needs, []string{"gha:ci:first"}) {
		t.Errorf("%+v", j)
	}
	if j := jobNamed(t, res, "gha:ci:axis:2-x"); !strings.Contains(j.Run, "echo w2") {
		t.Errorf("%+v", j)
	}
	if j := jobNamed(t, res, "gha:ci:merged"); j.Timeout != "7m" {
		t.Errorf("%+v", j)
	}
}

func TestAnAliasBombIsRefused(t *testing.T) {
	text := "on: push\na0: &a0 [x, x, x, x, x, x, x, x, x, x]\n"
	for i := 1; i < 12; i++ {
		text += fmt.Sprintf("a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 10), ", "))
	}
	res := importFile(t, text+"jobs:\n  t: {steps: [{run: echo x}]}\n")
	if len(res.Jobs) != 0 || !strings.Contains(reasons(res), "too large") {
		t.Errorf("%v\n%s", names(res), reasons(res))
	}
}

func TestAMatrixKeyThatIsMissing(t *testing.T) {
	res := importFile(t, `on: push
jobs:
  typo: {strategy: {matrix: {v: [1, 2]}}, steps: [{run: 'echo ${{ matrix.v }}${{ matrix.w }}'}]}
  case: {strategy: {matrix: {Node: [22]}}, steps: [{run: 'echo n${{ matrix.node }}'}]}
  strategy: {strategy: '${{ fromJSON(vars.S) }}', steps: [{run: 'echo ${{ matrix.v }}'}]}
  object: {strategy: {matrix: {db: [{name: pg}]}}, steps: [{run: 'echo ${{ matrix.db }}'}]}
  list: {strategy: {matrix: {l: [[1, 2], [3]]}}, steps: [{run: 'echo ${{ matrix.l }}'}]}
  none: {strategy: {matrix: {v: [1], exclude: [{v: 1}]}}, steps: [{run: echo none}]}
  empty: {strategy: {matrix: {v: []}}, steps: [{run: echo empty}]}
  some:
    strategy: {matrix: {v: [1, 2], include: [{v: 2, deploy: true}]}}
    steps: [{run: 'echo v${{ matrix.v }}'}, {run: echo deploys, if: '${{ matrix.deploy }}'}]
`)
	r := reasons(res)
	for _, want := range []string{"typo: matrix.w: no combination has it", "strategy: the strategy is computed", "none: the matrix has no combination", "empty: the matrix has no combination", "object: the command uses", "list: the command uses"} {
		if !strings.Contains(r, want) {
			t.Errorf("no %q in\n%s", want, r)
		}
	}
	if strings.Contains(r, "matrix.deploy: no comb") || strings.Contains(r, "case: matrix") {
		t.Errorf("nothing is missing there:\n%s", r)
	}
	if j := jobNamed(t, res, "gha:ci:case"); !strings.Contains(j.Run, "echo n22") {
		t.Error(j.Run)
	}
	if a, b := jobNamed(t, res, "gha:ci:some:1"), jobNamed(t, res, "gha:ci:some:2"); strings.Contains(a.Run, "deploys") || !strings.Contains(b.Run, "deploys") {
		t.Errorf("%s\n%s", a.Run, b.Run)
	}
	for _, n := range names(res) {
		if strings.Contains(n, ":none") || strings.Contains(n, ":empty") {
			t.Errorf("GitHub refuses %s", n)
		}
	}
}

func TestJobNamesAreUnique(t *testing.T) {
	dir := t.TempDir()
	text := "on: push\njobs:\n  t:\n    strategy: {matrix: {laravel: ['^11.0', '~11.0', '>', '<']}}\n    steps: [{run: 'echo \"${{ matrix.laravel }}\"'}]\n"
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": text, ".github/workflows/ci.yaml": text})
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := names(res)
	if len(got) != 8 || len(slices.Compact(slices.Clone(got))) != 8 || !slices.Contains(got, "gha:ci:t:11.0") || !slices.Contains(got, "gha:ci:t:11.0-2") {
		t.Errorf("%v", got)
	}
}

func TestNeedsInConditions(t *testing.T) {
	res := importFile(t, `on: pull_request
jobs:
  ok: {steps: [{run: echo ok}]}
  dep: {if: github.event_name == 'push', steps: [{run: echo dep}]}
  call: {uses: ./x.yml}
  twice: {needs: [ok, ok], steps: [{run: echo twice}]}
  fallback: {needs: dep, if: "always() && needs.dep.result == 'skipped'", steps: [{run: echo f}]}
  normal: {needs: dep, if: "always() && needs.dep.result == 'success'", steps: [{run: echo n}]}
  unsure: {needs: call, if: "always() && needs.call.result == 'success'", steps: [{run: echo u}]}
`)
	if got := names(res); !slices.Equal(got, []string{"gha:ci:fallback", "gha:ci:ok", "gha:ci:twice", "gha:ci:unsure"}) {
		t.Errorf("%v\n%s", got, reasons(res))
	}
	if j := jobNamed(t, res, "gha:ci:twice"); len(j.Needs) != 1 {
		t.Errorf("%v", j.Needs)
	}
	if !strings.Contains(reasons(res), "unsure: job-level if:") {
		t.Errorf("no word about the condition that cannot be known:\n%s", reasons(res))
	}
}

// A called workflow sees the event of its caller.
func TestACalledWorkflowStandsForAPullRequest(t *testing.T) {
	for _, on := range []string{"workflow_call", "[workflow_call, workflow_dispatch]", "[push, workflow_call]"} {
		res := importFile(t, "on: "+on+"\njobs:\n  a:\n    if: github.event_name == 'pull_request'\n    steps: [{run: echo reached}]\n")
		if len(res.Jobs) != 1 {
			t.Errorf("on: %s: %s", on, reasons(res))
		}
	}
}

func TestStepsForAnotherSystemStay(t *testing.T) {
	res := importFile(t, `on: push
jobs:
  mac: {runs-on: macos-latest, steps: [{run: echo mac, if: runner.os == 'macOS'}, {run: echo linux, if: runner.os == 'Linux'}, {run: 'echo $RUNNER_OS'}]}
  own: {runs-on: [self-hosted, macOS, ARM64], steps: [{run: echo own, if: runner.os == 'macOS'}]}
  lin: {runs-on: ubuntu-latest, steps: [{run: echo mac, if: runner.os == 'macOS'}, {run: echo linux, if: runner.os == 'Linux'}]}
  any: {runs-on: '${{ inputs.on }}', steps: [{run: echo mac, if: runner.os == 'macOS'}]}
`)
	mac := jobNamed(t, res, "gha:ci:mac").Run
	if !strings.Contains(mac, "echo mac") || strings.Contains(mac, "echo linux") || !strings.Contains(mac, "RUNNER_OS=macOS") {
		t.Error(mac)
	}
	if lin := jobNamed(t, res, "gha:ci:lin").Run; strings.Contains(lin, "echo mac") || !strings.Contains(lin, "echo linux") {
		t.Error(lin)
	}
	jobNamed(t, res, "gha:ci:any")
	if j := jobNamed(t, res, "gha:ci:own"); !strings.Contains(j.Run, "echo own") || !strings.Contains(reasons(res), "own: runs-on [self-hosted macOS ARM64]: needs a VM") {
		t.Errorf("%s\n%s", j.Run, reasons(res))
	}
}

func TestAHugeMatrixIsNotBuilt(t *testing.T) {
	axis := "[1, 2, 3, 4, 5, 6, 7, 8, 9, 10]"
	text := "on: push\njobs:\n  a:\n    strategy:\n      matrix:\n"
	for i := range 40 {
		text += fmt.Sprintf("        a%d: %s\n", i, axis)
	}
	res := importFile(t, text+"    steps: [{run: echo x}]\n  b: {steps: [{run: echo b}]}\n")
	if got := names(res); !slices.Equal(got, []string{"gha:ci:b"}) || !strings.Contains(reasons(res), "a: the matrix has more than") {
		t.Errorf("%v\n%s", got, reasons(res))
	}
}

func TestACheckoutPathThatExists(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"src/main.go": "package main\n", ".github/workflows/ci.yml": "on: push\njobs:\n  a:\n    steps: [{uses: actions/checkout@v7, with: {path: src}}, {run: echo x}]\n"})
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Jobs[0].Run, "tar ") || !strings.Contains(reasons(res), "checkout path src is not used: the project has one") {
		t.Errorf("%s\n%s", res.Jobs[0].Run, reasons(res))
	}
}

func TestAVeryLongCondition(t *testing.T) {
	if got := (picture{}).truth(strings.Repeat("(", 3_000_000)); got != maybe {
		t.Errorf("%v", got)
	}
	res := importFile(t, "on: push\njobs:\n  a:\n    steps: [{run: echo x, if: '"+strings.Repeat("(", 50_000)+"'}]\n")
	if len(res.Jobs) != 1 || len(reasons(res)) > 1000 {
		t.Errorf("%d jobs, %d bytes of notes", len(res.Jobs), len(reasons(res)))
	}
}

func TestWhatAContainerAndASetupActionLoseIsListed(t *testing.T) {
	res := importFile(t, `on: push
jobs:
  a:
    container: {image: 'php:8.4', options: --privileged, volumes: [/x:/y], env: {A: b}}
    steps:
      - {uses: shivammathur/setup-php@v2, with: {php-version: '8.5', extensions: intl, coverage: none}}
      - {uses: actions/setup-go@v7, with: {go-version-file: go.mod, cache-dependency-path: go.sum, check-latest: true}}
      - {run: php -v}
  b: {container: 'node:22', steps: [{run: node -v}]}
`)
	r := reasons(res)
	for _, want := range []string{"job container options, volumes, env are not used", "setup-php: coverage, extensions", "setup-go: go-version-file"} {
		if !strings.Contains(r, want) {
			t.Errorf("no %q in\n%s", want, r)
		}
	}
	if strings.Contains(r, "cache-dep") || strings.Contains(r, "b: container options") {
		t.Errorf("this changes nothing here:\n%s", r)
	}
}
