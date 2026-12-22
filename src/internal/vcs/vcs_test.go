package vcs_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
	"github.com/simtabi/local-ci/src/internal/vcs"
)

func sh(t *testing.T, dir, script string) {
	t.Helper()
	cmd := exec.Command("sh", "-ec", script)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
}

// commit makes a checkout with a (text "committed"), sub/s and an executable x.sh.
var commit = map[string]string{
	"git":    `git init -q -b main . && git add -A && git -c user.name=T -c user.email=t@example.com -c commit.gpgsign=false commit -qm base`,
	"hg":     `hg init . && hg add -q && hg commit -q -u t -m base`,
	"svn":    `svnadmin create "$REPO" && svn checkout -q "file://$REPO" . && svn add -q a sub x.sh && svn commit -q -m base && svn update -q`,
	"fossil": `fossil init "$REPO" >/dev/null && fossil open --keep "$REPO" >/dev/null && fossil add . >/dev/null && fossil commit -m base --user-override t --no-warnings >/dev/null`,
	"bzr":    `bzr init -q && bzr whoami --branch "T <t@example.com>" && bzr add -q && bzr commit -q -m base`,
}

var addNew = map[string]string{"git": "git add new", "hg": "hg add -q new", "svn": "svn add -q new", "fossil": "fossil add new >/dev/null", "bzr": "bzr add -q new"}

func TestExportHoldsOnlyWhatIsCommitted(t *testing.T) {
	ran := 0
	for system, script := range commit {
		t.Run(system, func(t *testing.T) {
			if _, err := exec.LookPath(system); err != nil {
				t.Logf("%s is not installed; TestCommandsOfSystemsNotInstalled covers its command", system)
				return
			}
			testutil.Isolate(t)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("BRZ_LOG", os.DevNull)
			t.Setenv("REPO", filepath.Join(t.TempDir(), "repo"))
			dir := t.TempDir()
			testutil.Write(t, dir, map[string]string{"a": "committed", "sub/s": "1", "x.sh": "#!/bin/sh\n"})
			if err := os.Chmod(filepath.Join(dir, "x.sh"), 0o755); err != nil {
				t.Fatal(err)
			}
			sh(t, dir, script)
			co := vcs.Detect(filepath.Join(dir, "sub"))
			if co == nil || co.System != system || !co.CanExport {
				t.Fatalf("from a subfolder: %+v", co)
			}
			if dirty, err := co.Dirty(context.Background()); err != nil || dirty {
				t.Errorf("a clean checkout: dirty %v, %v", dirty, err)
			}
			testutil.Write(t, dir, map[string]string{"a": "edited", "new": "1", "untracked": "1"})
			sh(t, dir, addNew[system])
			if dirty, err := co.Dirty(context.Background()); err != nil || !dirty {
				t.Errorf("an edited checkout: dirty %v, %v", dirty, err)
			}

			dest := t.TempDir()
			rev, err := co.Export(context.Background(), dest)
			if err != nil || rev == "" || strings.ContainsAny(rev, " \n+") {
				t.Fatalf("revision %q, %v", rev, err)
			}
			var got []string
			_ = filepath.WalkDir(dest, func(p string, d os.DirEntry, _ error) error {
				if !d.IsDir() {
					rel, _ := filepath.Rel(dest, p)
					got = append(got, filepath.ToSlash(rel))
				}
				return nil
			})
			sort.Strings(got)
			if strings.Join(got, " ") != "a sub/s x.sh" {
				t.Errorf("exported %v", got)
			}
			if b, _ := os.ReadFile(filepath.Join(dest, "a")); string(b) != "committed" {
				t.Errorf("a is %q", b)
			}
			if fi, err := os.Stat(filepath.Join(dest, "x.sh")); err != nil || system != "svn" && fi.Mode()&0o100 == 0 {
				t.Errorf("x.sh lost its executable bit: %v %v", fi, err)
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "a")); string(b) != "edited" {
				t.Errorf("the checkout was changed: a is %q", b)
			}
			ran++
		})
	}
	if ran == 0 {
		t.Fatal("no version-control system is installed, not even git")
	}
}

// A stand-in program records its arguments, for systems a machine lacks.
func TestCommandsOfSystemsNotInstalled(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(filepath.Join(bin, "sl"), []byte("#!/bin/sh\necho \"$@\" >> \""+log+"\"\n[ \"$1\" = id ] && echo abc123\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir, dest := t.TempDir(), t.TempDir()
	testutil.Write(t, dir, map[string]string{".sl/x": ""})
	rev, err := vcs.Detect(dir).Export(context.Background(), dest)
	if err != nil || rev != "abc123" {
		t.Fatalf("%q %v", rev, err)
	}
	b, _ := os.ReadFile(log)
	if want := "id -i -r .\narchive --config ui.archivemeta=False --type files -r abc123 " + dest + "\n"; string(b) != want {
		t.Errorf("ran:\n%swant:\n%s", b, want)
	}
}

func TestSystemsThatAreOnlyDetected(t *testing.T) {
	for file, system := range map[string]string{".p4config": "p4", "P4CONFIG": "p4", "CVS/Root": "cvs"} {
		dir := t.TempDir()
		testutil.Write(t, dir, map[string]string{file: ""})
		co := vcs.Detect(dir)
		if co == nil || co.System != system || co.CanExport {
			t.Fatalf("%s: %+v", file, co)
		}
		if _, err := co.Export(context.Background(), t.TempDir()); err == nil || !strings.Contains(err.Error(), system) || !strings.Contains(err.Error(), "--committed") {
			t.Errorf("%s: %v", system, err)
		}
	}
	if co := vcs.Detect(t.TempDir()); co != nil {
		t.Errorf("no checkout: %+v", co)
	}
}

func TestAGitExportIsWholeAndOfThisRepository(t *testing.T) {
	testutil.Isolate(t)
	other := testutil.Repo(t, map[string]string{"wrong": "1"})
	dir := testutil.Repo(t, map[string]string{"a/x": "1", "b/y": "1"})
	testutil.Git(t, dir, "sparse-checkout", "set", "a")
	// As in a hook of another repository.
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	dest := filepath.Join(t.TempDir(), "out")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.Detect(dir).Export(context.Background(), dest); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{"a/x": true, "b/y": true, "wrong": false} {
		if _, err := os.Stat(filepath.Join(dest, f)); (err == nil) != want {
			t.Errorf("%s in the export: %v, want %v", f, err == nil, want)
		}
	}
}
