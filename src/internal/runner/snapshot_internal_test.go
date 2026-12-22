package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

// A staged snapshot is the project's part of the index, laid out from the project root.
func TestStagedSnapshotOfASubdirectoryProject(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"app/x.go": "package x\n", "app/sub/z.go": "package z\n", "other/y.go": "package y\n"})
	testutil.Write(t, repo, map[string]string{"app/x.go": "package x // staged\n"})
	testutil.Git(t, repo, "add", "-A")
	testutil.Write(t, repo, map[string]string{"app/x.go": "package x // unstaged\n"})
	dest := filepath.Join(t.TempDir(), "work")
	n, err := Snapshot(filepath.Join(repo, "app"), dest, true)
	if err != nil || n != 2 {
		t.Fatalf("snapshot: %d files, %v", n, err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "x.go")); err != nil || string(b) != "package x // staged\n" {
		t.Errorf("x.go: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "sub", "z.go")); err != nil {
		t.Error(err)
	}
	entries, _ := os.ReadDir(filepath.Dir(dest))
	if len(entries) != 1 {
		t.Errorf("left behind beside the snapshot: %v", entries)
	}
}

// Outside git the folders where other systems keep their history are left out.
func TestSnapshotLeavesOutHistoryFolders(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{".hg", ".svn", ".bzr", ".sl", "CVS", "src"} {
		if err := os.MkdirAll(filepath.Join(root, "sub", d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "sub", d, "f"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dest := t.TempDir()
	n, err := Snapshot(root, dest, false)
	if err != nil || n != 1 {
		t.Fatalf("%d files, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "sub", "src", "f")); err != nil {
		t.Error(err)
	}
}
