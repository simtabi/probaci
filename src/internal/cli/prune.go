package cli

import (
	"context"
	"os"
	"path/filepath"

	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/store"
)

// The container half of clean is in runner, which also uses it before a run.
type runtimeCLI = runner.RuntimeCLI

func pruneContainers(ctx context.Context, run runtimeCLI, dry bool) (int, []string) {
	return runner.PruneContainers(ctx, run, dry, false)
}

// pruneCaches removes the dependency caches under root and returns their size. The
// folder may be one the user chose, so only local-ci's own subfolder of it goes.
func pruneCaches(root string, dry bool) (freed int64, notes []string) {
	base := filepath.Join(root, runner.ProjectCaches)
	entries, err := os.ReadDir(base)
	if err != nil {
		return 0, nil // no caches yet
	}
	for _, e := range entries {
		dir := filepath.Join(base, e.Name())
		lock, err := store.AcquireFile(context.Background(), filepath.Join(dir, ".lock"), 0)
		if err != nil {
			notes = append(notes, "left "+dir+": "+err.Error())
			continue
		}
		freed += dirSize(dir)
		if !dry {
			err = removeContents(dir)
		}
		lock.Release()
		if err != nil {
			notes = append(notes, err.Error())
		}
	}
	return freed, notes
}

// removeContents empties dir but keeps the lock file, which a waiting run may have
// open. Go's module cache is read-only, so folders are made writable first.
func removeContents(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == ".lock" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
