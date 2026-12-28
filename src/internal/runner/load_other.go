//go:build !darwin && !linux

package runner

// systemLoad is 0: the system keeps no such number, or in another place.
func systemLoad() float64 { return 0 }
