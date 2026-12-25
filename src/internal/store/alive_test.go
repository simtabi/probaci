package store_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/simtabi/probaci/src/internal/store"
)

// Windows finds an ended process for as long as another program has it open.
func TestAnEndedProcessIsNotAlive(t *testing.T) {
	if !store.Alive(os.Getpid()) {
		t.Error("this one is")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	open, err := os.FindProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = open.Release() }()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if store.Alive(cmd.Process.Pid) {
		t.Error("an ended process counts as running")
	}
}
