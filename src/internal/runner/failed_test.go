package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/plan"
)

// A stand-in for go writes the lines of `go test -json`, and what it was asked, to a file
// beside the project. TestB fails until the file "fixed" is there.
const failedJob = `  - {name: t, kind: test, tiers: [pre-push, full], parser: go-test, env: {PATH: %BIN%}, run: 'go test -json ./...'}
`

const goStandIn = `#!/bin/sh
echo "$*" >> "$(dirname "$0")/asked"
case "$*" in *-run*) [ -f renamed ] && exit 0 ;; *) echo '{"Action":"pass","Package":"x.io/p","Test":"TestA"}' ;; esac
if [ -f fixed ]; then echo '{"Action":"pass","Package":"x.io/p","Test":"TestB"}'; exit 0; fi
echo '{"Action":"fail","Package":"x.io/p","Test":"TestB"}'
exit 1
`

func TestOnlyFailedNamesTheTestsAndFallsBackToAll(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(goStandIn), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := needsRepo(t, strings.Replace(failedJob, "%BIN%", "'"+bin+":/usr/bin:/bin'", 1))
	asked := func() string {
		b, err := os.ReadFile(filepath.Join(bin, "asked"))
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(bin, "asked"))
		return string(b)
	}
	touch := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first := run(t, dir, "pre-push", nil)
	if first.Code != exitcode.CheckFailed || asked() != "test -json ./...\n" {
		t.Fatalf("exit %s, %+v", first.Code.Name(), job(first.Record, "t"))
	}
	again := func(r *plan.Request) { r.OnlyFailed, r.Last = true, first.Record }
	touch("fixed")
	res := run(t, dir, "pre-push", again)
	j := job(res.Record, "t")
	if res.Code != exitcode.Pass || !res.Record.Selection.Partial || j.Attempts != 1 || !strings.Contains(j.Selected, "only the 1 test(s) that failed in run "+first.Record.ID) {
		t.Errorf("exit %s, %+v", res.Code.Name(), j)
	}
	if got := asked(); got != "test -run ^(TestB)$ -json x.io/p\n" {
		t.Errorf("asked %q", got)
	}
	touch("renamed") // now the choice finds no test, which a tool takes for a pass
	res = run(t, dir, "pre-push", again)
	if j = job(res.Record, "t"); res.Code != exitcode.Pass || len(j.Tests) != 2 || !strings.Contains(j.Selected, "every test") {
		t.Errorf("exit %s, %+v", res.Code.Name(), j)
	}
	if got := asked(); !strings.HasSuffix(got, "\ntest -json ./...\n") {
		t.Errorf("asked %q", got)
	}
}
