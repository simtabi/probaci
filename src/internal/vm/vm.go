// Package vm drives Parallels (prlctl), VMware (vmrun) and Vagrant for jobs that
// need a full OS: Windows, macOS, or a Linux kernel feature containers lack.
//
// Lifecycle (reset, start, stop, list) goes through each provider's own CLI.
// Commands and file transfer go over SSH, which works the same for every provider
// and guest OS (Windows ships OpenSSH server). The flags used here are the
// documented ones; docs/vms.md lists each with its source and what was verified.
package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"

	"github.com/simtabi/local-ci/src/internal/config"
)

// Commander runs an external command; tests replace it.
type Commander func(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer, name string, args ...string) error

// Exec is the default Commander.
func Exec(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	var errb bytes.Buffer
	cmd.Stdout = stdout
	if stdout == nil {
		cmd.Stdout = io.Discard
	}
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return &ExitError{Code: ee.ExitCode(), Stderr: strings.TrimSpace(errb.String())}
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// ExitError carries a remote command's exit status.
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string { return fmt.Sprintf("exit %d: %s", e.Code, e.Stderr) }

// Provider is one hypervisor.
type Provider interface {
	Name() string
	Binary() string
	Reset(ctx context.Context, vm config.VM) error
	Start(ctx context.Context, vm config.VM) error
	Stop(ctx context.Context, vm config.VM) error
	List(ctx context.Context) ([]Info, error)
	// SSHArgs returns the argv prefix that runs a command in the guest.
	SSHArgs(ctx context.Context, vm config.VM) ([]string, error)
}

// Info is one VM as the provider reports it.
type Info struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	State    string `json:"state,omitempty"`
}

// For returns the provider for name.
func For(name string, run Commander) (Provider, error) {
	if run == nil {
		run = Exec
	}
	switch name {
	case "parallels":
		return parallels{run}, nil
	case "vmware":
		return vmware{run}, nil
	case "vagrant":
		return vagrant{run}, nil
	}
	return nil, fmt.Errorf("unknown vm provider %q", name)
}

// ---------- Parallels ----------

type parallels struct{ run Commander }

func (parallels) Name() string   { return "parallels" }
func (parallels) Binary() string { return "prlctl" }

// Reset switches to the snapshot. prlctl addresses snapshots by ID, so the config
// value may be the ID ({...}) or a name, which is resolved from snapshot-list.
func (p parallels) Reset(ctx context.Context, vm config.VM) error {
	id := vm.Snapshot
	if !strings.HasPrefix(id, "{") {
		var out bytes.Buffer
		if err := p.run(ctx, "", nil, &out, "prlctl", "snapshot-list", vm.Name, "--tree"); err != nil {
			return err
		}
		id = snapshotIDByName(out.String(), vm.Snapshot)
		if id == "" {
			return fmt.Errorf("parallels: no single snapshot named %q on %s (set snapshot: to its {id} from `prlctl snapshot-list %s`)", vm.Snapshot, vm.Name, vm.Name)
		}
	}
	return p.run(ctx, "", nil, nil, "prlctl", "snapshot-switch", vm.Name, "--id", id)
}

// snapshotIDByName finds the {id} of the one snapshot with this name, or "". The
// tree format is not a stable API, which is why an explicit ID is preferred.
func snapshotIDByName(tree, name string) string {
	found := ""
	for _, l := range strings.Split(tree, "\n") {
		i := strings.Index(l, "{")
		j := strings.Index(l, "}")
		if i < 0 || j < i {
			continue
		}
		label := strings.Trim(l[:i]+l[j+1:], " \t\r*_|\"'")
		if label != name {
			continue
		}
		if found != "" {
			return ""
		}
		found = l[i : j+1]
	}
	return found
}

func (p parallels) Start(ctx context.Context, vm config.VM) error {
	return p.run(ctx, "", nil, nil, "prlctl", "start", vm.Name)
}

func (p parallels) Stop(ctx context.Context, vm config.VM) error {
	return p.run(ctx, "", nil, nil, "prlctl", "stop", vm.Name, "--kill")
}

func (p parallels) List(ctx context.Context) ([]Info, error) {
	var out bytes.Buffer
	if err := p.run(ctx, "", nil, &out, "prlctl", "list", "--all", "--json"); err != nil {
		return nil, err
	}
	var rows []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		return nil, fmt.Errorf("parallels: unexpected list output: %w", err)
	}
	var res []Info
	for _, r := range rows {
		res = append(res, Info{Provider: "parallels", Name: r.Name, State: r.Status})
	}
	return res, nil
}

func (p parallels) SSHArgs(_ context.Context, vm config.VM) ([]string, error) {
	if vm.SSH == "" {
		return nil, fmt.Errorf("parallels vm %s: set ssh: user@host (the guest's address)", vm.Name)
	}
	return sshArgv(vm.SSH), nil
}

// ---------- VMware ----------

type vmware struct{ run Commander }

func (vmware) Name() string   { return "vmware" }
func (vmware) Binary() string { return "vmrun" }

// hostType is -T fusion on macOS and -T ws on Windows and Linux (Workstation).
func hostType() string {
	if runtime.GOOS == "darwin" {
		return "fusion"
	}
	return "ws"
}

func (v vmware) Reset(ctx context.Context, vm config.VM) error {
	return v.run(ctx, "", nil, nil, "vmrun", "-T", hostType(), "revertToSnapshot", vm.Name, vm.Snapshot)
}

func (v vmware) Start(ctx context.Context, vm config.VM) error {
	return v.run(ctx, "", nil, nil, "vmrun", "-T", hostType(), "start", vm.Name, "nogui")
}

func (v vmware) Stop(ctx context.Context, vm config.VM) error {
	return v.run(ctx, "", nil, nil, "vmrun", "-T", hostType(), "stop", vm.Name, "hard")
}

func (v vmware) List(ctx context.Context) ([]Info, error) {
	var out bytes.Buffer
	if err := v.run(ctx, "", nil, &out, "vmrun", "-T", hostType(), "list"); err != nil {
		return nil, err
	}
	var res []Info
	for i, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if i == 0 || strings.TrimSpace(l) == "" { // "Total running VMs: N"
			continue
		}
		res = append(res, Info{Provider: "vmware", Name: strings.TrimSpace(l), State: "running"})
	}
	return res, nil
}

func (v vmware) SSHArgs(ctx context.Context, vm config.VM) ([]string, error) {
	if vm.SSH != "" {
		return sshArgv(vm.SSH), nil
	}
	var out bytes.Buffer
	if err := v.run(ctx, "", nil, &out, "vmrun", "-T", hostType(), "getGuestIPAddress", vm.Name, "-wait"); err != nil {
		return nil, err
	}
	ip := strings.TrimSpace(out.String())
	if ip == "" {
		return nil, fmt.Errorf("vmware: no guest IP for %s; set ssh in the vm config", vm.Name)
	}
	return sshArgv("ci@" + ip), nil
}

// ---------- Vagrant ----------

type vagrant struct{ run Commander }

func (vagrant) Name() string   { return "vagrant" }
func (vagrant) Binary() string { return "vagrant" }

func (v vagrant) Reset(ctx context.Context, vm config.VM) error {
	return v.run(ctx, vm.Dir, nil, nil, "vagrant", "snapshot", "restore", vm.Name, vm.Snapshot)
}

func (v vagrant) Start(ctx context.Context, vm config.VM) error {
	return v.run(ctx, vm.Dir, nil, nil, "vagrant", "up", vm.Name)
}

func (v vagrant) Stop(ctx context.Context, vm config.VM) error {
	return v.run(ctx, vm.Dir, nil, nil, "vagrant", "halt", vm.Name, "--force")
}

func (v vagrant) List(ctx context.Context) ([]Info, error) {
	var out bytes.Buffer
	if err := v.run(ctx, "", nil, &out, "vagrant", "global-status", "--machine-readable"); err != nil {
		return nil, err
	}
	var res []Info
	for _, l := range strings.Split(out.String(), "\n") {
		f := strings.Split(l, ",")
		if len(f) >= 4 && f[2] == "machine-id" {
			res = append(res, Info{Provider: "vagrant", Name: f[3]})
		}
	}
	return res, nil
}

func (v vagrant) SSHArgs(_ context.Context, vm config.VM) ([]string, error) {
	if vm.SSH != "" {
		return sshArgv(vm.SSH), nil
	}
	// `vagrant ssh <name> -c <cmd>` is the documented one-shot form.
	return []string{"vagrant", "ssh", vm.Name, "-c"}, nil
}

func sshArgv(target string) []string {
	return []string{"ssh", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=20", target}
}

// Available reports whether the provider's CLI is on PATH.
func Available(p Provider) bool {
	_, err := exec.LookPath(p.Binary())
	return err == nil
}
