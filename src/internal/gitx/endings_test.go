package gitx_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// global gives the person a git configuration of their own.
func global(t *testing.T, content string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", file)
}

// own runs git with that configuration, which testutil.Git leaves out.
func own(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Test Human", "-c", "user.email=human@example.com"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

func wantHidden(t *testing.T, repo string, want ...string) {
	t.Helper()
	got, err := gitx.Hidden(repo)
	if err != nil || strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("Hidden: %q %v, want %q", got, err, want)
	}
}

func utf16(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		b.Write([]byte{c, 0})
	}
	return b.String()
}

// A filter has a value, and what its files look like is that filter's business.
func TestMixedLineEndingsUnderAFilterAreNoHiddenEdit(t *testing.T) {
	testutil.Isolate(t)
	global(t, "[filter \"strip\"]\n\tclean = tr -d '\\\\r'\n\tsmudge = cat\n")
	repo := testutil.Repo(t, map[string]string{".gitattributes": "*.csv filter=strip\n"})
	testutil.Write(t, repo, map[string]string{"m.csv": "a\r\nb\n"})
	own(t, repo, "add", ".")
	own(t, repo, "commit", "-qm", "filtered")
	if got := own(t, repo, "show", "HEAD:m.csv"); got != "a\nb\n" {
		t.Fatalf("the filter does not count: %q", got)
	}
	if shown := own(t, repo, "status", "--porcelain"); shown != "" {
		t.Fatalf("git shows it: %q", shown)
	}
	wantHidden(t, repo)
}

func TestAConflictInAFileWithCRLFIsAnswered(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"a.bat": "a\r\n", "b.bat": "b\r\n", ".gitattributes": "*.bat text eol=crlf\n"})
	testutil.Git(t, repo, "checkout", "-qb", "other")
	testutil.Write(t, repo, map[string]string{"a.bat": "theirs\r\n"})
	testutil.Git(t, repo, "commit", "-qam", "theirs")
	testutil.Git(t, repo, "checkout", "-q", "-")
	testutil.Write(t, repo, map[string]string{"a.bat": "ours\r\n"})
	testutil.Git(t, repo, "commit", "-qam", "ours")
	if out, err := exec.Command("git", "-C", repo, "merge", "other").CombinedOutput(); err == nil {
		t.Fatalf("no conflict: %s", out)
	}
	wantHidden(t, repo)
}

// One git process for each file took 20 seconds for 1,500 files.
func TestManyEncodedFilesAreComparedAtOnce(t *testing.T) {
	testutil.Isolate(t)
	files := map[string]string{".gitattributes": "*.txt working-tree-encoding=windows-1252\n"}
	for i := range 600 {
		files[fmt.Sprintf("f%d.txt", i)] = "caf\xe9\n"
	}
	repo := testutil.Repo(t, files)
	trace := filepath.Join(t.TempDir(), "trace")
	global(t, "[trace2]\n\teventTarget = \""+filepath.ToSlash(trace)+"\"\n") // git writes a line for each program it starts as
	wantHidden(t, repo)
	b, err := os.ReadFile(trace)
	if n := strings.Count(string(b), `"event":"start"`); err != nil || n < 3 || n > 60 {
		t.Errorf("git was started %d times for 600 files: %v", n, err)
	}
}

// git does not say how the lines of these files end, or calls them binary.
func TestLineEndingsOfFilesThatGitCallsBinaryAreFound(t *testing.T) {
	for name, c := range map[string]struct{ attributes, lf, crlf string }{
		"UTF-16":        {"*.x text working-tree-encoding=UTF-16LE\n", utf16("a\nb\n"), utf16("a\r\nb\r\n")},
		"in part":       {"*.x text working-tree-encoding=UTF-16LE\n", utf16("a\nb\n"), utf16("a\r\nb\n")},
		"a lone return": {"*.x text\n", "# a\rb\nset -e\n", "# a\rb\r\nset -e\r\n"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Isolate(t)
			global(t, "[core]\n\teol = lf\n") // git for Windows would write CRLF itself
			repo := testutil.Repo(t, map[string]string{".gitattributes": c.attributes, "sub/a.x": c.lf})
			wantHidden(t, repo)
			testutil.Write(t, repo, map[string]string{"sub/a.x": c.crlf})
			if shown := own(t, repo, "diff", "--name-only"); shown != "" {
				t.Fatalf("git shows it: %q", shown)
			}
			wantHidden(t, repo, "sub/a.x")
			wantHidden(t, filepath.Join(repo, "sub"), "a.x")
		})
	}
}

func TestLineEndingsThatGitWritesAreNoHiddenEdit(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{
		".gitattributes": "*.x text eol=crlf working-tree-encoding=UTF-16LE\n*.y text eol=crlf\n",
		"a.x":            utf16("a\r\nb\r\n"), "left as in the commit.x": utf16("a\nb\n"), "b.y": "# a\rb\r\n",
	})
	wantHidden(t, repo)
}

func TestAttributesOfAConditionalIncludeCount(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"a.t": "a\n"})
	dir := t.TempDir()
	attributes, included := filepath.Join(dir, "attributes"), filepath.Join(dir, "included")
	if err := os.WriteFile(attributes, []byte("*.t text eol=crlf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(included, []byte("[core]\n\tattributesFile = \""+filepath.ToSlash(attributes)+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	global(t, "[includeIf \"gitdir:"+filepath.ToSlash(real)+"/\"]\n\tpath = \""+filepath.ToSlash(included)+"\"\n")
	if err := os.Remove(filepath.Join(repo, "a.t")); err != nil {
		t.Fatal(err)
	}
	own(t, repo, "checkout", "--", "a.t")
	if b, _ := os.ReadFile(filepath.Join(repo, "a.t")); string(b) != "a\r\n" {
		t.Fatalf("the include does not count: %q", b)
	}
	wantHidden(t, repo)
}
