package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simtabi/local-ci/src/internal/store"
)

func TestNothingIsWrittenThroughALinkOutOfTheProject(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	for link, to := range map[string]string{"file": filepath.Join(out, "f"), "missing": filepath.Join(out, "none"), "dir": out, "own": "a"} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(out, "f"), filepath.Join(root, "a")} {
		if err := os.WriteFile(f, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]bool{"file": false, "missing": false, "dir/new": false, "own": true, "a": true, "x/y/z": true} {
		if err := store.WriteIn(root, filepath.Join(root, path), []byte("new"), 0o600); (err == nil) != want {
			t.Errorf("%s: %v", path, err)
		}
	}
	t.Chdir(root) // a command is often given no path, and works in "."
	for path, want := range map[string]bool{"file": false, "dir/new": false, "a": true, "p/q": true} {
		if err := store.WriteIn(".", path, []byte("new"), 0o600); (err == nil) != want {
			t.Errorf("%s from inside: %v", path, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(out, "f")); string(b) != "old" {
		t.Errorf("the file outside holds %q", b)
	}
	if left, _ := os.ReadDir(out); len(left) != 1 {
		t.Errorf("written outside: %v", left)
	}
}
