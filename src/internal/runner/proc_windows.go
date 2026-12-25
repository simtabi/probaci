//go:build windows

package runner

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startInGroup starts cmd in a job object, which holds everything it spawns, also after
// cmd itself has ended. kill ends all of it, and so does Windows when probaci ends.
func startInGroup(cmd *exec.Cmd) (kill func(), err error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	group, err := groupOf(cmd.Process)
	if err != nil { // taskkill finds what cmd spawned only while cmd runs
		return func() { _ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() }, nil
	}
	return func() {
		_ = windows.TerminateJobObject(group, 1)
		_ = windows.CloseHandle(group)
	}, nil
}

func groupOf(p *os.Process) (windows.Handle, error) {
	group, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(group, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err == nil {
		var assigned error
		err = p.WithHandle(func(process uintptr) { assigned = windows.AssignProcessToJobObject(group, windows.Handle(process)) })
		err = errors.Join(err, assigned)
	}
	if err != nil {
		_ = windows.CloseHandle(group)
		return 0, err
	}
	return group, nil
}

func giveTo(string, int) error { return nil }

// hostUser is empty on Windows: Docker Desktop's Linux VM owns the mapping.
func hostUser() string { return "" }

func fileGroup(string) string { return "0" }
