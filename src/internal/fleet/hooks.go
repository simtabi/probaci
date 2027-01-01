package fleet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
)

// Hooks are scripts of this computer's user for the clones of one pool. Each is a whole
// path, and is run with /bin/sh. They are set in the terminal only: one set from the
// browser would let whoever reaches the page run anything here.
type Hooks struct {
	BeforeJob string `yaml:"before_job,omitempty" json:"before_job,omitempty"` // in the clone, before the runner
	AfterJob  string `yaml:"after_job,omitempty" json:"after_job,omitempty"`   // in the clone, after it
	OnStart   string `yaml:"on_start,omitempty" json:"on_start,omitempty"`     // on this computer, before a clone is made
	OnEnd     string `yaml:"on_end,omitempty" json:"on_end,omitempty"`         // on this computer, after a clone is gone
}

// hookLimit is how long a script on this computer may take: nothing else is looked after
// meanwhile.
const hookLimit = time.Minute

func (p Pool) hooks() Hooks {
	if p.Hooks == nil {
		return Hooks{}
	}
	return *p.Hooks
}

func (h Hooks) each() map[string]string {
	return map[string]string{"before-job": h.BeforeJob, "after-job": h.AfterJob, "on-start": h.OnStart, "on-end": h.OnEnd}
}

func (p Pool) checkHooks() error {
	if p.Hooks == nil {
		return nil
	}
	if p.Backend != "vm" {
		return fmt.Errorf("%s: scripts around a job are for --backend vm", p.Name)
	}
	for name, file := range p.Hooks.each() {
		if file != "" && !filepath.IsAbs(file) {
			return fmt.Errorf("%s: the %s script %q is not a whole path", p.Name, name, file)
		}
	}
	return nil
}

// hooksReady is asked before a runner is registered.
func (p Pool) hooksReady(guest string) error {
	h := p.hooks()
	for name, file := range h.each() {
		if file == "" {
			continue
		}
		if fi, err := os.Stat(file); err != nil || !fi.Mode().IsRegular() {
			return exitcode.New(exitcode.Environment, "pool %s: its %s script %s is not there", p.Name, name, file)
		}
	}
	if guest == "windows" && (h.BeforeJob != "" || h.AfterJob != "") {
		return exitcode.New(exitcode.Environment, "pool %s: before-job and after-job scripts run in Linux and macOS clones, not in Windows", p.Name)
	}
	return nil
}

// hooked puts the pool's scripts around what starts the runner. The runner's script ends
// in exec, so it has a shell of its own.
func hooked(p Pool, start string) string {
	h := p.hooks()
	if h.BeforeJob == "" && h.AfterJob == "" {
		return start
	}
	return `if [ -f "$HOME/probaci-before" ]; then /bin/sh "$HOME/probaci-before" </dev/null || { echo "the before-job script failed" >&2; exit 78; }; fi
(
` + start + `
)
code=$?
if [ -f "$HOME/probaci-after" ]; then PROBACI_EXIT=$code /bin/sh "$HOME/probaci-after" </dev/null || echo "the after-job script failed" >&2; fi
exit $code`
}

// hook runs one script on this computer, and says what it said last if it failed.
func hook(ctx context.Context, name, file string, env ...string) error {
	if file == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, hookLimit)
	defer cancel()
	c := exec.CommandContext(ctx, "/bin/sh", file)
	c.Env = append(os.Environ(), env...)
	c.WaitDelay = time.Second // what it leaves running is not waited for
	out, err := c.CombinedOutput()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	why := lastLine(clean(string(out)))
	if ctx.Err() != nil {
		why = "it took longer than " + hookLimit.String()
	} else if why == "" {
		why = err.Error()
	}
	return exitcode.New(exitcode.Environment, "the %s script %s failed: %s", name, file, why)
}
