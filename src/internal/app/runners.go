package app

import (
	"cmp"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"time"

	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/settings"
)

// Supervisor is one that uses this person's container runtime and VMPal, where they are.
func Supervisor(say func(fleet.Event)) (*fleet.Supervisor, error) {
	mine, err := settings.Load()
	if err != nil {
		return nil, err
	}
	setup, err := fleet.Load()
	if err != nil {
		return nil, err
	}
	vmpal, _ := exec.LookPath("vmpal")
	bin, err := runner.DetectRuntime(cmp.Or(os.Getenv("PROBACI_RUNTIME"), mine.Runtime)) // as for a run
	if err != nil && !setup.OnlyVMs() {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	return &fleet.Supervisor{Bin: bin, VMPal: vmpal, Client: fleet.On, Now: time.Now, Say: say, Awake: awake}, nil
}

// awake keeps this Mac from going to sleep by itself until what it returns is called, or
// this program ends.
func awake() func() {
	if runtime.GOOS != "darwin" {
		return func() {}
	}
	c := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := c.Start(); err != nil {
		diag.Log().Warn("runners", "awake", err)
		return func() {}
	}
	return func() {
		_ = c.Process.Kill()
		_ = c.Wait()
	}
}
