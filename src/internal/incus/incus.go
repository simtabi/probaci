// Package incus finds a Linux VM to serve as a remote Incus and Docker engine,
// installs and turns on what it lacks, and checks that this machine reaches it
// over SSH and through a Docker context.
//
// The VM side goes through VMPal's own CLI (`vmpal list`, `vmpal start`,
// `vmpal exec --admin`), which runs commands in the guest without SSH, so a guest
// whose SSH is off, or whose host key changed, can still be repaired. The host
// side uses only ssh and docker. The SSH host itself (its alias, key and host-key
// pin) is not written here: that belongs to the tool that manages ~/.ssh, and the
// report names the command that fixes it (authama's when it is installed).
package incus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/simtabi/local-ci/src/internal/vm"
)

// VM is one VMPal virtual machine, as `vmpal list --json` reports it.
type VM struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Guest  string `json:"guest"`
	State  string `json:"state"`
	System string `json:"system"`
}

// Probe is what a guest has, read as root through VMPal.
type Probe struct {
	User          string   `json:"user"`
	OS            string   `json:"os"`
	OSLike        string   `json:"os_like,omitempty"`
	Docker        bool     `json:"docker"`
	DockerActive  bool     `json:"docker_active"`
	Incus         bool     `json:"incus"`
	IncusInit     bool     `json:"incus_initialised"`
	SSHD          bool     `json:"sshd"`
	SSHActive     bool     `json:"ssh_active"`
	InDocker      bool     `json:"user_in_docker"`
	InIncusAdmin  bool     `json:"user_in_incus_admin"`
	KeyAuthorized bool     `json:"key_authorized"`
	HostKeys      []string `json:"host_key_fingerprints"`
}

// Candidate is a VM with its probe and how well it fits.
type Candidate struct {
	VM     VM       `json:"vm"`
	Probe  *Probe   `json:"probe,omitempty"`
	Score  int      `json:"score"`
	Why    []string `json:"why"`
	Reason string   `json:"skipped,omitempty"`
}

// Step is one change to the guest. Every step runs as root through VMPal.
type Step struct {
	Name   string `json:"name"`
	Why    string `json:"why"`
	Script string `json:"script"`
}

// Runner reaches VMPal, ssh and docker. Run is the vm package's Commander, so
// tests replace the external commands the same way.
type Runner struct {
	Run vm.Commander
}

func (r Runner) run() vm.Commander {
	if r.Run == nil {
		return vm.Exec
	}
	return r.Run
}

// Available reports whether VMPal's CLI is on PATH.
func Available() bool {
	_, err := exec.LookPath("vmpal")
	return err == nil
}

// List returns VMPal's Linux VMs.
func (r Runner) List(ctx context.Context) ([]VM, error) {
	var out bytes.Buffer
	if err := r.run()(ctx, "", nil, &out, "vmpal", "list", "--json"); err != nil {
		return nil, fmt.Errorf("vmpal list: %w", err)
	}
	var doc struct {
		VMs []VM `json:"vms"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		return nil, fmt.Errorf("vmpal list: unexpected output: %w", err)
	}
	var linux []VM
	for _, v := range doc.VMs {
		if v.Guest == "linux" {
			linux = append(linux, v)
		}
	}
	return linux, nil
}

// Account returns the guest account VMPal signs in as.
func (r Runner) Account(ctx context.Context, v VM) (string, error) {
	var out bytes.Buffer
	if err := r.run()(ctx, "", nil, &out, "vmpal", "info", v.ID, "--json"); err != nil {
		return "", fmt.Errorf("vmpal info %s: %w", v.Name, err)
	}
	var doc struct {
		Account struct {
			UserName string `json:"userName"`
		} `json:"account"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		return "", fmt.Errorf("vmpal info %s: unexpected output: %w", v.Name, err)
	}
	if doc.Account.UserName == "" {
		return "", fmt.Errorf("vmpal does not know %s's account; pass --user", v.Name)
	}
	return doc.Account.UserName, nil
}

// Start starts a VM and waits until it can run commands.
func (r Runner) Start(ctx context.Context, v VM) error {
	return r.run()(ctx, "", nil, nil, "vmpal", "start", v.ID, "--wait", "--background")
}

// admin runs a shell script as root in the guest.
func (r Runner) admin(ctx context.Context, v VM, script string, env map[string]string, out *bytes.Buffer) error {
	args := []string{"exec", v.ID, "--admin", "--timeout", "30m"}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--env", k+"="+env[k])
	}
	args = append(args, "--", "/bin/sh", "-c", script)
	return r.run()(ctx, "", nil, out, "vmpal", args...)
}

// probeScript prints one key=value line per fact. It changes nothing.
const probeScript = `u="$LOCALCI_USER"
b() { if "$@" >/dev/null 2>&1; then echo 1; else echo 0; fi; }
ingroup() { id -nG "$u" 2>/dev/null | tr ' ' '\n' | grep -qx "$1"; }
[ -r /etc/os-release ] && . /etc/os-release
echo "os=${ID:-unknown}"
echo "os_like=${ID_LIKE:-}"
echo "docker=$(b command -v docker)"
echo "docker_active=$(b systemctl is-active --quiet docker)"
echo "incus=$(b command -v incus)"
echo "incus_init=$(b sh -c 'incus storage list -f csv 2>/dev/null | grep -q .')"
echo "sshd=$(b test -x /usr/sbin/sshd)"
echo "ssh_active=$(b sh -c 'systemctl is-active --quiet ssh || systemctl is-active --quiet sshd')"
echo "in_docker=$(b ingroup docker)"
echo "in_incus_admin=$(b ingroup incus-admin)"
home=$(getent passwd "$u" | cut -d: -f6)
if [ -n "$LOCALCI_PUBKEY" ]; then echo "key=$(b grep -qxF "$LOCALCI_PUBKEY" "$home/.ssh/authorized_keys")"; else echo "key=0"; fi
for f in /etc/ssh/ssh_host_*_key.pub; do [ -r "$f" ] && echo "hostkey=$(ssh-keygen -lf "$f" | awk '{print $2}')"; done
true`

// Probe reads what the guest has. pubkey may be empty.
func (r Runner) Probe(ctx context.Context, v VM, user, pubkey string) (*Probe, error) {
	var out bytes.Buffer
	if err := r.admin(ctx, v, probeScript, map[string]string{"LOCALCI_USER": user, "LOCALCI_PUBKEY": pubkey}, &out); err != nil {
		return nil, fmt.Errorf("probe %s: %w", v.Name, err)
	}
	return ParseProbe(user, out.String()), nil
}

// ParseProbe turns the probe script's output into a Probe.
func ParseProbe(user, s string) *Probe {
	p := &Probe{User: user}
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		k, val, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		on := val == "1"
		switch k {
		case "os":
			p.OS = val
		case "os_like":
			p.OSLike = val
		case "docker":
			p.Docker = on
		case "docker_active":
			p.DockerActive = on
		case "incus":
			p.Incus = on
		case "incus_init":
			p.IncusInit = on
		case "sshd":
			p.SSHD = on
		case "ssh_active":
			p.SSHActive = on
		case "in_docker":
			p.InDocker = on
		case "in_incus_admin":
			p.InIncusAdmin = on
		case "key":
			p.KeyAuthorized = on
		case "hostkey":
			if val != "" {
				p.HostKeys = append(p.HostKeys, val)
			}
		}
	}
	return p
}

// Score ranks a probed VM: one already running Incus and Docker is the best fit,
// and a name that says incus breaks ties.
func Score(v VM, p *Probe) (int, []string) {
	score, why := 0, []string{}
	add := func(n int, s string) { score += n; why = append(why, s) }
	if p.IncusInit {
		add(4, "Incus initialised")
	} else if p.Incus {
		add(3, "Incus installed")
	}
	if p.Docker {
		add(2, "Docker installed")
	}
	if p.SSHActive {
		add(1, "SSH running")
	}
	if strings.Contains(strings.ToLower(v.Name), "incus") {
		add(2, "named incus")
	}
	return score, why
}

// Pick chooses the best-scoring probed candidate. A tie at the top is an error,
// so a choice is never made by list order.
func Pick(cands []Candidate) (*Candidate, error) {
	var probed []Candidate
	for _, c := range cands {
		if c.Probe != nil {
			probed = append(probed, c)
		}
	}
	if len(probed) == 0 {
		return nil, errors.New("no running Linux VM could be probed")
	}
	sort.SliceStable(probed, func(i, j int) bool { return probed[i].Score > probed[j].Score })
	if len(probed) > 1 && probed[0].Score == probed[1].Score {
		return nil, fmt.Errorf("%s and %s fit equally well; pass --vm", probed[0].VM.Name, probed[1].VM.Name)
	}
	return &probed[0], nil
}

// Find probes VMPal's Linux VMs and ranks them. With name, only that VM is
// considered, and start lets it be started when it is not running. user
// overrides the account VMPal signs in as; pubkey may be empty.
func (r Runner) Find(ctx context.Context, name, user, pubkey string, start bool) ([]Candidate, error) {
	vms, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	var cands []Candidate
	for _, v := range vms {
		if name != "" && v.Name != name && v.ID != name {
			continue
		}
		c := Candidate{VM: v, Why: []string{}}
		if v.State != "running" {
			if !start || name == "" {
				c.Reason = v.State + " (pass --vm " + v.Name + " --start to use it)"
				cands = append(cands, c)
				continue
			}
			if err := r.Start(ctx, v); err != nil {
				c.Reason = "could not start: " + err.Error()
				cands = append(cands, c)
				continue
			}
			c.VM.State = "running"
		}
		u := user
		if u == "" {
			if u, err = r.Account(ctx, v); err != nil {
				c.Reason = err.Error()
				cands = append(cands, c)
				continue
			}
		}
		p, err := r.Probe(ctx, v, u, pubkey)
		if err != nil {
			c.Reason = err.Error()
			cands = append(cands, c)
			continue
		}
		c.Probe = p
		c.Score, c.Why = Score(v, p)
		cands = append(cands, c)
	}
	if name != "" && len(cands) == 0 {
		return nil, fmt.Errorf("VMPal has no Linux VM named %q", name)
	}
	return cands, nil
}

func debianLike(p *Probe) bool {
	return p.OS == "debian" || p.OS == "ubuntu" || strings.Contains(" "+p.OSLike+" ", " debian ") || strings.Contains(" "+p.OSLike+" ", " ubuntu ")
}

// Plan lists the steps that bring the guest to a working engine, in order. A
// guest that already has everything gets no steps.
func Plan(p *Probe, pubkey string) ([]Step, error) {
	var steps []Step
	var pkgs []string
	if !p.SSHD {
		pkgs = append(pkgs, "openssh-server")
	}
	if !p.Docker {
		pkgs = append(pkgs, "docker.io")
	}
	if !p.Incus {
		pkgs = append(pkgs, "incus")
	}
	if len(pkgs) > 0 {
		if !debianLike(p) {
			return nil, fmt.Errorf("the guest runs %s, and only Debian and Ubuntu guests are set up automatically; install %s yourself and run setup again", p.OS, strings.Join(pkgs, ", "))
		}
		steps = append(steps, Step{
			Name:   "install " + strings.Join(pkgs, " "),
			Why:    "missing from the guest",
			Script: "export DEBIAN_FRONTEND=noninteractive; apt-get update -q && apt-get install -y -q --no-install-recommends " + strings.Join(pkgs, " "),
		})
	}
	if !p.SSHActive {
		steps = append(steps, Step{Name: "enable ssh", Why: "this machine reaches the engine over SSH", Script: "systemctl enable --now ssh 2>/dev/null || systemctl enable --now sshd"})
	}
	if !p.DockerActive {
		steps = append(steps, Step{Name: "enable docker", Why: "the Docker context needs the daemon", Script: "systemctl enable --now docker"})
	}
	if !p.IncusInit {
		steps = append(steps, Step{Name: "initialise incus", Why: "Incus has no storage pool or network yet", Script: "incus admin init --minimal"})
	}
	var groups []string
	if !p.InDocker {
		groups = append(groups, "docker")
	}
	if !p.InIncusAdmin {
		groups = append(groups, "incus-admin")
	}
	if len(groups) > 0 {
		steps = append(steps, Step{
			Name:   "add " + p.User + " to " + strings.Join(groups, ", "),
			Why:    "the SSH user runs docker and incus without sudo (both groups are root-equivalent)",
			Script: "usermod -aG " + strings.Join(groups, ",") + " " + shellQuote(p.User),
		})
	}
	if pubkey != "" && !p.KeyAuthorized {
		steps = append(steps, Step{
			Name: "authorize the SSH key for " + p.User,
			Why:  "the key this machine's SSH host uses is not in the guest's authorized_keys",
			Script: `u="$LOCALCI_USER"; h=$(getent passwd "$u" | cut -d: -f6); g=$(id -gn "$u"); ` +
				`install -d -m 700 -o "$u" -g "$g" "$h/.ssh" && f="$h/.ssh/authorized_keys" && ` +
				`{ if [ -s "$f" ] && [ -n "$(tail -c 1 "$f")" ]; then echo; fi; printf '%s\n' "$LOCALCI_PUBKEY"; } >> "$f" && ` + // the last key may have no newline
				`chown "$u:$g" "$f" && chmod 600 "$f"`,
		})
	}
	return steps, nil
}

// Apply runs the steps in order and stops at the first that fails.
func (r Runner) Apply(ctx context.Context, v VM, user, pubkey string, steps []Step) error {
	env := map[string]string{"LOCALCI_USER": user, "LOCALCI_PUBKEY": pubkey}
	for _, s := range steps {
		var out bytes.Buffer
		if err := r.admin(ctx, v, s.Script, env, &out); err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// HostCheck is what this machine sees of the engine.
type HostCheck struct {
	Alias         string   `json:"alias"`
	Defined       bool     `json:"ssh_host_defined"`
	IdentityFile  string   `json:"identity_file,omitempty"`
	SSH           string   `json:"ssh"` // ok, host-key-changed, auth-failed, unreachable, undefined
	SSHDetail     string   `json:"ssh_detail,omitempty"`
	Context       string   `json:"docker_context"` // ok, created, missing, wrong-endpoint, no-docker
	DockerVersion string   `json:"docker_version,omitempty"`
	IncusVersion  string   `json:"incus_server_version,omitempty"`
	Fixes         []string `json:"fixes,omitempty"`
}

// ResolveHost reads what ssh would use for alias: whether a host is defined
// (ssh would not just connect to the bare alias, because a HostName or
// ProxyCommand is set) and every IdentityFile it would try, in order. ssh -G
// prints the hostname lowercased, so the comparison ignores case.
func (r Runner) ResolveHost(ctx context.Context, alias string) (defined bool, identities []string, err error) {
	var out bytes.Buffer
	if err := r.run()(ctx, "", nil, &out, "ssh", "-G", alias); err != nil {
		return false, nil, fmt.Errorf("ssh -G %s: %w", alias, err)
	}
	host, proxy := "", ""
	for _, l := range strings.Split(out.String(), "\n") {
		k, val, _ := strings.Cut(strings.TrimSpace(l), " ")
		switch k {
		case "hostname":
			host = val
		case "proxycommand":
			proxy = val
		case "identityfile":
			identities = append(identities, val)
		}
	}
	return !strings.EqualFold(host, alias) || (proxy != "" && proxy != "none"), identities, nil
}

// FirstPublicKey returns the first identity whose .pub can be read. ssh lists
// its default identities (id_rsa first) even for a host that names none, so
// the first entry is not necessarily a key that exists.
func FirstPublicKey(identities []string) (key, file string, err error) {
	for _, id := range identities {
		if k, err := PublicKey(id); err == nil {
			return k, id + ".pub", nil
		}
	}
	return "", "", fmt.Errorf("none of %s has a readable .pub; pass --key", strings.Join(identities, ", "))
}

// PublicKey reads identity + ".pub", expanding a leading ~.
func PublicKey(identity string) (string, error) {
	if identity == "" {
		return "", errors.New("the SSH host names no IdentityFile")
	}
	if strings.HasPrefix(identity, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		identity = filepath.Join(home, identity[2:])
	}
	b, err := os.ReadFile(identity + ".pub")
	if err != nil {
		return "", fmt.Errorf("read the public key: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// ClassifySSH names an ssh failure from its stderr.
func ClassifySSH(stderr string) string {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "host key verification failed"), strings.Contains(s, "remote host identification has changed"), strings.Contains(s, "host key for") && strings.Contains(s, "has changed"):
		return "host-key-changed"
	case strings.Contains(s, "permission denied"):
		return "auth-failed"
	default:
		return "unreachable"
	}
}

// CheckHost tests SSH, the Docker context and both engines from this machine.
// It creates the Docker context when SSH works and the context is missing; it
// changes nothing else.
func (r Runner) CheckHost(ctx context.Context, alias string, defined bool, haveDocker bool) HostCheck {
	h := HostCheck{Alias: alias, Defined: defined, SSH: "undefined", Context: "missing"}
	if !defined {
		return h
	}
	ssh := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=20", alias}
	var out bytes.Buffer
	if err := r.run()(ctx, "", nil, &out, "ssh", append(ssh, "true")...); err != nil {
		var ee *vm.ExitError
		detail := err.Error()
		if errors.As(err, &ee) {
			detail = ee.Stderr
		}
		h.SSH, h.SSHDetail = ClassifySSH(detail), firstLine(detail)
	} else {
		h.SSH = "ok"
	}
	if h.SSH == "ok" {
		out.Reset()
		if err := r.run()(ctx, "", nil, &out, "ssh", append(ssh, "incus", "version")...); err == nil {
			for _, l := range strings.Split(out.String(), "\n") {
				if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Server version:"); ok {
					h.IncusVersion = strings.TrimSpace(v)
				}
			}
		}
	}
	if !haveDocker {
		h.Context = "no-docker"
		return h
	}
	want := "ssh://" + alias
	out.Reset()
	if err := r.run()(ctx, "", nil, &out, "docker", "context", "inspect", alias, "--format", "{{.Endpoints.docker.Host}}"); err != nil {
		if h.SSH == "ok" {
			if err := r.run()(ctx, "", nil, nil, "docker", "context", "create", alias, "--description", "Incus VM engine (local-ci vm incus setup)", "--docker", "host="+want); err == nil {
				h.Context = "created"
			}
		}
	} else if strings.TrimSpace(out.String()) == want {
		h.Context = "ok"
	} else {
		h.Context = "wrong-endpoint"
	}
	if h.SSH == "ok" && (h.Context == "ok" || h.Context == "created") {
		out.Reset()
		if err := r.run()(ctx, "", nil, &out, "docker", "--context", alias, "version", "--format", "{{.Server.Version}}"); err == nil {
			h.DockerVersion = strings.TrimSpace(out.String())
		}
	}
	return h
}

// Fixes says what to run for each problem the host check found.
func Fixes(h HostCheck, v VM, p *Probe, haveAuthama bool) []string {
	var f []string
	user := ""
	if p != nil {
		user = p.User
	}
	switch h.SSH {
	case "undefined":
		if haveAuthama {
			f = append(f, fmt.Sprintf("authama ssh vm add <profile> %s --hypervisor vmpal --vm %s --user %s", h.Alias, shellQuote(v.Name), user))
		} else {
			f = append(f, fmt.Sprintf("add a Host %s block to ~/.ssh/config for %s@<the VM's address from `vmpal info %s`>", h.Alias, user, shellQuote(v.Name)))
		}
	case "host-key-changed":
		pin := "the guest's host key fingerprints are " + strings.Join(hostKeys(p), ", ") + "; compare them with what ssh offers, then "
		if haveAuthama {
			f = append(f, pin+"run: authama ssh vm sync --repin")
		} else {
			f = append(f, pin+"run: ssh-keygen -R "+h.Alias)
		}
	case "auth-failed":
		f = append(f, "the guest refused the key: run setup again, or check that the SSH host's User is "+user)
	case "unreachable":
		f = append(f, "ssh could not reach "+h.Alias+": "+h.SSHDetail)
	}
	if h.SSH == "ok" && h.IncusVersion == "" {
		f = append(f, "incus over SSH did not answer: an existing shared connection keeps the old groups; run: ssh -O exit "+h.Alias)
	}
	switch h.Context {
	case "wrong-endpoint":
		f = append(f, "docker context "+h.Alias+" points elsewhere: docker context update "+h.Alias+" --docker host=ssh://"+h.Alias)
	case "no-docker":
		f = append(f, "install the docker CLI on this machine to use the engine through a Docker context")
	}
	return f
}

func hostKeys(p *Probe) []string {
	if p == nil {
		return nil
	}
	return p.HostKeys
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
