//go:build !windows

package web

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Opening a named pipe waits for a writer that never comes.
func TestALogThatIsAPipeIsNotOpened(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "log.txt")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, _, err := readLog(dir, pipe); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a pipe was read as a log")
		}
	case <-time.After(5 * time.Second):
		t.Error("the page waits for ever")
	}
}
