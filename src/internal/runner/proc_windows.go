//go:build windows

package runner

import (
	"os/exec"
	"strconv"
)

func setProcessGroup(cmd *exec.Cmd) {}

// killProcessGroup uses taskkill /T, which ends the whole process tree.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
}

func giveTo(string, int) error { return nil }

// hostUser is empty on Windows: Docker Desktop's Linux VM owns the mapping.
func hostUser() string { return "" }

func fileGroup(string) string { return "0" }
