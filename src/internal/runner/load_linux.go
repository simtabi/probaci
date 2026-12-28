package runner

import (
	"fmt"
	"os"
)

// systemLoad is 0 where it is not known.
func systemLoad() (load float64) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	if _, err := fmt.Sscan(string(b), &load); err != nil {
		return 0
	}
	return load
}
