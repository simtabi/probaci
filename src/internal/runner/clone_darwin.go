package runner

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// cloneTree copies src to dst, which must not exist. On APFS the copy shares its
// blocks with the original until either changes, so it is quick and takes no space.
func cloneTree(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW) == nil {
		return nil
	}
	_ = os.RemoveAll(dst) // not APFS, or stopped half-way
	return copyTree(src, dst)
}
