package ghimport

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func names(res *Result) []string {
	var out []string
	for _, j := range res.Jobs {
		out = append(out, j.Name)
	}
	slices.Sort(out)
	return out
}

func jobNamed(t *testing.T, res *Result, name string) config.Job {
	t.Helper()
	for _, j := range res.Jobs {
		if j.Name == name {
			return j
		}
	}
	t.Fatalf("no job %q in %v", name, names(res))
	return config.Job{}
}

func reasons(res *Result) string {
	var b strings.Builder
	for _, u := range res.Unmapped {
		b.WriteString(u.Workflow + " " + u.Job + ": " + u.Reason + "\n")
	}
	return b.String()
}

func TestGiteaAndForgejoWorkflowsAreImported(t *testing.T) {
	dir := t.TempDir()
	text := "on: push\njobs:\n  t:\n    permissions: {}\n    steps: [{run: 'echo $GITHUB_WORKFLOW'}]\n"
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": text, ".gitea/workflows/ci.yml": text, ".forgejo/workflows/ci.yaml": text})
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); !slices.Equal(got, []string{"forgejo:ci:t", "gha:ci:t", "gitea:ci:t"}) {
		t.Errorf("jobs %v", got)
	}
	if want := []string{"ci.yml", ".gitea/workflows/ci.yml", ".forgejo/workflows/ci.yaml"}; !slices.Equal(res.Workflows, want) {
		t.Errorf("workflows %v", res.Workflows)
	}
	if got := jobNamed(t, res, "gitea:ci:t").Env["GITHUB_WORKFLOW"]; got != ".gitea/workflows/ci.yml" {
		t.Errorf("GITHUB_WORKFLOW %q", got)
	}
	if !strings.Contains(reasons(res), ".gitea/workflows/ci.yml t: permissions") {
		t.Errorf("a note does not say which file it is about:\n%s", reasons(res))
	}
}

func TestAStepsTimeoutIsApplied(t *testing.T) {
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Log("no timeout program here: the step must run without a limit")
		if _, out, err := importOne(t, "      - run: echo reached\n        timeout-minutes: 1\n"); err != nil || !strings.Contains(out, "reached") {
			t.Errorf("%v %s", err, out)
		}
		return
	}
	began := time.Now()
	res, out, err := importOne(t, "      - run: \"echo $V; sleep 90\"\n        timeout-minutes: 0.02\n        env: {V: began}\n      - run: echo later\n")
	if err == nil || time.Since(began) > 45*time.Second || !strings.Contains(out, "began") || !strings.Contains(out, "stopped by timeout-minutes: 0.02") || strings.Contains(out, "later") {
		t.Errorf("%v after %s: %s", err, time.Since(began), out)
	}
	if strings.Contains(reasons(res), "timeout") {
		t.Errorf("it is applied, so there is nothing to report:\n%s", reasons(res))
	}
	if _, out, err := importOne(t, "      - run: sleep 30\n        timeout-minutes: 0.02\n        continue-on-error: true\n      - run: echo later\n"); err != nil || !strings.Contains(out, "later") {
		t.Errorf("with continue-on-error: %v %s", err, out)
	}
}

// Without a timeout program the step still runs.
func TestAStepsTimeoutNeedsNoProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the programs of Git's shell do not run from another folder
	}
	res := importFile(t, "on: push\njobs:\n  a:\n    steps: [{run: 'echo reached', timeout-minutes: 5}]\n")
	bin := t.TempDir()
	for _, p := range []string{"sh", "mktemp", "touch", "rm"} { // everything but timeout
		at, err := exec.LookPath(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(at, bin+"/"+p); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(bin+"/sh", "-c", res.Jobs[0].Run)
	cmd.Env = []string{"PATH=" + bin, "TMPDIR=" + bin}
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "reached") {
		t.Errorf("%v %s", err, out)
	}
}

func TestEveryMatrixCombinationIsAJob(t *testing.T) {
	res := importFile(t, `on: push
jobs:
  test:
    runs-on: ${{ matrix.os }}
    strategy:
      matrix:
        os: [ubuntu-latest, macos-latest]
        php: ['8.3', '8.4']
        deps: [lowest, highest]
        exclude:
          - {php: '8.3', deps: lowest}
        include:
          - {php: '8.4', flags: --strict}
          - {os: ubuntu-latest, php: '8.6', deps: dev}
    steps:
      - run: echo "${{ matrix.php }} ${{ matrix.deps }} [${{ matrix.flags }}] on ${{ matrix.os }}"
`)
	if got, want := names(res), []string{"gha:ci:test:ubuntu-latest-8.3-highest", "gha:ci:test:ubuntu-latest-8.4-highest", "gha:ci:test:ubuntu-latest-8.4-lowest", "gha:ci:test:ubuntu-latest-8.6-dev"}; !slices.Equal(got, want) {
		t.Errorf("jobs %v", got)
	}
	for name, want := range map[string]string{"ubuntu-latest-8.4-lowest": "8.4 lowest [--strict]", "ubuntu-latest-8.3-highest": "8.3 highest []"} {
		if run := jobNamed(t, res, "gha:ci:test:"+name).Run; !strings.Contains(run, want) {
			t.Errorf("%s: %s", name, run)
		}
	}
	if r := reasons(res); !strings.Contains(r, "macos-latest-8.4-lowest: runs-on macos-latest: needs a VM") || strings.Contains(r, "first value") {
		t.Errorf("notes:\n%s", r)
	}
}

func TestMatrixDetails(t *testing.T) {
	res := importFile(t, `on: push
jobs:
  only-include:
    strategy: {matrix: {include: [{dir: one}, {dir: two}]}}
    steps: [{run: 'echo ${{ matrix.dir }}'}]
  one:
    strategy: {matrix: {v: [1]}}
    steps: [{run: 'echo ${{ matrix.v }}'}]
  objects:
    strategy: {matrix: {db: [{name: my sql, port: 3306}, {name: pg, port: 5432}]}}
    steps: [{run: 'echo ${{ matrix.db.name }}=${{ matrix.db.port }}'}]
  same:
    strategy: {matrix: {os: [ubuntu-24.04, ubuntu-22.04]}}
    runs-on: ${{ matrix.os }}
    steps: [{run: 'echo x'}]
  apple:
    strategy: {matrix: {os: [macos-15, windows-2025]}}
    runs-on: ${{ matrix.os }}
    steps: [{run: 'echo x'}]
  many:
    strategy: {matrix: {a: [1, 2, 3, 4, 5, 6, 7, 8], b: [1, 2, 3, 4, 5, 6, 7, 8]}}
    steps: [{run: 'echo ${{ matrix.a }}${{ matrix.b }}'}]
`)
	count := map[string]int{}
	for _, n := range names(res) {
		count[strings.Split(n, ":")[2]]++
	}
	for job, want := range map[string]int{"only-include": 2, "one": 1, "objects": 2, "same": 1, "apple": 1, "many": maxCombinations} {
		if count[job] != want {
			t.Errorf("%s: %d jobs, want %d: %v", job, count[job], want, names(res))
		}
	}
	jobNamed(t, res, "gha:ci:one") // one combination needs no longer name
	r := reasons(res)
	for _, want := range []string{"many: the matrix has 64 combinations", "same: matrix ubuntu-22.04: here it is the same as", "apple: matrix macos-15: runs-on macos-15: needs a VM"} {
		if !strings.Contains(r, want) {
			t.Errorf("no %q in\n%s", want, r)
		}
	}
	found := false
	for _, j := range res.Jobs {
		found = found || strings.Contains(j.Run, "echo my sql=3306")
		if strings.ContainsAny(j.Name, " =") {
			t.Errorf("the config refuses the name %q", j.Name)
		}
	}
	if !found {
		t.Error("the parts of an object in a matrix are not filled in")
	}
}

// A matrix over versions means nothing when every job gets the same image.
func TestASetupActionsVersionChoosesTheImage(t *testing.T) {
	res := importFile(t, `on: push
env: {NODE: '22'}
jobs:
  php:
    strategy: {matrix: {php: ['8.4', '8.6']}}
    steps: [{uses: shivammathur/setup-php@v2, with: {php-version: '${{ matrix.php }}'}}, {run: php -v}]
  node: {steps: [{uses: actions/setup-node@v6, with: {node-version: '${{ env.NODE }}'}}, {run: node -v}]}
  lts: {steps: [{uses: actions/setup-node@v6, with: {node-version: lts/*}}, {run: node -v}]}
  py:
    strategy: {matrix: {python: ["3.10"]}}
    steps: [{uses: actions/setup-python@v6, with: {python-version: '${{ matrix.python }}'}}, {run: python -V}]
  net: {steps: [{uses: actions/setup-dotnet@v5, with: {dotnet-version: 8.0.x}}, {run: dotnet --info}]}
`)
	for name, want := range map[string]string{"php:8.4": "php:8.4-cli", "php:8.6": "php", "node": "node:22-slim", "lts": "node", "py": "python:3.10-slim", "net": "mcr.microsoft.com/dotnet/sdk:8.0"} {
		if got := jobNamed(t, res, "gha:ci:"+name).Image; got != want {
			t.Errorf("%s: image %q, want %q", name, got, want)
		}
	}
	if !strings.Contains(reasons(res), "node-version lts/*") {
		t.Errorf("a version that is not used is not listed:\n%s", reasons(res))
	}
}

func TestConditions(t *testing.T) {
	pull := picture{event: "pull_request", os: "Linux", matrix: values{"php": "8.4"}, needs: map[string]string{"build": "success"}, steps: map[string]bool{"lint": true}}
	push, unknown := picture{event: "push"}, picture{}
	for _, tc := range []struct {
		p    picture
		cond string
		want truth
	}{
		{pull, "", yes}, {pull, "success()", yes}, {pull, "failure()", no}, {pull, "always()", yes}, {pull, "${{ !cancelled() }}", yes},
		{pull, "always() && failure()", no}, {pull, "${{ !github.event.pull_request.draft }}", yes},
		{pull, "github.event_name != 'pull_request' || github.event.pull_request.draft == false", yes},
		{pull, "github.event_name == 'push' && github.ref == 'refs/heads/main'", no},
		{pull, "github.ref == 'refs/heads/main'", no}, {push, "github.ref == 'refs/heads/main'", maybe},
		{push, "github.event_name == 'push'", yes}, {push, "github.event_name == 'schedule' || github.event_name == 'workflow_dispatch'", no},
		{pull, "startsWith(github.ref, 'refs/tags/v')", no}, {push, "startsWith(github.ref, 'refs/tags/v')", maybe},
		{unknown, "github.event_name == 'push'", maybe}, {unknown, "github.event_name == 'push' && false", no}, {unknown, "true || github.actor == 'x'", yes}, {unknown, "github.actor == 'x' || true", yes},
		{pull, "matrix.php == '8.4'", yes}, {pull, "matrix.php >= 8.5", no}, {pull, "matrix.php == 8.4", yes},
		{pull, "needs.build.result == 'success'", yes}, {pull, "needs.other.result == 'success'", maybe},
		{pull, "steps.lint.outcome == 'failure'", no}, {pull, "steps.precheck.outputs.skip == 'false'", maybe},
		{pull, "runner.os != 'Windows'", yes}, {pull, "github.event_name == 'PULL_REQUEST'", yes},
		{pull, "contains(github.event_name, 'request') && endsWith('it''s', '''s')", yes}, {pull, "hashFiles('x') != ''", maybe},
		{pull, "(false || true) && !(1 > 2)", yes}, {pull, "github.event_name ==", maybe}, {pull, "matrix['php'] == '8.4'", maybe}, {pull, "true true", maybe},
	} {
		if got := tc.p.truth(tc.cond); got != tc.want {
			t.Errorf("%s, if: %s: %v, want %v", tc.p.event, tc.cond, got, tc.want)
		}
	}
}

func TestConditionsDecideWhatIsImported(t *testing.T) {
	res := importFile(t, `on: {push: {branches: [main]}, pull_request: }
jobs:
  check:
    if: ${{ !github.event.pull_request.draft }}
    steps:
      - run: echo tested
      - {run: echo released, if: github.ref == 'refs/heads/main'}
      - {run: echo maybe, if: vars.X == 'y'}
  deploy: {if: github.event_name == 'push', steps: [{run: echo x}]}
  after: {needs: deploy, steps: [{run: echo x}]}
  cleanup: {needs: [deploy], if: always(), steps: [{run: echo x}]}
  unclear: {if: vars.X == 'y', steps: [{run: echo x}]}
`)
	if got := names(res); !slices.Equal(got, []string{"gha:ci:check", "gha:ci:cleanup", "gha:ci:unclear"}) {
		t.Errorf("jobs %v", got)
	}
	run := jobNamed(t, res, "gha:ci:check").Run
	if !strings.Contains(run, "tested") || strings.Contains(run, "released") || !strings.Contains(run, "maybe") {
		t.Errorf("steps: %s", run)
	}
	r := reasons(res)
	for _, want := range []string{"deploy: left out: if:", "after: left out: it needs deploy", "check: left out: if:", "unclear: job-level if:"} {
		if !strings.Contains(r, want) {
			t.Errorf("no %q in\n%s", want, r)
		}
	}
	if strings.Contains(r, "check: job-level") {
		t.Errorf("a condition that holds needs no note:\n%s", r)
	}
}

func TestNeedsAreKept(t *testing.T) {
	res := importFile(t, `on: push
jobs:
  a-last: {needs: [z-build, gone], steps: [{run: echo x}]}
  z-build:
    strategy: {matrix: {v: [1, 2]}}
    steps: [{run: 'echo ${{ matrix.v }}'}]
  gone: {uses: ./.github/workflows/x.yml}
  always: {needs: z-build, if: always(), steps: [{run: echo x}]}
`)
	if got := jobNamed(t, res, "gha:ci:a-last").Needs; !slices.Equal(got, []string{"gha:ci:z-build:1", "gha:ci:z-build:2"}) {
		t.Errorf("needs %v", got)
	}
	if got := jobNamed(t, res, "gha:ci:always").Needs; got != nil {
		t.Errorf("a job that always runs must not be skipped: %v", got)
	}
	r := reasons(res)
	if !strings.Contains(r, "a-last: needs gone, which was not imported") || !strings.Contains(r, "always: if: always()") {
		t.Errorf("notes:\n%s", r)
	}
}

func TestCheckoutOptions(t *testing.T) {
	res := importFile(t, `on: pull_request
jobs:
  quiet:
    steps:
      - {uses: actions/checkout@v7, with: {ref: '${{ github.event.pull_request.head.sha }}'}}
      - run: echo x
  other:
    steps:
      - {uses: actions/checkout@v7, with: {ref: v1, path: old}}
      - {uses: actions/checkout@v7, with: {repository: a/b, path: lib}}
      - run: echo x
`)
	r := reasons(res)
	if strings.Contains(r, "quiet") {
		t.Errorf("that ref is the commit under test:\n%s", r)
	}
	for _, want := range []string{"other: checkout ref v1", "other: checkout repository a/b"} {
		if !strings.Contains(r, want) {
			t.Errorf("no %q in\n%s", want, r)
		}
	}
	if strings.Contains(jobNamed(t, res, "gha:ci:other").Run, "lib") {
		t.Error("another repository's folder is filled with this project")
	}
	_, out, err := importOne(t, "      - {uses: actions/checkout@v7, with: {path: a dir/app}}\n      - {run: 'ls; echo in:; ls', working-directory: a dir/app}\n")
	if err != nil || !strings.Contains(out, "sub\nin:") {
		t.Errorf("%v %s", err, out)
	}
	for _, path := range []string{"../out", "/abs", "a/../../out"} {
		_, run, ok := strings.Cut(importFile(t, "on: push\njobs:\n  a:\n    steps: [{uses: actions/checkout@v7, with: {path: "+path+"}}, {run: echo x}]\n").Jobs[0].Run, "touch ")
		if !ok || strings.Contains(run, "out") || strings.Contains(run, "abs") {
			t.Errorf("a folder outside the project: %s", run)
		}
	}
}
