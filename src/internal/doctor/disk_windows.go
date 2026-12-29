//go:build windows

package doctor

import "golang.org/x/sys/windows"

// freeBytes is what this user may still write on the drive that path is on.
func freeBytes(path string) (uint64, bool) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(name, &free, nil, nil); err != nil {
		return 0, false
	}
	return free, true
}
