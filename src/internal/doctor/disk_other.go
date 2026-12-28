//go:build !linux && !darwin

package doctor

// freeBytes says nothing where the system is asked in another way.
func freeBytes(string) (uint64, bool) { return 0, false }
