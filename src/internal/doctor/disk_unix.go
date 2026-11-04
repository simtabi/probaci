//go:build !windows

package doctor

import (
	"strconv"
	"syscall"
)

func freeBytes(path string) (uint64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, false
	}
	return st.Bavail * uint64(st.Bsize), true
}

func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }
