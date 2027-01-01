package fleet

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
)

// maker is a program that makes and runs VMs on this computer: VMPal on a Mac, Incus on
// Linux.
type maker interface {
	list(ctx context.Context) ([]vmInfo, error)
	info(ctx context.Context, name string) (vmInfo, error)
	// create makes a VM and leaves it running. For a macOS VM it writes the password of its
	// account to the file.
	create(ctx context.Context, name string, of System, processor, password string) error
	start(ctx context.Context, name string) error
	stop(ctx context.Context, name string) error
	// fill runs a script of this computer in the VM as its administrator, and returns what
	// that prints.
	fill(ctx context.Context, name, guest, script, password string) (string, error)
	rename(ctx context.Context, name, to string) error
	// discard deletes a VM for good, also a running one.
	discard(ctx context.Context, name string) error
	// remove deletes a VM that is shut down, to the Trash where there is one.
	remove(ctx context.Context, name string) error
	// job is the command that does one job in a clone of the pool's VM and deletes that.
	job(ctx context.Context, p Pool, platform, guest, name, registration string) ([]string, error)
}

// VMProgram finds the program that makes VMs on this computer.
func VMProgram() (string, error) {
	if runtime.GOOS == "linux" {
		return exec.LookPath("incus")
	}
	return exec.LookPath("vmpal")
}

// NoVMs is what to say where there is no such program.
const NoVMs = "VMs for jobs need VMPal and its vmpal command on a Mac, or Incus on Linux"

// KeepsRemoved reports whether an image that is removed can be brought back.
func KeepsRemoved() bool { return runtime.GOOS != "linux" }

// HostProcessor is the processor to make an image for when nobody says: that of this
// computer with Incus, which emulates none, and arm64 on a Mac.
func HostProcessor() string {
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		return "x64"
	}
	return "arm64"
}

// Makes reports whether images of a system can be made on this computer.
func Makes(s System, processor string) bool {
	if runtime.GOOS == "linux" {
		return s.Incus != "" && processor == HostProcessor()
	}
	return s.From[processor] != ""
}

func there(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

func makerOf(bin string) maker {
	if filepath.Base(bin) == "incus" {
		return incusVMs{bin}
	}
	return vmpalVMs{bin}
}

// makeVM runs one command of the program and returns what it prints.
func makeVM(ctx context.Context, bin string, limit time.Duration, args ...string) (string, error) {
	if bin == "" {
		return "", exitcode.New(exitcode.Environment, NoVMs)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		if why := (*exitcode.Error)(nil); errors.As(context.Cause(ctx), &why) {
			return "", why
		}
		var said *exec.ExitError
		if errors.As(err, &said) && len(said.Stderr) > 0 {
			err = errors.New(lastLine(string(said.Stderr)))
		}
		return "", exitcode.New(exitcode.Environment, "%s %s: %s", filepath.Base(bin), args[0], clean(err.Error()))
	}
	return string(out), nil
}

// vmpalVMs is VMPal.
type vmpalVMs struct{ bin string }

func (v vmpalVMs) do(ctx context.Context, limit time.Duration, args ...string) error {
	_, err := makeVM(ctx, v.bin, limit, args...)
	return err
}

func (v vmpalVMs) list(ctx context.Context) ([]vmInfo, error) {
	out, err := makeVM(ctx, v.bin, time.Minute, "list", "--json")
	if err != nil {
		return nil, err
	}
	var there struct{ VMs []vmInfo }
	if err := json.Unmarshal([]byte(out), &there); err != nil {
		return nil, exitcode.New(exitcode.Environment, "vmpal lists its VMs in a form probaci does not know")
	}
	for i := range there.VMs {
		there.VMs[i].Guest = strings.ToLower(there.VMs[i].Guest)
	}
	return there.VMs, nil
}

func (v vmpalVMs) info(ctx context.Context, name string) (vmInfo, error) {
	var vm vmInfo
	out, err := makeVM(ctx, v.bin, time.Minute, "info", name, "--json")
	if err != nil {
		return vm, err
	}
	if err := json.Unmarshal([]byte(out), &vm); err != nil {
		return vm, exitcode.New(exitcode.Environment, "vmpal describes %s in a form probaci does not know", name)
	}
	vm.Guest = strings.ToLower(vm.Guest)
	return vm, nil
}

func (v vmpalVMs) create(ctx context.Context, name string, of System, processor, password string) error {
	args := []string{"create", of.From[processor], "--name", name, "--cpus", "4", "--memory", "8", "--disk", "60", "--wait", "--timeout", "3h", "--json"}
	switch of.Guest {
	case "linux":
		args = append(args, "--terminal-only")
	case "macos":
		args = append(args, "--password-file", password)
	}
	return v.do(ctx, 3*time.Hour+time.Minute, args...)
}

func (v vmpalVMs) start(ctx context.Context, name string) error {
	return v.do(ctx, 15*time.Minute, "start", name, "--background", "--wait")
}

func (v vmpalVMs) stop(ctx context.Context, name string) error {
	return v.do(ctx, 6*time.Minute, "stop", name)
}

func (v vmpalVMs) fill(ctx context.Context, name, guest, script, password string) (string, error) {
	to, run := "/tmp/probaci-prepare.sh", []string{"--admin", "--timeout", "2h", "--", "/bin/bash", "/tmp/probaci-prepare.sh"}
	switch guest {
	case "macos": // vmpal's --admin waits there for someone to agree in the VM, so sudo does it
		to, run = "probaci-prepare.sh", []string{"--timeout", "2h", "--", "/bin/bash", "probaci-prepare.sh"}
	case "windows":
		to = `C:\Users\Public\probaci-prepare.ps1`
		run = []string{"--admin", "--timeout", "2h", "--", "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", to}
	}
	copies := [][2]string{{script, to}}
	if password != "" {
		copies = append(copies, [2]string{password, "probaci-password"})
	}
	for _, c := range copies {
		if err := v.do(ctx, 5*time.Minute, "cp", c[0], name+":"+c[1]); err != nil {
			return "", err
		}
	}
	return makeVM(ctx, v.bin, 2*time.Hour, append([]string{"exec", name}, run...)...)
}

func (v vmpalVMs) rename(ctx context.Context, name, to string) error {
	return v.do(ctx, time.Minute, "set", name, "--name", to)
}

func (v vmpalVMs) discard(ctx context.Context, name string) error {
	return v.do(ctx, 5*time.Minute, "delete", name, "--force", "--permanently")
}

func (v vmpalVMs) remove(ctx context.Context, name string) error {
	return v.do(ctx, 5*time.Minute, "delete", name)
}

func (v vmpalVMs) job(_ context.Context, p Pool, platform, guest, name, registration string) ([]string, error) {
	return append([]string{v.bin}, VMArgs(p, platform, guest, name, registration)...), nil
}

// incusVMs is Incus. A clone of its containers is a container, which shares the kernel of
// this computer; what `image build` makes is a VM.
type incusVMs struct{ bin string }

func (v incusVMs) do(ctx context.Context, limit time.Duration, args ...string) error {
	_, err := makeVM(ctx, v.bin, limit, args...)
	return err
}

// incusOne is what Incus says of one of its instances, as far as it is needed here.
type incusOne struct {
	Name     string                       `json:"name"`
	Status   string                       `json:"status"`
	Config   map[string]string            `json:"config"`
	Expanded map[string]string            `json:"expanded_config"`
	Devices  map[string]map[string]string `json:"expanded_devices"`
}

func (v incusVMs) all(ctx context.Context) ([]incusOne, error) {
	out, err := makeVM(ctx, v.bin, time.Minute, "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	var there []incusOne
	if err := json.Unmarshal([]byte(out), &there); err != nil {
		return nil, exitcode.New(exitcode.Environment, "incus lists its VMs in a form probaci does not know")
	}
	return there, nil
}

func (v incusVMs) one(ctx context.Context, name string) (incusOne, error) {
	there, err := v.all(ctx)
	if err != nil {
		return incusOne{}, err
	}
	at := slices.IndexFunc(there, func(o incusOne) bool { return o.Name == name })
	if at < 0 {
		return incusOne{}, exitcode.New(exitcode.Environment, "incus has no VM named %s", name)
	}
	if there[at].Expanded["security.privileged"] == "true" {
		return incusOne{}, exitcode.New(exitcode.Environment, "%s is a privileged container, whose root is that of this computer; jobs need one without security.privileged, or a VM", name)
	}
	return there[at], nil
}

func (o incusOne) vm() vmInfo {
	guest := "linux"
	if strings.Contains(strings.ToLower(o.Expanded["image.os"]), "windows") {
		guest = "windows"
	}
	return vmInfo{ID: o.Config["volatile.uuid"], Name: o.Name, Guest: guest, State: strings.ToLower(o.Status)}
}

func (v incusVMs) list(ctx context.Context) ([]vmInfo, error) {
	there, err := v.all(ctx)
	out := []vmInfo{}
	for _, o := range there {
		out = append(out, o.vm())
	}
	return out, err
}

func (v incusVMs) info(ctx context.Context, name string) (vmInfo, error) {
	o, err := v.one(ctx, name)
	return o.vm(), err
}

func (v incusVMs) create(ctx context.Context, name string, of System, processor, _ string) error {
	switch {
	case of.Incus == "":
		return exitcode.New(exitcode.Usage, "with Incus probaci makes images of ubuntu and centos, not of %s", of.Name)
	case processor != HostProcessor():
		return exitcode.New(exitcode.Usage, "with Incus an image is for the processor of this computer, %s, not for %s", HostProcessor(), processor)
	case !there("/dev/kvm"):
		return exitcode.New(exitcode.Environment, "this computer cannot run VMs: it has no /dev/kvm. Turn virtualization on in its firmware, or make a container with incus launch, stop it, and ready it with probaci runners vm prepare; jobs then share this computer's kernel")
	}
	// The images of Incus's own server are not signed for Secure Boot.
	if err := v.do(ctx, time.Hour, "launch", of.Incus, name, "--vm", "--config", "limits.cpu=4", "--config", "limits.memory=8GiB", "--config", "security.secureboot=false", "--device", "root,size=60GiB"); err != nil {
		return err
	}
	return v.awaken(ctx, name)
}

// upIncus waits until a system answers, has a way out and has started its services: before
// that, nothing can be asked of systemd, and Docker is not there yet.
const upIncus = `n=0
until "$1" exec -T "$2" -- true </dev/null 2>/dev/null; do n=$((n+1)); [ $n -lt 300 ] || { echo "$2 does not answer" >&2; exit 1; }; sleep 1; done
"$1" exec -T "$2" -- sh -c 'n=0; until { ip -o route show default; ip -6 -o route show default; } 2>/dev/null | grep -q .; do n=$((n+1)); [ $n -lt 60 ] || { echo "it has no network" >&2; exit 1; }; sleep 1; done
n=0; while command -v systemctl >/dev/null && [ $n -lt 120 ]; do case "$(systemctl is-system-running 2>/dev/null)" in running|degraded|maintenance) break ;; esac; n=$((n+1)); sleep 1; done' </dev/null`

func (v incusVMs) awaken(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/bin/sh", "-c", upIncus, "sh", v.bin, name).CombinedOutput(); err != nil {
		return exitcode.New(exitcode.Environment, "%s did not start: %s", name, cmp.Or(lastLine(clean(string(out))), err.Error()))
	}
	return nil
}

func (v incusVMs) start(ctx context.Context, name string) error {
	o, err := v.one(ctx, name)
	if err != nil {
		return err
	}
	if o.Status != "Running" { // a second try finds it so
		if err := v.do(ctx, 5*time.Minute, "start", name); err != nil {
			return err
		}
	}
	return v.awaken(ctx, name)
}

func (v incusVMs) stop(ctx context.Context, name string) error {
	return v.do(ctx, 6*time.Minute, "stop", name, "--timeout", "300")
}

func (v incusVMs) fill(ctx context.Context, name, _, script, _ string) (string, error) {
	const to = "/root/probaci-prepare.sh"
	if err := v.do(ctx, 5*time.Minute, "file", "push", "--mode", "0600", script, name+to); err != nil {
		return "", err
	}
	// Not every image has an account; jobs run as the first one.
	const account = `id -un 1000 >/dev/null 2>&1 || useradd --create-home --uid 1000 --shell /bin/bash ci || exit; /bin/bash "$1"; code=$?; rm -f "$1"; exit $code`
	return makeVM(ctx, v.bin, 2*time.Hour, "exec", "-T", name, "--", "/bin/sh", "-c", account, "sh", to)
}

func (v incusVMs) rename(ctx context.Context, name, to string) error {
	return v.do(ctx, time.Minute, "rename", name, to)
}

func (v incusVMs) discard(ctx context.Context, name string) error {
	return v.do(ctx, 5*time.Minute, "delete", "--force", name)
}

func (v incusVMs) remove(ctx context.Context, name string) error {
	return v.do(ctx, 5*time.Minute, "delete", name)
}

// incusNet is a network of Incus for clones only, and the list of rules it has. From it
// they reach the internet, but neither this computer, nor its network, nor each other.
const incusNet = "probaci"

// private are the addresses of this computer's own networks, and where clouds answer
// what a server may do.
const private = "10.0.0.0/8,100.64.0.0/10,169.254.0.0/16,172.16.0.0/12,192.168.0.0/16"

func (v incusVMs) network(ctx context.Context) error {
	out, err := makeVM(ctx, v.bin, time.Minute, "network", "list", "--format", "json")
	if err != nil {
		return err
	}
	var there []struct {
		Name   string            `json:"name"`
		Config map[string]string `json:"config"`
	}
	if err := json.Unmarshal([]byte(out), &there); err != nil {
		return exitcode.New(exitcode.Environment, "incus lists its networks in a form probaci does not know")
	}
	for _, n := range there {
		if n.Name != incusNet {
			continue
		}
		if n.Config["security.acls"] != incusNet || n.Config["ipv6.address"] != "none" {
			return exitcode.New(exitcode.Environment, "the network %s of Incus is not as probaci makes it; remove it with incus network delete %s, and probaci makes it anew", incusNet, incusNet)
		}
		return nil
	}
	// The rules may be left from a network that was removed.
	if _, err := makeVM(ctx, v.bin, time.Minute, "network", "acl", "show", incusNet); err != nil {
		if err := v.do(ctx, time.Minute, "network", "acl", "create", incusNet); err != nil {
			return err
		}
		if err := v.do(ctx, time.Minute, "network", "acl", "rule", "add", incusNet, "egress", "action=reject", "destination="+private); err != nil {
			return errors.Join(err, v.do(ctx, time.Minute, "network", "acl", "delete", incusNet))
		}
	}
	return v.do(ctx, time.Minute, "network", "create", incusNet, "ipv6.address=none", "security.acls="+incusNet,
		"security.acls.default.egress.action=allow", "security.acls.default.ingress.action=allow")
}

// inIncus clones, waits for the clone, does the job in it and deletes it, also when it is
// asked to end. Of the devices the VM has, the clone keeps its disk: no folder of this
// computer, and a network of its own. It is ephemeral, so it does not outlive a restart.
const inIncus = `i=$1 base=$2 name=$3 cpus=$4 memory=$5 jit=$6 net=$7 job=$8 before=$9 after=${10}; shift 10
away() { trap '' TERM INT; "$i" delete --force "$name" >/dev/null 2>&1; }
trap 'away; exit 143' TERM INT
fail() { away; exit 125; }
"$i" copy "$base" "$name" --instance-only --ephemeral --config limits.cpu="$cpus" --config limits.memory="$memory" </dev/null || fail
for d in "$@"; do
  "$i" config device remove "$name" "$d" >/dev/null 2>&1
  [ "$d" = eth0 ] || "$i" config device add "$name" "$d" none >/dev/null || fail
done
"$i" config device add "$name" eth0 nic name=eth0 network="$net" security.port_isolation=true >/dev/null || fail
"$i" start "$name" </dev/null || fail
/bin/sh -c '@UP@' sh "$i" "$name" || fail
user="$("$i" exec -T "$name" -- id -un 1000 </dev/null)" && home="$("$i" exec -T "$name" -- sh -c 'eval echo "~$1"' sh "$user" </dev/null)" || fail
"$i" file push --uid 1000 --gid 1000 --mode 0600 "$jit" "$name$home/probaci-jit" || fail
[ -z "$before" ] || "$i" file push --uid 1000 --gid 1000 --mode 0600 "$before" "$name$home/probaci-before" || fail
[ -z "$after" ] || "$i" file push --uid 1000 --gid 1000 --mode 0600 "$after" "$name$home/probaci-after" || fail
timeout --foreground 24h "$i" exec -T "$name" -- runuser -u "$user" -- env --chdir="$home" HOME="$home" USER="$user" LOGNAME="$user" /bin/sh -c "$job" </dev/null &
wait $!; code=$?
away
exit $code`

func (v incusVMs) job(ctx context.Context, p Pool, platform, guest, name, registration string) ([]string, error) {
	base, err := v.one(ctx, p.Base())
	if err != nil {
		return nil, err
	}
	if err := v.network(ctx); err != nil {
		return nil, err
	}
	script := strings.Replace(inIncus, "@UP@", strings.ReplaceAll(upIncus, "'", `'\''`), 1)
	return append([]string{"/bin/sh", "-c", script, "sh", v.bin, p.Base(), name}, incusArgs(p, platform, guest, registration, base)...), nil
}

// incusArgs are the limits of a clone, what it does, and the devices it must not have.
func incusArgs(p Pool, platform, guest, registration string, base incusOne) []string {
	start := inGuest(platform, guest)
	args := []string{strconv.Itoa(p.CPUs), strings.TrimSuffix(p.Memory, "g") + "GiB", registration, incusNet, hooked(p, start[len(start)-1]), p.hooks().BeforeJob, p.hooks().AfterJob}
	var devices []string
	for d, is := range base.Devices {
		if is["type"] != "disk" || is["path"] != "/" {
			devices = append(devices, d)
		}
	}
	slices.Sort(devices)
	return append(args, devices...)
}
