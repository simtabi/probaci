package runner

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// systemLoad reads struct loadavg: three 32-bit numbers, padding, and their scale. It is 0
// where it is not known.
func systemLoad() float64 {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil || len(b) < 24 {
		return 0
	}
	scale := binary.LittleEndian.Uint64(b[16:])
	if scale == 0 {
		return 0
	}
	return float64(binary.LittleEndian.Uint32(b)) / float64(scale)
}
