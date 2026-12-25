package gitx

import (
	"path/filepath"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestTheShellOfGitForWindowsIsFoundFromItsPrograms(t *testing.T) {
	root := t.TempDir()
	testutil.Write(t, root, map[string]string{"Git/bin/sh.exe": "", "Git/mingw64/libexec/git-core/git.exe": "", "Other/mingw64/libexec/git-core/git.exe": ""})
	programs := func(name string) string {
		return filepath.ToSlash(filepath.Join(root, name, "mingw64", "libexec", "git-core"))
	}
	if got, want := shellOfGit(programs("Git")), filepath.Join(root, "Git", "bin", "sh.exe"); got != want {
		t.Errorf("%q, want %q", got, want)
	}
	for _, none := range []string{programs("Other"), ""} {
		if got := shellOfGit(none); got != "" {
			t.Errorf("%q: %q", none, got)
		}
	}
}

func TestThisMachineHasAShell(t *testing.T) {
	if sh, err := Shell(); err != nil || !filepath.IsAbs(sh) {
		t.Errorf("%q %v", sh, err)
	}
}
