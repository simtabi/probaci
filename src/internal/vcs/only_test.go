package vcs_test

import (
	"path/filepath"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
	"github.com/simtabi/local-ci/src/internal/vcs"
)

func TestOnlyTheNamedSystemIsLookedFor(t *testing.T) {
	outer, _ := filepath.EvalSymlinks(t.TempDir())
	testutil.Write(t, outer, map[string]string{".svn/wc.db": "", "inner/.hg/requires": ""})
	inner := filepath.Join(outer, "inner")
	t.Cleanup(func() { vcs.Only = "" })
	for only, want := range map[string]*vcs.Checkout{
		"":    {System: "hg", Root: inner, CanExport: true},
		"svn": {System: "svn", Root: outer, CanExport: true},
		"bzr": nil,
	} {
		vcs.Only = only
		got := vcs.Detect(inner)
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("only %q: %+v, want %+v", only, got, want)
		}
	}
}
