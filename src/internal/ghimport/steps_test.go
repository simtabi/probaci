package ghimport

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// importOne imports a workflow with the given steps and runs the resulting script.
func importOne(t *testing.T, steps string) (*Result, string, error) {
	t.Helper()
	dir := t.TempDir()
	wf := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wf, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "on: push\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n" + steps
	if err := os.WriteFile(filepath.Join(wf, "ci.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Import(dir)
	if err != nil || len(res.Jobs) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(filepath.Join(work, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", res.Jobs[0].Run)
	cmd.Dir = work
	cmd.Env = os.Environ()
	for k, v := range res.Jobs[0].Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	return res, string(out), err
}

func TestStepsBehaveAsOnGitHub(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, steps, want, not string }{
		{"a directory change stays in its step", "      - run: cd sub\n      - run: basename \"$PWD\"\n", "work", "sub"},
		{"a variable stays in its step", "      - run: X=leaked\n      - run: echo \"[$X]\"\n", "[]", "leaked"},
		{"env stays in its step", "      - run: echo \"one=$V\"\n        env: {V: a}\n      - run: echo \"two=$V\"\n", "one=a\ntwo=\n", "two=a"},
		{"each step gets its own env", "      - run: echo \"one=$V\"\n        env: {V: a}\n      - run: echo \"two=$V\"\n        env: {V: b}\n", "one=a\ntwo=b", ""},
		{"continue-on-error", "      - run: exit 3\n        continue-on-error: true\n      - run: echo reached\n", "reached", ""},
		{"an exit does not skip later steps", "      - run: exit 0\n      - run: echo reached\n", "reached", ""},
		{"a later step reads GITHUB_ENV", "      - run: echo \"V=a b\" >> \"$GITHUB_ENV\"\n      - run: echo \"[$V]\"\n", "[a b]", ""},
		{"GITHUB_ENV with several lines", "      - run: printf 'V<<END\\none=1\\ntwo\\nEND\\nW=3\\n' >> \"$GITHUB_ENV\"\n      - run: echo \"[$V][$W]\"\n", "[one=1\ntwo][3]", ""},
		{"the names GitHub gives the run", "      - run: echo \"$GITHUB_ACTIONS $GITHUB_JOB $GITHUB_WORKFLOW\"\n", "true t .github/workflows/ci.yml", ""},
		{"a script reads the names too", "      - run: printf 'echo \"[$%s_ACTIONS][$%s_TEMP]\" >&2; echo x=1 >> \"$%s_OUTPUT\"' GITHUB RUNNER GITHUB > t.sh\n      - run: sh ./t.sh\n", "[true][/", ""},
		{"a script writes GITHUB_ENV and GITHUB_PATH", "      - run: printf 'echo V=set >> \"$%s_ENV\"; echo /added >> \"$%s_PATH\"' GITHUB GITHUB > t.sh\n      - run: sh ./t.sh\n      - run: echo \"[$V][${PATH%%:*}]\"\n", "[set][/added]", ""},
		{"no newline at the end", "      - run: printf Z=1 >> \"$GITHUB_ENV\"; printf /added >> \"$GITHUB_PATH\"\n      - run: echo \"[$Z][${PATH%%:*}]\"\n", "[1][/added]", ""},
		{"a name no variable can have", "      - run: printf 'a-b=1\\nW=2\\n' >> \"$GITHUB_ENV\"\n      - run: echo \"[$W]\"\n", "[2]", ""},
		{"names the script could use itself", "      - run: for n in line name end value step limit; do echo \"$n=mine\"; done >> \"$GITHUB_ENV\"\n      - run: echo A=1 >> \"$GITHUB_ENV\"\n        timeout-minutes: 1\n      - run: echo \"[$line$name$end$value$step$limit$A]\"\n", "[minemineminemineminemine1]", ""},
		{"GITHUB_PATH", "      - run: echo /added >> \"$GITHUB_PATH\"\n      - run: echo \"${PATH%%:*}\"\n", "/added", ""},
		{"GITHUB_OUTPUT is a file", "      - run: echo \"x=1\" >> \"$GITHUB_OUTPUT\"\n      - run: echo reached\n", "reached", ""},
		{"the workspace is the checkout", "      - run: basename \"$GITHUB_WORKSPACE\"\n", "work", ""},
		{"quotes survive", "      - run: echo \"it's $V\"\n        env: {V: \"o'k\"}\n", "it's o'k", ""},
		{"working-directory", "      - run: basename \"$PWD\"\n        working-directory: sub\n", "sub", ""},
		{"a step for failures is left out", "      - run: echo first\n      - run: echo cleanup\n        if: failure()\n", "first", "cleanup"},
		{"!cancelled() runs", "      - run: echo reached\n        if: ${{ !cancelled() }}\n", "reached", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, out, err := importOne(t, tc.steps)
			if err != nil || !strings.Contains(out, tc.want) || tc.not != "" && strings.Contains(out, tc.not) {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}

func TestAChangedWorkflowIsNoticed(t *testing.T) {
	const one = "on: push\njobs:\n  a:\n    steps: [{run: 'echo a'}]\n"
	had := importFile(t, one).Jobs
	had[0].Run = "export MINE=1\n" + had[0].Run
	had = append(had, config.Job{Name: "lint", Run: "true"})
	for name, c := range map[string]struct{ text, want string }{
		"the same":      {one, ""},
		"other steps":   {strings.ReplaceAll(one, "echo a", "echo b"), "gha:ci:a (other steps)"},
		"new job":       {one + "  b:\n    steps: [{run: 'false'}]\n", "gha:ci:b (new)"},
		"other env":     {strings.ReplaceAll(one, "steps:", "env: {V: b}\n    steps:"), "gha:ci:a (other settings)"},
		"other limit":   {strings.ReplaceAll(one, "steps:", "timeout-minutes: 7\n    steps:"), "gha:ci:a (other settings)"},
		"one step more": {strings.ReplaceAll(one, "'echo a'}", "'echo a'}, {run: 'echo b'}"), "gha:ci:a (other steps)"},
		"renamed":       {strings.ReplaceAll(one, "  a:", "  c:"), "gha:ci:a (gone), gha:ci:c (new)"},
	} {
		now := importFile(t, c.text)
		if got := strings.Join(now.Changed(had), ", "); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if got := now.Changed(had[1:]); len(got) != 0 {
			t.Errorf("%s: a configuration that left the workflow out: %q", name, got)
		}
	}
}

// What config migrate and the advice of init change is not a change of the workflow.
func TestAShorterTimeoutAndAnImageSetByHandAreNoChange(t *testing.T) {
	now := importFile(t, "on: push\njobs:\n  a:\n    timeout-minutes: 30\n    container: {image: 'x:1', options: --cpus 1}\n    steps: [{run: 'echo a'}]\n")
	mine := slices.Clone(now.Jobs)
	mine[0].Timeout, mine[0].Image = "60s", "mine"
	if got := now.Changed(mine); len(got) != 0 {
		t.Error(got)
	}
	if got := importFile(t, "on: push\njobs:\n  a:\n    steps: [{run: 'echo a'}]\n").Changed(mine); len(got) != 0 {
		t.Errorf("a limit where the workflow has none: %q", got)
	}
	mine[0].Timeout = "31m"
	if got := now.Changed(mine); len(got) != 1 {
		t.Errorf("a workflow that allows less now: %q", got)
	}
}

func TestAStepTakenOutOfAWorkflowIsNoticed(t *testing.T) {
	const three = "on: push\njobs:\n  a:\n    steps: [{run: 'echo a'}, {run: 'echo b'}, {run: 'echo c'}]\n"
	now := importFile(t, strings.ReplaceAll(three, ", {run: 'echo c'}", ""))
	if got := strings.Join(now.Changed(importFile(t, three).Jobs), ", "); got != "gha:ci:a (other steps)" {
		t.Error(got)
	}
}

func TestAFailingStepStopsTheJob(t *testing.T) {
	_, out, err := importOne(t, "      - run: |\n          false\n          echo later-line\n      - run: echo later-step\n")
	if err == nil || strings.Contains(out, "later") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestDirectoriesStartAtTheRoot(t *testing.T) {
	for dir, want := range map[string]string{"": ".", "app": "..", "app/web/": "../.."} {
		if got := toRoot(dir); got != want {
			t.Errorf("%q: %q, want %q", dir, got, want)
		}
	}
}

func TestWhatAStepLosesIsReported(t *testing.T) {
	for name, steps := range map[string]string{
		"if:":             "      - run: echo x\n        if: github.ref == 'refs/heads/main'\n",
		"timeout-minutes": "      - run: echo x\n        timeout-minutes: ${{ inputs.t }}\n",
	} {
		res, _, _ := importOne(t, steps)
		found := false
		for _, u := range res.Unmapped {
			found = found || strings.Contains(u.Reason, name)
		}
		if !found {
			t.Errorf("%s is dropped without a word: %+v", name, res.Unmapped)
		}
	}
}

func TestASecretInAStepsEnvIsDeclared(t *testing.T) {
	res, _, _ := importOne(t, "      - run: deploy\n        env: {TOKEN: '${{ secrets.DEPLOY }}'}\n")
	if len(res.Jobs[0].Secrets) != 1 || res.Jobs[0].Secrets[0] != "DEPLOY" {
		t.Errorf("secrets %v, run %q, env %v", res.Jobs[0].Secrets, res.Jobs[0].Run, res.Jobs[0].Env)
	}
}

// importJobs imports one workflow whose jobs: section is given.
func importJobs(t *testing.T, jobs string) (map[string]string, map[string]string, string) {
	t.Helper()
	dir := t.TempDir()
	wf := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wf, "ci.yml"), []byte("on: push\njobs:\n"+jobs), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	runs, images, reasons := map[string]string{}, map[string]string{}, ""
	for _, j := range res.Jobs {
		runs[strings.TrimPrefix(j.Name, "gha:ci:")], images[strings.TrimPrefix(j.Name, "gha:ci:")] = j.Run, j.Image
	}
	for _, u := range res.Unmapped {
		reasons += u.Job + ": " + u.Reason + "\n"
	}
	return runs, images, reasons
}

func TestOneOddJobDoesNotLoseTheOthers(t *testing.T) {
	runs, _, reasons := importJobs(t, "  a:\n    strategy: {matrix: '${{ fromJSON(needs.x.outputs.m) }}'}\n    steps: [{run: echo a}]\n  b:\n    steps: [{run: echo b}]\n  c:\n    steps: {not: a list}\n")
	if len(runs) != 2 || !strings.Contains(reasons, "a: the matrix is computed") || !strings.Contains(reasons, "c: cannot be read") {
		t.Errorf("%v\n%s", runs, reasons)
	}
}

// The first value, and since the whole matrix is imported, every other one too.
func TestTheFirstMatrixValueIsUsed(t *testing.T) {
	runs, images, reasons := importJobs(t, "  a:\n    timeout-minutes: '${{ matrix.t }}'\n    strategy: {matrix: {node: [22, 24], t: [5]}}\n    steps: [{run: 'echo v${{ matrix.node }}'}]\n"+
		"  b:\n    strategy: {matrix: {include: [{dir: one}, {dir: two}]}}\n    steps: [{run: 'echo ${{ matrix.dir }}'}]\n"+
		"  c:\n    steps: [{uses: golangci/golangci-lint-action@v9}]\n"+
		"  d:\n    steps: [{run: \"echo '${{ format('{0}', github.sha) }}'\"}]\n")
	if !strings.Contains(runs["a:22-5"], "echo v22") || !strings.Contains(runs["a:24-5"], "echo v24") || !strings.Contains(runs["b:one"], "echo one") || !strings.Contains(runs["b:two"], "echo two") {
		t.Errorf("%v", runs)
	}
	if images["c"] != "golang" || !strings.Contains(reasons, "c: golangci-lint is not in the golang image") {
		t.Errorf("the linter's image: %q\n%s", images["c"], reasons)
	}
	if strings.Contains(runs["d"], "{{") || strings.Contains(runs["d"], "}}") {
		t.Errorf("an expression with braces is left over: %s", runs["d"])
	}
}

func TestASecretInSingleQuotesIsReported(t *testing.T) {
	for run, want := range map[string]bool{
		`curl -d '{"k": "${{ secrets.K }}"}' x`:                          true,
		`curl -d "${{ secrets.K }}" x`:                                   false,
		`curl -H 'A: b' -d ${{ secrets.K }} 'c'`:                         false,
		`echo "it's ${{ secrets.K }}" 'x'`:                               false,
		"cat > f <<'EOF'\n          t=${{ secrets.K }}\n          EOF\n": true,
		"cat > f <<EOF\n          it's here\n          t=${{ secrets.K }}\n          EOF\n          echo 'x'\n": false,
		"cat <<'A' <<B\n          1\n          A\n          ${{ secrets.K }}\n          B\n":                    false,
		"n=$(( 1<<2 ))\n          curl -d '${{ secrets.K }}' x\n":                                               true,
		"echo \"$(printf '%s' '${{ secrets.K }}')\"\n":                                                          true,
		"echo \"$(printf '%s' \"${{ secrets.K }}\")\" 'x'\n":                                                    false,
		"echo \"`curl -d '${{ secrets.K }}'`\"\n":                                                               true,
		"echo \"`curl -d ${{ secrets.K }}`\" 'x'\n":                                                             false,
		"echo \"$(case $x in a) echo '${{ secrets.K }}' ;; esac)\"\n":                                           true,
		"echo \"$(case $x in a) echo ${{ secrets.K }} ;; b|c) : ;; esac)\" 'x'\n":                               false,
		"n=$((\n          1 << 2 ))\n          curl -d '${{ secrets.K }}' x\n":                                  true,
		"echo $'it\\'s ${{ secrets.K }}'\n":                                                                     true,
		"echo $'it\\'s' ${{ secrets.K }} 'x'\n":                                                                 false,
		"cat > f <<'END-1'\n          t=${{ secrets.K }}\n          END-1\n":                                    true,
		"cat > f <<END-1\n          it's ${{ secrets.K }}\n          END-1\n          echo 'x'\n":               false,
		"# don't\n          echo ${{ secrets.K }} # isn't\n":                                                    false,
	} {
		_, _, reasons := importJobs(t, "  a:\n    steps:\n      - run: |\n          "+run+"\n")
		if got := strings.Contains(reasons, "single quotes"); got != want {
			t.Errorf("%s: reported %v, want %v\n%s", run, got, want, reasons)
		}
	}
}

func TestADownloadFromAnotherJobIsReported(t *testing.T) {
	res, _, err := importOne(t, "      - uses: actions/download-artifact@v5\n      - uses: actions/upload-artifact@v5\n      - run: 'true'\n")
	if err != nil || len(res.Unmapped) != 1 || !strings.Contains(res.Unmapped[0].Reason, "files from another job") {
		t.Errorf("%v %+v", err, res.Unmapped)
	}
}

// importFile imports one whole workflow file.
func importFile(t *testing.T, text string) *Result {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": text})
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
