package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// wsHead runs jobs one at a time, in the order they are written.
// A wide budget: on a loaded computer the 30 s of pre-commit cancel the jobs of a test.
const wsHead = "version: 1\nproject: demo\nrunner: {isolation: host, parallel: 1WORKSPACE}\ntiers: {pre-commit: {budget: 10m}}\n"

// A job that rewrites a script, adds a file or deletes one must not change what a
// later job of the same run tests.
func TestAJobCannotChangeWhatALaterJobTests(t *testing.T) {
	t.Parallel()
	for workspace, want := range map[string]string{"": report.StatusFail, ", workspace: isolated": report.StatusFail, ", workspace: shared": report.StatusPass} {
		dir := testutil.Repo(t, map[string]string{
			"check.sh": "test ! -e planted && test -e kept || exit 0\nexit 1\n", "kept": "x\n",
			config.FileName: strings.Replace(wsHead, "WORKSPACE", workspace, 1) + `jobs:
  - {name: first, kind: lint, tiers: [pre-commit], run: "echo 'exit 0' > check.sh; echo x > planted; rm kept"}
  - {name: later, kind: lint, tiers: [pre-commit], run: "sh ./check.sh"}
`})
		res := run(t, dir, "pre-commit", nil)
		if j := job(res.Record, "first"); j.Status != report.StatusPass {
			t.Fatalf("first: %+v", j)
		}
		if j := job(res.Record, "later"); j.Status != want {
			t.Errorf("runner%s: later is %s, want %s", workspace, j.Status, want)
		}
		if left, _ := os.ReadDir(filepath.Join(res.Record.Dir, "workspaces")); len(left) != 0 {
			t.Errorf("%d workspaces left behind", len(left))
		}
	}
}

// Dependencies are installed once and every job sees them.
func TestEveryJobSeesTheInstall(t *testing.T) {
	t.Parallel()
	testutil.RequireListen(t)
	counter := filepath.Join(t.TempDir(), "installs")
	dir := testutil.Repo(t, map[string]string{"a.txt": "a\n", config.FileName: strings.Replace(wsHead, "WORKSPACE", "", 1) + `jobs:
  - {name: a, kind: lint, tiers: [pre-commit], install: "echo x >> '` + counter + `'; mkdir -p deps/bin; echo hi > deps/lib; ln -s ../lib deps/bin/l", run: "grep -q hi deps/bin/l && rm -r deps"}
  - {name: b, kind: lint, tiers: [pre-commit], install: "echo x >> '` + counter + `'; mkdir -p deps/bin; echo hi > deps/lib; ln -s ../lib deps/bin/l", run: "grep -q hi deps/bin/l"}
`})
	res := run(t, dir, "pre-commit", nil)
	for _, n := range []string{"a", "b"} {
		if j := job(res.Record, n); j.Status != report.StatusPass {
			t.Errorf("%s: %+v", n, j)
		}
	}
	if b, _ := os.ReadFile(counter); strings.Count(string(b), "x") != 1 {
		t.Errorf("installed %d times", strings.Count(string(b), "x"))
	}
}

// A report, coverage file or model output that came with the project says nothing
// about this run. Written again, even with the same content, it counts.
func TestOnlyReportsOfThisRunCount(t *testing.T) {
	t.Parallel()
	const junit = `<testsuites><testsuite name="s"><testcase name="t"/></testsuite></testsuites>`
	files := map[string]string{
		"r.xml": junit, "coverage.out": "mode: set\nx.go:1.1,2.2 1 1\n",
		"out/a.json": `{"ok":true}`, "goldens/a.json": `{"ok":true}`,
	}
	for _, workspace := range []string{"", ", workspace: shared"} {
		for script, want := range map[string]string{
			"'true'": report.StatusFail,
			"for f in r.xml coverage.out out/a.json; do cp $f x; cat x > $f; done; rm x": report.StatusPass,
		} {
			files[config.FileName] = strings.Replace(wsHead, "WORKSPACE", workspace, 1) + `coverage: {min: 80, report: coverage.out, format: go}
ai: {mode: offline, goldens: {outputs: out, expect: goldens}}
jobs:
  - {name: t, kind: test, tiers: [pre-commit], parser: junit, junit: r.xml, run: ` + script + `}
  - {name: cov, kind: coverage, tiers: [pre-commit], builtin: coverage}
  - {name: gold, kind: golden, tiers: [pre-commit], builtin: golden}
`
			res := run(t, testutil.Repo(t, files), "pre-commit", nil)
			for _, n := range []string{"t", "cov", "gold"} {
				if j := job(res.Record, n); j.Status != want {
					t.Errorf("runner%s, %s: %s is %s (%s), want %s", workspace, script, n, j.Status, j.Reason, want)
				}
			}
		}
	}
}

func TestAReportWithoutTestsIsPointedOut(t *testing.T) {
	t.Parallel()
	for cases, want := range map[string]int{"": 1, `<testcase name="t"/>`: 0} {
		dir := testutil.Repo(t, map[string]string{"in.txt": `<testsuites><testsuite name="s">` + cases + `</testsuite></testsuites>`,
			config.FileName: strings.Replace(wsHead, "WORKSPACE", "", 1) + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], parser: junit, junit: r.xml, run: cp in.txt r.xml}\n"})
		if j := job(run(t, dir, "pre-commit", nil).Record, "t"); j.Status != report.StatusPass || len(j.Warnings) != want {
			t.Errorf("%q: %s, warnings %q", cases, j.Status, j.Warnings)
		}
	}
}

// Every setting refuses the call and records it. They differ in what the run says,
// and none depends on the config having an egress job.
func TestAPaidCallIsJudgedByTheEgressSetting(t *testing.T) {
	t.Parallel()
	testutil.RequireListen(t)
	if _, err := os.Stat("/usr/bin/curl"); err != nil {
		t.Fatal("this test calls curl")
	}
	for setting, want := range map[string]struct {
		code     exitcode.Code
		warnings int
	}{"fail": {exitcode.Guardrail, 0}, "warn": {exitcode.Pass, 1}, "block": {exitcode.Pass, 0}} {
		dir := testutil.Repo(t, map[string]string{"a.txt": "a\n", config.FileName: strings.Replace(wsHead, "WORKSPACE", "", 1) + "ai: {mode: offline, egress: " + setting + "}\njobs:\n" +
			"  - {name: call, kind: lint, tiers: [pre-commit], network: registry, run: '/usr/bin/curl -s -o /dev/null https://api.openai.com/v1/models || true'}\n"})
		res := run(t, dir, "pre-commit", nil)
		refused := 0
		for _, ev := range res.Record.Egress {
			if ev.Paid && !ev.Allowed {
				refused++
			}
		}
		if refused != 1 {
			t.Fatalf("%s: the call was not refused and recorded: %+v", setting, res.Record.Egress)
		}
		if j := job(res.Record, "egress"); res.Code != want.code || len(j.Warnings) != want.warnings {
			t.Errorf("%s: exit %s, warnings %q", setting, res.Code.Name(), j.Warnings)
		}
	}
}

// With one shared folder a job may merge what others wrote, and the last state counts.
func TestInASharedFolderTheMergedReportCounts(t *testing.T) {
	t.Parallel()
	dir := testutil.Repo(t, map[string]string{"a.txt": "a\n", config.FileName: strings.Replace(wsHead, "WORKSPACE", ", workspace: shared", 1) + `coverage: {min: 80, report: coverage.out, format: go}
ai: {mode: offline, goldens: {outputs: out, expect: goldens}}
jobs:
  - {name: unit, kind: test, tiers: [pre-commit], run: "printf 'mode: set\\nx.go:1.1,2.2 1 1\\nx.go:3.1,4.2 1 0\\n' > coverage.out; mkdir out; echo '{\"n\":1}' > out/a.json"}
  - {name: merge, kind: test, tiers: [pre-commit], run: "printf 'mode: set\\nx.go:1.1,2.2 1 1\\nx.go:3.1,4.2 1 1\\n' > coverage.out; echo '{\"n\":2}' > out/a.json"}
  - {name: cov, kind: coverage, tiers: [pre-commit], builtin: coverage}
  - {name: gold, kind: golden, tiers: [pre-commit], builtin: golden}
`, "goldens/a.json": `{"n":2}`})
	res := run(t, dir, "pre-commit", nil)
	for _, n := range []string{"unit", "merge", "cov", "gold"} {
		if j := job(res.Record, n); j.Status != report.StatusPass {
			t.Errorf("%s: %+v", n, j)
		}
	}
}

func TestReadOnlyFoldersAreRemovedWithTheRun(t *testing.T) {
	t.Parallel()
	dir := testutil.Repo(t, map[string]string{"a.txt": "a\n", config.FileName: strings.Replace(wsHead, "WORKSPACE", "", 1) +
		"jobs:\n  - {name: t, kind: lint, tiers: [pre-commit], run: 'mkdir -p cache/mod/x && echo a > cache/mod/x/f && chmod 555 cache/mod/x cache/mod'}\n"})
	res := run(t, dir, "pre-commit", nil)
	if j := job(res.Record, "t"); j.Status != report.StatusPass {
		t.Fatalf("%+v", j)
	}
	if left, _ := os.ReadDir(filepath.Join(res.Record.Dir, "workspaces")); len(left) != 0 {
		t.Errorf("%d workspaces left behind", len(left))
		_ = filepath.WalkDir(res.Record.Dir, func(p string, d os.DirEntry, _ error) error { return os.Chmod(p, 0o755) })
	}
}
