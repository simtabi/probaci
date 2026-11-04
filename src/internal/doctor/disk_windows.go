//go:build windows

package doctor

import "strconv"

// freeBytes is not implemented on Windows yet; doctor skips the disk check.
func freeBytes(string) (uint64, bool) { return 0, false }

func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }
