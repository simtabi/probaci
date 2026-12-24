//go:build !darwin && !linux

package fleet

// memory is not known here, so a pool is not held against it.
func memory() int { return 0 }
