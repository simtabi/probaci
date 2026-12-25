package fleet

import "golang.org/x/sys/unix"

// memory is this computer's, in gigabytes. The kernel keeps some for itself, so it is
// rounded up.
func memory() int {
	var info unix.Sysinfo_t
	if unix.Sysinfo(&info) != nil {
		return 0
	}
	return int((uint64(info.Totalram)*uint64(info.Unit) + 1<<30 - 1) >> 30)
}
