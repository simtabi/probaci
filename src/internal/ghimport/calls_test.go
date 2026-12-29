package ghimport

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// importProject imports the workflows among files, which may be actions as well.
func importProject(t *testing.T, files map[string]string) (*Result, string) {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, files)
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	return res, dir
}

// output runs a job where the workflow says it runs.
func output(t *testing.T, dir string, j config.Job, env ...string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", j.Run)
	cmd.Dir = filepath.Join(dir, filepath.FromSlash(j.Dir))
	cmd.Env = append(os.Environ(), env...)
	for k, v := range j.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("%s: %v\n%s\n%s", j.Name, err, out, j.Run)
	}
	return string(out)
}

func contain(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
}

func TestTheStepsOfALocalActionRun(t *testing.T) {
	res, dir := importProject(t, map[string]string{
		".github/workflows/ci.yml": `on: push
env: {TOP: top}
jobs:
  a:
    runs-on: ubuntu-latest
    defaults: {run: {working-directory: app}}
    steps:
      - {uses: actions/checkout@v7}
      - {uses: ./.github/actions/greet, id: g, env: {OUTER: "o'k"}, with: {Who: '${{ env.TOP }}', token: '${{ secrets.DEPLOY }}', at: '${{ github.workspace }}/app'}}
      - {run: 'echo after $FROM_ACTION in $(basename "$PWD")', if: steps.g.outcome == 'success'}
`,
		".github/actions/greet/action.yml": `inputs:
  who: {required: true}
  loud: {default: 'false'}
  token: {}
  at: {}
  unset: {}
runs:
  using: composite
  steps:
    - {uses: actions/setup-node@v6, with: {node-version: '22'}}
    - {run: 'echo "[${{ inputs.who }}] [$OUTER] [${{ env.OUTER }}] [${{ inputs.unset }}] in $(ls)"', shell: bash}
    - {run: echo LOUD, shell: bash, if: inputs.loud == 'true'}
    - {run: echo quiet, shell: bash, if: "inputs.loud != 'true'"}
    - {run: 'sh "${{ github.action_path }}/say.sh"; sh "$GITHUB_ACTION_PATH/say.sh"', shell: bash}
    - {run: 'echo "token=$T"; cat "${{ inputs.at }}/f.txt"', shell: bash, env: {T: '${{ inputs.token }}'}}
    - {uses: ./.github/actions/inner, with: {deep: '${{ inputs.who }}/${{ github.action_path }}'}}
    - {run: 'echo FROM_ACTION=set >> "$GITHUB_ENV"', shell: bash}
`,
		".github/actions/greet/say.sh":      "echo said\n",
		".github/actions/inner/action.yaml": "inputs: {deep: {}}\nruns: {using: composite, steps: [{run: 'echo \"deep ${{ inputs.deep }}\" | sed \"s|$GITHUB_WORKSPACE|ROOT|\"', shell: sh}]}\n",
		"app/f.txt":                         "file\n",
	})
	j := jobNamed(t, res, "gha:ci:a")
	out := output(t, dir, j, "DEPLOY=hunter")
	contain(t, out, "[top] [o'k] [o'k] [] in app", "quiet", "said\nsaid\n", "token=hunter\nfile\n", "deep top/ROOT/.github/actions/greet\n", "after set in app")
	if strings.Contains(out, "LOUD") {
		t.Errorf("a step whose condition is false ran:\n%s", out)
	}
	if j.Image != "node:22-slim" || !slices.Equal(j.Secrets, []string{"DEPLOY"}) {
		t.Errorf("image %q, secrets %v", j.Image, j.Secrets)
	}
	contain(t, reasons(res), "left out: if: inputs.loud == 'true' is false")
	if len(res.Unmapped) != 1 {
		t.Errorf("notes on what works:\n%s", reasons(res))
	}
}

func TestALocalActionThatIsNotImportedIsListed(t *testing.T) {
	deep := map[string]string{
		".github/workflows/ci.yml": `on: push
jobs:
  a:
    steps:
      - {uses: ./gone}
      - {uses: ./node}
      - {uses: ./self}
      - {uses: ./deep1}
      - {uses: ../out}
      - {uses: ./link}
      - {uses: ./ok, continue-on-error: true, timeout-minutes: 1, with: {other: x}}
      - {run: echo last}
`,
		"node/action.yml": "runs: {using: node24, main: x.js}\n",
		"self/action.yml": "runs: {using: composite, steps: [{uses: ./self}]}\n",
		"ok/action.yml":   "runs: {using: composite, steps: [{run: echo ok, shell: bash, weird: 1}]}\n",
	}
	for i := 1; i < 13; i++ {
		deep[fmt.Sprintf("deep%d/action.yml", i)] = fmt.Sprintf("runs: {using: composite, steps: [{run: 'echo at-%d-', shell: bash}, {uses: ./deep%d}]}\n", i, i+1)
	}
	dir := t.TempDir()
	testutil.Write(t, dir, deep)
	outside := t.TempDir()
	testutil.Write(t, outside, map[string]string{"action.yml": "runs: {using: composite, steps: [{run: echo outside, shell: bash}]}\n"})
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	contain(t, reasons(res), "./gone: it cannot be read", "./node: it runs with node24", "./self: it calls itself", "nested deeper than 10", "third-party action ../out", "./link: it cannot be read",
		"./ok: continue-on-error", "./ok: timeout-minutes", "./ok: with: other", "./ok: step 1: weird")
	run := jobNamed(t, res, "gha:ci:a").Run
	contain(t, run, "at-10-", "echo ok", "echo last")
	if strings.Contains(run, "at-11-") || strings.Contains(run, "outside") {
		t.Error(run)
	}
}

func TestTheJobsOfALocalWorkflowRun(t *testing.T) {
	res, dir := importProject(t, map[string]string{
		".github/workflows/ci.yml": `name: Main
on: pull_request
env: {NOT: passed}
jobs:
  first: {steps: [{run: echo first}]}
  tests:
    needs: first
    strategy: {matrix: {db: [pg, my]}}
    uses: ./.github/workflows/tests.yml
    with: {db: '${{ matrix.db }}', versions: '[1, 2]', quick: true, off: '${{ 1 == 2 }}'}
    secrets: {TOKEN: '${{ secrets.OURS }}'}
  last: {needs: tests, steps: [{run: echo last}]}
`,
		".github/workflows/tests.yml": `on:
  workflow_call:
    inputs:
      db: {type: string, required: true}
      versions: {type: string}
      quick: {type: boolean, default: false}
      off: {type: boolean, default: true}
      level: {type: number, default: 3}
      note: {type: string}
jobs:
  unit:
    strategy: {matrix: {v: '${{ fromJSON(inputs.versions) }}'}}
    steps:
      - {run: 'echo "db=${{ inputs.db }} v=${{ matrix.v }} level=${{ inputs.level }} note=[${{ inputs.note }}] [$NOT] $GITHUB_WORKFLOW ${{ github.job }} t=$T"', env: {T: '${{ secrets.TOKEN }}'}}
      - {run: echo slow, if: '!inputs.quick'}
      - {run: echo OFF, if: inputs.off}
      - {run: 'echo other', env: {O: '${{ secrets.MORE }}'}}
  after: {needs: unit, if: "inputs.db == 'pg'", steps: [{run: echo after}]}
`,
	})
	want := []string{"gha:ci:first", "gha:ci:last", "gha:ci:tests:my:unit:1", "gha:ci:tests:my:unit:2", "gha:ci:tests:pg:after", "gha:ci:tests:pg:unit:1", "gha:ci:tests:pg:unit:2"}
	if got := names(res); !slices.Equal(got, want) {
		t.Fatalf("%v\n%s", got, reasons(res))
	}
	j := jobNamed(t, res, "gha:ci:tests:pg:unit:2")
	out := output(t, dir, j, "OURS=hunter")
	contain(t, out, "db=pg v=2 level=3 note=[] [] Main unit t=hunter")
	if strings.Contains(out, "slow") || strings.Contains(out, "OFF") {
		t.Error("the inputs quick and off are not used in the conditions")
	}
	if !slices.Equal(j.Needs, []string{"gha:ci:first"}) || !slices.Equal(j.Secrets, []string{"OURS"}) || !slices.Equal(res.Secrets, []string{"OURS"}) {
		t.Errorf("needs %v, secrets %v, of all %v", j.Needs, j.Secrets, res.Secrets)
	}
	if got := jobNamed(t, res, "gha:ci:tests:pg:after").Needs; !slices.Equal(got, []string{"gha:ci:first", "gha:ci:tests:pg:unit:1", "gha:ci:tests:pg:unit:2"}) {
		t.Errorf("needs %v", got)
	}
	if got := jobNamed(t, res, "gha:ci:last").Needs; len(got) != 5 {
		t.Errorf("needs %v", got)
	}
	contain(t, reasons(res), "the secret MORE is not passed", "tests.yml : only other workflows call it", "tests.yml after: left out: if: inputs.db == 'pg'")
}

func TestAWorkflowCallThatIsNotFollowedIsListed(t *testing.T) {
	files := map[string]string{
		".github/workflows/ci.yml": `on: push
jobs:
  away: {uses: a/b/.github/workflows/x.yml@v1}
  gone: {uses: ./.github/workflows/gone.yml}
  plain: {uses: ./.github/workflows/plain.yml}
  loop: {uses: ./.github/workflows/loop.yml}
  odd: {uses: ./.github/workflows/needy.yml, with: {typo: 1}}
`,
		".github/workflows/plain.yml": "on: push\njobs: {p: {steps: [{run: echo p}]}}\n",
		".github/workflows/loop.yml":  "on: workflow_call\njobs: {l: {steps: [{run: echo l}]}, again: {uses: ./.github/workflows/loop.yml}}\n",
		".github/workflows/needy.yml": "on: {workflow_call: {inputs: {must: {type: string, required: true}}}}\njobs: {n: {steps: [{run: 'echo ${{ inputs.must }}'}]}}\n",
	}
	res, _ := importProject(t, files)
	contain(t, reasons(res), "away: reusable workflow call (a/b/", "gone: reusable workflow call (./.github/workflows/gone.yml): the file cannot be read", "plain: reusable workflow call (./.github/workflows/plain.yml): it has no on: workflow_call",
		"again: reusable workflow call (./.github/workflows/loop.yml): it calls itself", "with: typo is no input", "the input must of", "n: the command uses ${{ }}")
	if got := names(res); !slices.Equal(got, []string{"gha:ci:loop:l", "gha:ci:odd:n", "gha:plain:p"}) {
		t.Errorf("%v", got)
	}
}

// Two calls in each of ten files would be a thousand.
func TestCallsAreLimited(t *testing.T) {
	files := map[string]string{".github/workflows/ci.yml": "on: push\njobs: {a: {uses: ./.github/workflows/w1.yml}}\n"}
	for i := 1; i < 10; i++ {
		next := fmt.Sprintf("uses: ./.github/workflows/w%d.yml", i+1)
		files[fmt.Sprintf(".github/workflows/w%d.yml", i)] = "on: workflow_call\njobs: {a: {" + next + "}, b: {" + next + "}, c: {" + next + "}}\n"
	}
	res, _ := importProject(t, files)
	contain(t, reasons(res), "the workflows make more than 500 calls")
}

// Nobody calls it here, so it is imported by itself, with the defaults of its inputs.
func TestAWorkflowThatNobodyCallsStandsForItself(t *testing.T) {
	res := importFile(t, `on: {workflow_call: {inputs: {a: {type: string, default: preset}, b: {type: string}}}}
jobs: {j: {steps: [{run: 'echo ${{ inputs.a }}'}, {run: 'echo b${{ inputs.b }}'}]}}
`)
	contain(t, jobNamed(t, res, "gha:ci:j").Run, "echo preset")
	contain(t, reasons(res), "j: the command uses ${{ }}")
}

func TestInputsOfAStartByHand(t *testing.T) {
	const jobs = "jobs: {j: {steps: [{run: 'echo \"[${{ inputs.level || ''none'' }}]\"'}]}}\n"
	const byHand = "workflow_dispatch: {inputs: {level: {default: high}}}"
	for on, want := range map[string]string{"{" + byHand + "}": "[high]", "{pull_request: , " + byHand + "}": "[none]"} {
		contain(t, jobNamed(t, importFile(t, "on: "+on+"\n"+jobs), "gha:ci:j").Run, want)
	}
}

func TestExpressionsAreWorkedOut(t *testing.T) {
	p := picture{event: "pull_request", os: "Linux", matrix: values{"php": "8.4", "n": 3.0, "tags": list(`["a", "B"]`)}, steps: map[string]bool{},
		env: map[string]string{"App": "web"}, names: map[string]any{"inputs.on": true, "inputs.key": "${{ secrets.K }}", "inputs.far": "${{ vars.X }}"}}
	for in, want := range map[string]string{
		"a ${{ matrix.php }}-${{ env.App }} b": "a 8.4-web b",
		"${{ env.APP }}":                       "${{ env.APP }}", // on Linux names of variables differ in case
		"${{ inputs.key }}":                    "${{ secrets.K }}",
		"${{ inputs.far }}":                    "${{ inputs.far }}",
		"${{ inputs.key || 'x' }}":             "${{ inputs.key || 'x' }}",
		"${{ secrets.K }}":                     "${{ secrets.K }}",
		"${{ inputs.on && 'yes' || 'no' }}":    "yes",
		"${{ github.event_name }}":             "pull_request",
		"${{ github.ref }}":                    "${{ github.ref }}",
		"${{ github.ref == 'refs/heads/main' && 'prod' || 'dev' }}":                    "dev",
		"${{ format('v{0}-{1}-{{x}}', matrix.php, env.App) }}":                         "v8.4-web-{x}",
		"${{ format('{2}', 'a') }}":                                                    "${{ format('{2}', 'a') }}",
		"${{ join(matrix.tags, '+') }}":                                                "a+B",
		"${{ join(fromJSON('[1, true, \"x\"]')) }}":                                    "1,true,x",
		"${{ contains(fromJSON('[\"push\", \"PULL_REQUEST\"]'), github.event_name) }}": "true",
		"${{ contains(matrix.tags, 'b') }}":                                            "true",
		"${{ contains(matrix.tags, 'c') }}":                                            "false",
		"${{ fromJSON('{\"a\": 1}') }}":                                                "${{ fromJSON('{\"a\": 1}') }}",
		"${{ fromJSON('no') }}":                                                        "${{ fromJSON('no') }}",
		"${{ fromJSON('12') == 12 }}":                                                  "true",
		"${{ toJSON('a<\"b') }}":                                                       `"a<\"b"`,
		"${{ toJSON(matrix.n) }}":                                                      "3",
		"${{ hashFiles('x') }}":                                                        "${{ hashFiles('x') }}",
		"${{ github.workspace }}":                                                      "${{ github.workspace }}",
		"${{ vars.A || 'b' }}":                                                         "${{ vars.A || 'b' }}",
	} {
		if got := p.text(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	if p.truth("fromJSON('[]')") != yes || p.truth("matrix.tags == matrix.tags") == yes {
		t.Error("a list is true, and equals nothing")
	}
}

func TestVariablesInSteps(t *testing.T) {
	res := importFile(t, `on: push
env: {A: one, S: '${{ secrets.K }}', W: '${{ github.workspace }}/x', B: "${{ github.event_name }}"}
jobs:
  j:
    env: {A: two}
    steps:
      - {run: 'echo a=${{ env.A }} b=${{ env.B }} c=${{ env.C }}', env: {C: three}}
      - {run: 'echo "w=$W" "$RUNNER_TEMP" "${{ runner.temp }}"', working-directory: '${{ github.workspace }}'}
      - {run: echo yes, if: env.A == 'two'}
      - {run: echo never, if: env.A == 'one'}
      - {run: 'echo A=new >> "$GITHUB_ENV"'}
      - {run: 'echo late=${{ env.A }}'}
      - {run: echo maybe, if: env.A == 'one'}
      - {run: "echo '${{ github.workspace }}'"}
`)
	j := jobNamed(t, res, "gha:ci:j")
	out := output(t, t.TempDir(), j, "K=k")
	contain(t, out, "a=two b=push c=three", "/x ", "yes", "maybe")
	if strings.Contains(out, "never") || strings.Contains(j.Run, "late=two") || strings.Contains(out, "w=/x") {
		t.Errorf("%s\n%s", out, j.Run)
	}
	contain(t, reasons(res), "j: the command uses ${{ }}", "if: env.A == 'one' is not evaluated", "inside single quotes")
	if len(res.Unmapped) != 4 { // and the step that is left out
		t.Errorf("%s", reasons(res))
	}
}
