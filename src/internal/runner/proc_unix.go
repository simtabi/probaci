//go:build !windows

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// startInGroup starts cmd in a process group of its own. kill ends the job and everything
// it spawned, so a cancelled run leaves no test server or watcher behind.
func startInGroup(cmd *exec.Cmd) (kill func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, nil
}

// giveTo makes everything under dir belong to uid, so a job that is not root can
// write where root made the folder. dir itself changes last: when it already
// belongs to uid, so does the rest.
func giveTo(dir string, uid int) error {
	if fi, err := os.Stat(dir); err != nil {
		return err
	} else if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == uid {
		return nil
	}
	if err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		return os.Lchown(p, uid, uid)
	}); err != nil {
		return err
	}
	return os.Lchown(dir, uid, uid)
}

func hostUser() string {
	return strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
}

// fileGroup is the group a file belongs to, or root's when that cannot be read.
func fileGroup(path string) string {
	if fi, err := os.Stat(path); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return strconv.Itoa(int(st.Gid))
		}
	}
	return "0"
}
