package fleet

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "embed"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/store"
)

// A runner in a VM is one `vmpal run`: it clones the base VM, runs one job in the clone,
// and deletes the clone, also when it is stopped. It goes on without the supervisor, so
// what the next supervisor needs to find it is in files beside its log:
//
//	NAME.vm    what it is, as vmFile
//	NAME.lock  locked for as long as one of its processes lives; holds the first one's number
//	NAME.exit  how it ended
//	NAME.raw   what it prints
//	NAME.jit   its registration, until it is online

// BaseVM is the VM that is cloned for a pool that names no other.
const BaseVM = "probaci-base"

// The runner that Prepare installs, from the notes of its release.
const (
	runnerVersion = "2.339.1"
	runnerARM64   = "e281e58381a03c67a5f4387b0323ac57c879e24872a46e14570b1ef0690f49d0"
	runnerX64     = "54f810059f43463d2caf9d57fec2fc04fab8f57fd207c6d77be57ff7f07ba11f"
)

//go:embed prepare.sh
var prepareScript string

// PrepareScript is what Prepare runs as root in the base VM.
func PrepareScript() string {
	return strings.NewReplacer("@VERSION@", runnerVersion, "@ARM64@", runnerARM64, "@X64@", runnerX64).Replace(prepareScript)
}

// inClone starts the runner in the clone. The registration is in a file, which goes
// before the job begins, and never in an argument.
const inClone = `j="$HOME/probaci-jit"; r="$HOME/actions-runner"
ACTIONS_RUNNER_INPUT_JITCONFIG="$(cat "$j")"; rm -f "$j"; export ACTIONS_RUNNER_INPUT_JITCONFIG
[ -x "$r/run.sh" ] || { echo "the VM has no runner in it; run: probaci runners vm prepare" >&2; exit 78; }
cd "$r" && exec ./run.sh`

// around keeps how vmpal ended, and the registration no longer than that. The lock is its file 3.
const around = `echo $$ >&3; exit=$1 jit=$2; shift 2
"$@"
code=$?
rm -f "$jit"
echo "$code" >"$exit.new" && mv "$exit.new" "$exit"`

type vmFile struct {
	Pool    string `json:"pool"`
	On      string `json:"on"`
	Place   string `json:"place,omitempty"`
	Limit   string `json:"limit,omitempty"`
	Runner  int64  `json:"runner"`
	Started int64  `json:"started"`
}

// cloneLimit is how long a clone lives, less some time to end in. vmpal counts the time a
// runner waits for a job too.
const cloneLimit = 24*time.Hour - 15*time.Minute

// Base is the VM that is cloned for each job.
func (p Pool) Base() string { return cmp.Or(p.VM, BaseVM) }

// VMArgs is the command that does one job in a clone. Exposed for tests: it is the
// security boundary. --isolated keeps this computer's folders, ports and clipboard, and
// the network of its VMs, out of the clone.
func VMArgs(p Pool, name, jit string) []string {
	return []string{
		"run", p.Base(), "--name", name, "--isolated", "--in-background",
		"--cpus", strconv.Itoa(p.CPUs), "--memory", strings.ToUpper(p.Memory),
		"--timeout", "24h", // the most it takes, counted from the start; see cloneLimit
		"--copy-in", jit + ":probaci-jit",
		"--", "/bin/sh", "-c", inClone,
	}
}

// vmpal runs one command of VMPal's and returns what it prints.
func vmpal(ctx context.Context, bin string, limit time.Duration, args ...string) (string, error) {
	if bin == "" {
		return "", exitcode.New(exitcode.Environment, "runners in a VM need VMPal and its vmpal command, which are for macOS")
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		var said *exec.ExitError
		if errors.As(err, &said) && len(said.Stderr) > 0 {
			err = errors.New(lastLine(string(said.Stderr)))
		}
		return "", exitcode.New(exitcode.Environment, "vmpal %s: %s", args[0], clean(err.Error()))
	}
	return string(out), nil
}

// CheckBase reports why jobs cannot run in clones of a VM.
func CheckBase(ctx context.Context, bin, name string) error {
	out, err := vmpal(ctx, bin, time.Minute, "info", name, "--json")
	if err != nil {
		return fmt.Errorf("%w; probaci runners vm prepare --help says how to make a VM to clone", err)
	}
	var vm struct{ Guest, State string }
	if err := json.Unmarshal([]byte(out), &vm); err != nil {
		return exitcode.New(exitcode.Environment, "vmpal describes %s in a form probaci does not know", name)
	}
	switch {
	case vm.Guest != "linux":
		return exitcode.New(exitcode.Environment, "%s is a %s VM; probaci can use Linux ones", name, clean(vm.Guest))
	case vm.State != "stopped":
		return exitcode.New(exitcode.Environment, "%s is %s, and only a VM that is shut down can be cloned; vmpal stop %q shuts it down", name, clean(vm.State), name)
	}
	return nil
}

// Prepare installs GitHub's runner, git and Docker in a base VM. It starts the VM, which
// has to be shut down, and shuts it down again.
func Prepare(ctx context.Context, bin, name string, say func(string)) (err error) {
	if err := CheckBase(ctx, bin, name); err != nil {
		return err
	}
	f, err := os.CreateTemp("", "probaci-prepare-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(PrepareScript())
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	say("starting " + name)
	defer func() {
		say("shutting " + name + " down")
		// Not ctx: after Ctrl-C too, the VM is left as it was found.
		_, stopped := vmpal(context.WithoutCancel(ctx), bin, 6*time.Minute, "stop", name)
		err = errors.Join(err, stopped)
	}()
	if _, err := vmpal(ctx, bin, 15*time.Minute, "start", name, "--background", "--wait"); err != nil {
		return err
	}
	if _, err := vmpal(ctx, bin, 5*time.Minute, "cp", f.Name(), name+":/tmp/probaci-prepare.sh"); err != nil {
		return err
	}
	say("installing GitHub's runner " + runnerVersion + ", git and Docker in it; this takes some minutes")
	_, err = vmpal(ctx, bin, time.Hour, "exec", name, "--admin", "--timeout", "1h", "--", "/bin/bash", "/tmp/probaci-prepare.sh")
	return err
}

func vmPath(name, kind string) (string, error) {
	dir, err := Dir()
	return filepath.Join(dir, name+"."+kind), err
}

func (s *Supervisor) launchVM(p Pool, m machine, registration string) error {
	file, err := vmPath(m.name, "")
	if err != nil {
		return err
	}
	// First, so that whatever follows is found if this is cut off.
	if err := store.WriteJSON(file+"vm", vmFile{Pool: m.pool, On: m.on, Place: m.place, Limit: p.Timeout, Runner: m.runner, Started: m.started.Unix()}); err != nil {
		return err
	}
	if err := os.WriteFile(file+"jit", []byte(registration), 0o600); err != nil {
		return err
	}
	args := append([]string{"-c", around, "sh", file + "exit", file + "jit", s.VMPal}, VMArgs(p, m.name, file+"jit")...)
	return detach(file+"lock", file+"raw", "/bin/sh", args...)
}

// vms finds the runners in VMs.
func (s *Supervisor) vms() ([]machine, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	files, _ := filepath.Glob(filepath.Join(dir, prefix+"*.vm"))
	var found []machine
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".vm")
		part := runnerRe.FindStringSubmatch(name)
		if part == nil || part[2] != s.id || s.Only != "" && part[1] != s.Only {
			continue
		}
		var v vmFile
		if err := store.ReadJSON(file, &v); err != nil {
			return nil, exitcode.New(exitcode.Environment, "%s: %v", file, err)
		}
		m := machine{name: name, pool: part[1], on: v.On, place: v.Place, vm: true, runner: v.Runner, started: time.Unix(v.Started, 0), exit: -1}
		m.limit, _ = time.ParseDuration(v.Limit)
		// The lock is asked first: a runner that ends in between has written its exit by then.
		m.alive = locked(strings.TrimSuffix(file, "vm") + "lock")
		if raw, err := os.ReadFile(strings.TrimSuffix(file, "vm") + "exit"); err == nil && !m.alive {
			if m.exit, err = strconv.Atoi(strings.TrimSpace(string(raw))); err != nil {
				m.exit = -1
			}
		}
		found = append(found, m)
	}
	return found, nil
}

// haltVM asks vmpal to end, which deletes the clone, and makes it end after a minute.
// What it leaves then is deleted by removeVM.
func haltVM(m machine) error {
	file, err := vmPath(m.name, "lock")
	if err != nil {
		return err
	}
	for _, hard := range []bool{false, true} {
		if !locked(file) { // so the number is still that of the runner
			return nil
		}
		raw, _ := os.ReadFile(file)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err := signalGroup(pid, hard); err != nil {
			return exitcode.New(exitcode.Environment, "%s cannot be stopped: %v", m.name, err)
		}
		for end := time.Now().Add(haltWait); locked(file) && time.Now().Before(end); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return nil
}

// haltWait is how long vmpal may take to delete a clone; shorter in tests.
var haltWait = time.Minute

// removeVM deletes the clone if one is left, and the files.
func (s *Supervisor) removeVM(ctx context.Context, m machine) error {
	out, err := vmpal(ctx, s.VMPal, time.Minute, "list", "--json")
	if err != nil {
		return err
	}
	var there struct{ VMs []struct{ Name string } }
	if err := json.Unmarshal([]byte(out), &there); err != nil {
		return exitcode.New(exitcode.Environment, "vmpal lists its VMs in a form probaci does not know")
	}
	// Only a VM with exactly the name this program gave it.
	if slices.ContainsFunc(there.VMs, func(v struct{ Name string }) bool { return v.Name == m.name }) {
		if _, err := vmpal(ctx, s.VMPal, 5*time.Minute, "delete", m.name, "--force", "--permanently"); err != nil {
			return err
		}
	}
	file, err := vmPath(m.name, "")
	if err != nil {
		return err
	}
	for _, kind := range []string{"jit", "raw", "exit", "exit.new", "lock", "vm"} { // the one that finds it last
		if e := os.Remove(file + kind); e != nil && !errors.Is(e, fs.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// vmLog is the end of what a runner in a VM has printed so far.
func vmLog(name string) (string, bool) {
	file, err := vmPath(name, "raw")
	if err != nil {
		return "", false
	}
	f, err := os.Open(file)
	if err != nil {
		return "", false
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > logBytes {
		_, _ = f.Seek(-logBytes, io.SeekEnd)
	}
	raw, err := io.ReadAll(io.LimitReader(f, logBytes))
	return clean(string(raw)), err == nil
}

// lastLine is why a runner ended, as far as it said.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
