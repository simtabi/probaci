package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/plan"
)

// The tests are lines of `go test -json`: a passes, and b fails when it runs.
const tiaJob = `  - name: t
    kind: test
    tiers: [pre-push, full]
    parser: go-test
    run: |
      echo '{"Action":"pass","Package":"p","Test":"A"}'
      echo '{"Action":"fail","Package":"p","Test":"B"}'
      exit 1
    tia: |
      tr '\0' '\n' < "$PROBACI_OUT/changed.txt" | grep -qx ./a.go || exit 9
      echo '{"Action":"pass","Package":"p","Test":"A"}'
`

func TestAMissOfTIAIsSaidByTheNextWholeRun(t *testing.T) {
	t.Parallel()
	dir := needsRepo(t, tiaJob)
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	some := run(t, dir, "pre-push", func(r *plan.Request) { r.TIA = true })
	j := job(some.Record, "t")
	if some.Code != exitcode.Pass || !some.Record.Selection.TIA || !some.Record.Selection.Partial || len(j.Tests) != 1 || !strings.Contains(j.Selected, "1 changed file") {
		t.Fatalf("exit %s, %+v, %+v", some.Code.Name(), some.Record.Selection, j)
	}
	all := run(t, dir, "pre-push", nil)
	j = job(all.Record, "t")
	if all.Code == exitcode.Pass || j.Selected != "" || !strings.Contains(strings.Join(j.Warnings, "\n"), "did not choose 1 of the failed test(s) in run "+some.Record.ID) {
		t.Fatalf("exit %s, %+v", all.Code.Name(), j)
	}
}
