//go:build !darwin

package runner

// cloneTree copies src to dst, which must not exist. Where the filesystem can
// share blocks between files (Btrfs, XFS), Linux does so for each file.
func cloneTree(src, dst string) error { return copyTree(src, dst) }
