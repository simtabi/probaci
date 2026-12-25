package gitx_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// A project may live in a subdirectory of its repository. Every path gitx
// returns is relative to the project, because the callers join it to the
// project root and compare it with names from .probaci.yml.
func TestPathsAreRelativeToTheProject(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"app/x.go": "package x\n", "other/y.go": "package y\n"})
	app := filepath.Join(repo, "app")
	testutil.Write(t, repo, map[string]string{"app/x.go": "package x // edited\n", "app/new.go": "package x\n", "other/y.go": "package y // edited\n"})

	changed, err := gitx.Changed(app, "")
	slices.Sort(changed)
	if err != nil || !slices.Equal(changed, []string{"new.go", "x.go"}) {
		t.Errorf("Changed: %q %v", changed, err)
	}
	status, err := gitx.NameStatus(app, "HEAD")
	if err != nil || len(status) != 2 || status["x.go"] != "M" || status["new.go"] != "A" {
		t.Errorf("NameStatus: %v %v", status, err)
	}
	if got, ok := gitx.Show(app, "HEAD", "x.go"); !ok || got != "package x" {
		t.Errorf("Show: %q %v", got, ok)
	}
	testutil.Git(t, repo, "add", "-A")
	staged, err := gitx.Staged(app)
	slices.Sort(staged)
	if err != nil || !slices.Equal(staged, []string{"new.go", "x.go"}) {
		t.Errorf("Staged: %q %v", staged, err)
	}
}

// git quotes names outside ASCII unless asked for NUL-separated output, and a
// quoted name matches no file, glob or rule.
func TestUnusualFileNamesSurvive(t *testing.T) {
	testutil.Isolate(t)
	names := []string{"größe_test.go", " lead.go"}
	if runtime.GOOS != "windows" { // which has no such names
		names = append(names, "tab\tname.go")
	}
	files := map[string]string{}
	for _, n := range names {
		files[n] = "package a\n"
	}
	repo := testutil.Repo(t, files)
	for n := range files {
		files[n] = "package a // edited\n"
	}
	testutil.Write(t, repo, files)
	want := slices.Sorted(slices.Values(names))

	changed, err := gitx.Changed(repo, "")
	slices.Sort(changed)
	if err != nil || !slices.Equal(changed, want) {
		t.Errorf("Changed: %q %v", changed, err)
	}
	status, err := gitx.NameStatus(repo, "HEAD")
	if err != nil || len(status) != len(want) {
		t.Errorf("NameStatus: %q %v", status, err)
	}
	for _, n := range want {
		if status[n] != "M" {
			t.Errorf("NameStatus misses %q", n)
		}
	}
	testutil.Git(t, repo, "add", "-A")
	staged, err := gitx.Staged(repo)
	slices.Sort(staged)
	if err != nil || !slices.Equal(staged, want) {
		t.Errorf("Staged: %q %v", staged, err)
	}
}

func TestDirty(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"app/a.go": "package a\n", "b.go": "package b\n", ".probaci.yml": "version: 1\n"})
	app := filepath.Join(repo, "app")
	if gitx.Dirty(repo) || gitx.Dirty(app) {
		t.Fatal("a fresh commit is clean")
	}
	// probaci's own run state does not make a project dirty, in either layout.
	testutil.Write(t, repo, map[string]string{".probaci/last": "x", "app/.probaci/runs/r/record.json": "{}"})
	if gitx.Dirty(app) {
		t.Error("run state of a subdirectory project reads as dirty")
	}
	if err := os.RemoveAll(filepath.Join(app, ".probaci")); err != nil {
		t.Fatal(err)
	}
	if gitx.Dirty(repo) {
		t.Error("run state reads as dirty")
	}
	testutil.Write(t, repo, map[string]string{"app/a.go": "package a // edited\n"})
	if !gitx.Dirty(repo) || !gitx.Dirty(app) {
		t.Error("an edit must read as dirty")
	}
	if !gitx.Dirty(t.TempDir()) {
		t.Error("a failing git status must not read as clean")
	}
}

// Both index flags make `git status` and `git diff` skip a file.
func TestHiddenEditsAreFoundAndDirty(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			testutil.Isolate(t)
			repo := testutil.Repo(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
			if h, err := gitx.Hidden(repo); err != nil || len(h) != 0 {
				t.Fatalf("nothing is hidden yet: %q %v", h, err)
			}
			testutil.Git(t, repo, "update-index", flag, "a.go")
			testutil.Write(t, repo, map[string]string{"a.go": "package a // edited\n"})
			if h, err := gitx.Hidden(repo); err != nil || !slices.Equal(h, []string{"a.go"}) {
				t.Errorf("Hidden: %q %v", h, err)
			}
			if !gitx.Dirty(repo) {
				t.Error("a hidden edit reads as clean")
			}
			if err := os.Remove(filepath.Join(repo, "a.go")); err != nil {
				t.Fatal(err)
			}
			if h, _ := gitx.Hidden(repo); len(h) != 1 {
				t.Errorf("a hidden deletion is missed: %q", h)
			}
		})
	}
}

// A sparse checkout sets skip-worktree on files it leaves out. Those are not edits.
func TestSparseCheckoutIsNotHidden(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"keep/a.go": "package a\n", "leave/b.go": "package b\n"})
	testutil.Git(t, repo, "sparse-checkout", "set", "keep")
	if _, err := os.Stat(filepath.Join(repo, "leave", "b.go")); !os.IsNotExist(err) {
		t.Fatal("the fixture is not sparse")
	}
	if h, err := gitx.Hidden(repo); err != nil || len(h) != 0 {
		t.Errorf("Hidden: %q %v", h, err)
	}
	if gitx.Dirty(repo) {
		t.Error("a sparse checkout reads as dirty")
	}
}
