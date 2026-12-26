package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func sparse(t *testing.T, files map[string]string, keep ...string) string {
	t.Helper()
	repo := testutil.Repo(t, files)
	testutil.Git(t, repo, append([]string{"sparse-checkout", "set", "--no-cone"}, keep...)...)
	return repo
}

// A run says that a commit was tested, so it has every file of that commit.
func TestARunHasTheFilesThatASparseCheckoutLeavesOut(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".gitattributes": "*.bat text eol=crlf\n", "app/a.go": "package a\n",
		"app/left out/ü.go": "package b\n", "app/left out/run.bat": "one\ntwo\n", "other/c.go": "package c\n",
	}
	repo := sparse(t, files, "/.gitattributes", "/app/a.go")
	if _, err := os.Stat(filepath.Join(repo, "app", "left out")); !os.IsNotExist(err) {
		t.Fatal("the fixture is not sparse")
	}
	if err := gitx.Clean(repo); err != nil {
		t.Fatal(err)
	}
	for _, staged := range []bool{false, true} {
		for _, project := range []string{"", "app"} {
			dest := filepath.Join(t.TempDir(), "work")
			n, err := runner.Snapshot(filepath.Join(repo, project), dest, staged)
			if err != nil {
				t.Fatalf("staged %v, project %q: %v", staged, project, err)
			}
			want := 0
			for f, content := range files {
				rel, below := strings.CutPrefix(f, "app/")
				if project == "" {
					rel, below = f, true
				}
				if !below {
					continue
				}
				want++
				if strings.HasSuffix(f, ".bat") {
					content = strings.ReplaceAll(content, "\n", "\r\n")
				}
				got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(rel)))
				if err != nil || string(got) != content {
					t.Errorf("staged %v, project %q: %s is %q, %v", staged, project, f, got, err)
				}
			}
			if n != want {
				t.Errorf("staged %v, project %q: %d files, want %d", staged, project, n, want)
			}
			if rest, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), "left-out-*")); len(rest) != 0 {
				t.Errorf("left behind: %q", rest)
			}
		}
	}
}

func TestLeftOutFilesStayInsideTheCopy(t *testing.T) {
	t.Parallel()
	repo := sparse(t, map[string]string{"a.go": "package a\n", "sub/b.go": "package b\n"}, "/a.go")
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(repo, "sub")); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Snapshot(repo, filepath.Join(t.TempDir(), "work"), false); err == nil {
		t.Error("a file was written through a link")
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("written outside the copy: %v", left)
	}
}

// In a partial clone the content may be missing, and a filter's program too. Neither may
// end in a run without the file.
func TestALeftOutFileThatCannotBeWrittenStopsTheRun(t *testing.T) {
	t.Run("missing content", func(t *testing.T) {
		repo := sparse(t, map[string]string{"a.go": "package a\n", "sub/b.go": "package b\n"}, "/a.go")
		id := testutil.Git(t, repo, "rev-parse", "HEAD:sub/b.go")
		id = strings.TrimSpace(id)
		if err := os.Remove(filepath.Join(repo, ".git", "objects", id[:2], id[2:])); err != nil {
			t.Fatal(err)
		}
		_, err := runner.Snapshot(repo, filepath.Join(t.TempDir(), "work"), false)
		if err == nil || !strings.Contains(err.Error(), "sub/b.go") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("a partial clone fetches it", func(t *testing.T) {
		origin := sparse(t, map[string]string{"a.go": "package a\n", "sub/b.go": "package b\n"}, "/*")
		testutil.Git(t, origin, "config", "uploadpack.allowFilter", "true")
		testutil.Git(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
		repo := filepath.Join(t.TempDir(), "clone")
		testutil.Git(t, origin, "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+filepath.ToSlash(origin), repo)
		testutil.Git(t, repo, "sparse-checkout", "set", "--no-cone", "/a.go")
		testutil.Git(t, repo, "checkout", "-q", "HEAD")
		if missing := testutil.Git(t, repo, "rev-list", "--objects", "--missing=print", "HEAD"); !strings.Contains(missing, "\n?") {
			t.Fatalf("nothing is missing from the clone: %q", missing)
		}
		dest := filepath.Join(t.TempDir(), "work")
		if _, err := runner.Snapshot(repo, dest, false); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(dest, "sub", "b.go")); err != nil || string(b) != "package b\n" {
			t.Errorf("sub/b.go is %q, %v", b, err)
		}
	})
	t.Run("filter", func(t *testing.T) {
		repo := sparse(t, map[string]string{".gitattributes": "*.x filter=gone\n", "sub/b.x": "stored\n"}, "/.gitattributes")
		global := filepath.Join(t.TempDir(), "gitconfig")
		if err := os.WriteFile(global, []byte("[filter \"gone\"]\n\tsmudge = probaci-no-such-program\n\tclean = cat\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIT_CONFIG_GLOBAL", global)
		_, err := runner.Snapshot(repo, filepath.Join(t.TempDir(), "work"), false)
		if err == nil || !strings.Contains(err.Error(), "sub/b.x") {
			t.Errorf("got %v", err)
		}
	})
}
