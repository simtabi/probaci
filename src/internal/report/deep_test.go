package report_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestReportsAtAnyDepth(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"target/r/a.xml": "", "core/target/r/b.xml": "", "x/y/target/r/c.xml": "", "x/target/other/d.xml": "", "x/target/r/e.txt": "", "node_modules/target/r/f.xml": ""})
	var got []string
	for _, f := range report.ExpandReports(dir, []string{"**/target/r/*.xml"}) {
		r, _ := filepath.Rel(dir, f)
		got = append(got, filepath.ToSlash(r))
	}
	if want := []string{"core/target/r/b.xml", "target/r/a.xml", "x/y/target/r/c.xml"}; !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}
