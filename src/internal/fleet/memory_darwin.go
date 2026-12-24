package fleet

import "golang.org/x/sys/unix"

// memory is this computer's, in gigabytes.
func memory() int {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return int(n >> 30)
}
