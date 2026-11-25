package incus_test

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/incus"
	"github.com/simtabi/local-ci/src/internal/vm"
)

// fake answers each command by the first rule whose prefix matches its argv,
// and records every argv, so the exact commands are pinned.
type fake struct {
	rules []rule
	calls []string
}

type rule struct {
	prefix string
	out    string
	err    error
}

func (f *fake) run() vm.Commander {
	return func(_ context.Context, _ string, _ io.Reader, w io.Writer, name string, args ...string) error {
		argv := name + " " + strings.Join(args, " ")
		f.calls = append(f.calls, argv)
		for _, r := range f.rules {
			if strings.HasPrefix(argv, r.prefix) {
				if w != nil {
					io.WriteString(w, r.out)
				}
				return r.err
			}
		}
		return &vm.ExitError{Code: 1, Stderr: "no rule for " + argv}
	}
}

const listJSON = `{"vms":[
 {"id":"A","name":"gha-runner","guest":"linux","state":"running","system":"Ubuntu 26.04.1 LTS"},
 {"id":"B","name":"Incus Test (Ubuntu)","guest":"linux","state":"stopped","system":"Ubuntu 26.04.1 LTS"},
 {"id":"C","name":"win11","guest":"windows","state":"running","system":"Windows 11"}]}`

const fullProbe = "os=ubuntu\nos_like=debian\ndocker=1\ndocker_active=1\nincus=1\nincus_init=1\nsshd=1\nssh_active=1\nin_docker=1\nin_incus_admin=1\nkey=1\nhostkey=SHA256:aaa\nhostkey=SHA256:bbb\n"

const bareProbe = "os=ubuntu\nos_like=debian\ndocker=0\ndocker_active=0\nincus=0\nincus_init=0\nsshd=0\nssh_active=0\nin_docker=0\nin_incus_admin=0\nkey=0\n"

func TestListKeepsLinuxOnly(t *testing.T) {
	f := &fake{rules: []rule{{prefix: "vmpal list --json", out: listJSON}}}
	vms, err := incus.Runner{Run: f.run()}.List(context.Background())
	if err != nil || len(vms) != 2 || vms[0].Name != "gha-runner" || vms[1].ID != "B" {
		t.Fatalf("got %+v, %v", vms, err)
	}
}

func TestParseProbe(t *testing.T) {
	p := incus.ParseProbe("runner", fullProbe)
	if !p.Docker || !p.DockerActive || !p.Incus || !p.IncusInit || !p.SSHD || !p.SSHActive || !p.InDocker || !p.InIncusAdmin || !p.KeyAuthorized {
		t.Fatalf("every fact should be on: %+v", p)
	}
	if p.User != "runner" || p.OS != "ubuntu" || len(p.HostKeys) != 2 || p.HostKeys[1] != "SHA256:bbb" {
		t.Fatalf("got %+v", p)
	}
	if q := incus.ParseProbe("u", bareProbe); q.Docker || q.Incus || q.SSHActive || len(q.HostKeys) != 0 {
		t.Fatalf("every fact should be off: %+v", q)
	}
}

func TestPlanForABareGuestInstallsAndConfiguresEverythingInOrder(t *testing.T) {
	steps, err := incus.Plan(incus.ParseProbe("runner", bareProbe), "ssh-ed25519 AAAA test")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range steps {
		names = append(names, s.Name)
	}
	want := []string{
		"install openssh-server docker.io incus",
		"enable ssh",
		"enable docker",
		"initialise incus",
		"add runner to docker, incus-admin",
		"authorize the SSH key for runner",
	}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("steps:\n%v\nwant\n%v", names, want)
	}
	if !strings.Contains(steps[0].Script, "DEBIAN_FRONTEND=noninteractive") || !strings.Contains(steps[4].Script, "usermod -aG docker,incus-admin 'runner'") {
		t.Fatalf("scripts: %q / %q", steps[0].Script, steps[4].Script)
	}
}

func TestPlanForAFinishedGuestIsEmpty(t *testing.T) {
	steps, err := incus.Plan(incus.ParseProbe("runner", fullProbe), "ssh-ed25519 AAAA test")
	if err != nil || len(steps) != 0 {
		t.Fatalf("a guest with everything needs no steps, got %v, %v", steps, err)
	}
}

func TestPlanSkipsTheKeyWithoutOneAndRefusesNonDebianInstalls(t *testing.T) {
	p := incus.ParseProbe("runner", strings.Replace(fullProbe, "key=1", "key=0", 1))
	if steps, _ := incus.Plan(p, ""); len(steps) != 0 {
		t.Fatalf("no key to authorize, so no step: %v", steps)
	}
	if steps, _ := incus.Plan(p, "ssh-ed25519 AAAA test"); len(steps) != 1 || !strings.HasPrefix(steps[0].Name, "authorize") {
		t.Fatalf("a key that is missing is authorized: %v", steps)
	}
	fedora := incus.ParseProbe("u", strings.Replace(strings.Replace(bareProbe, "os=ubuntu", "os=fedora", 1), "os_like=debian", "os_like=rhel", 1))
	if _, err := incus.Plan(fedora, ""); err == nil || !strings.Contains(err.Error(), "fedora") {
		t.Fatalf("a non-Debian guest that lacks packages must be refused, got %v", err)
	}
}

func TestScoreAndPick(t *testing.T) {
	full := incus.ParseProbe("u", fullProbe)
	bare := incus.ParseProbe("u", bareProbe)
	a, _ := incus.Score(incus.VM{Name: "plain"}, full)
	b, why := incus.Score(incus.VM{Name: "my-incus-box"}, bare)
	if a != 7 || b != 2 || why[0] != "named incus" {
		t.Fatalf("scores %d %d %v", a, b, why)
	}
	best, err := incus.Pick([]incus.Candidate{{VM: incus.VM{Name: "x"}, Score: b, Probe: bare}, {VM: incus.VM{Name: "y"}, Score: a, Probe: full}, {VM: incus.VM{Name: "off"}}})
	if err != nil || best.VM.Name != "y" {
		t.Fatalf("best %+v, %v", best, err)
	}
	if _, err := incus.Pick([]incus.Candidate{{VM: incus.VM{Name: "x"}, Score: 3, Probe: bare}, {VM: incus.VM{Name: "y"}, Score: 3, Probe: bare}}); err == nil {
		t.Fatal("a tie must ask for --vm, not take list order")
	}
	if _, err := incus.Pick([]incus.Candidate{{VM: incus.VM{Name: "off"}}}); err == nil {
		t.Fatal("nothing probed is an error")
	}
}

func TestFindProbesRunningVMsAndStartsOnlyANamedOne(t *testing.T) {
	f := &fake{rules: []rule{
		{prefix: "vmpal list --json", out: listJSON},
		{prefix: "vmpal info A --json", out: `{"account":{"userName":"runner"}}`},
		{prefix: "vmpal info B --json", out: `{"account":{"userName":"ubuntu"}}`},
		{prefix: "vmpal start B --wait --background"},
		{prefix: "vmpal exec ", out: fullProbe},
	}}
	r := incus.Runner{Run: f.run()}
	cands, err := r.Find(context.Background(), "", "", "ssh-ed25519 AAAA test", true)
	if err != nil || len(cands) != 2 || cands[0].Probe == nil || cands[1].Probe != nil || !strings.Contains(cands[1].Reason, "--start") {
		t.Fatalf("without --vm a stopped VM is skipped, not started: %+v, %v", cands, err)
	}
	probe := ""
	for _, c := range f.calls {
		if strings.HasPrefix(c, "vmpal exec ") {
			probe = c
		}
		if strings.HasPrefix(c, "vmpal start") {
			t.Fatalf("started a VM nobody named: %v", f.calls)
		}
	}
	wantPrefix := "vmpal exec A --admin --timeout 30m --env LOCALCI_PUBKEY=ssh-ed25519 AAAA test --env LOCALCI_USER=runner -- /bin/sh -c "
	if !strings.HasPrefix(probe, wantPrefix) {
		t.Fatalf("probe argv:\n%s\nwant prefix\n%s", probe, wantPrefix)
	}
	f.calls = nil
	cands, err = r.Find(context.Background(), "Incus Test (Ubuntu)", "", "", true)
	if err != nil || len(cands) != 1 || cands[0].Probe == nil || cands[0].Probe.User != "ubuntu" {
		t.Fatalf("a named stopped VM is started with --start: %+v, %v", cands, err)
	}
	if f.calls[1] != "vmpal start B --wait --background" {
		t.Fatalf("calls %v", f.calls)
	}
	if _, err := r.Find(context.Background(), "nope", "", "", false); err == nil {
		t.Fatal("an unknown --vm is an error")
	}
}

func TestResolveHost(t *testing.T) {
	f := &fake{rules: []rule{
		{prefix: "ssh -G incus", out: "user runner\nhostname incus\nidentityfile ~/.ssh/k\nproxycommand authama ssh vm proxy incus\n"},
		{prefix: "ssh -G bare", out: "user me\nhostname bare\nidentityfile ~/.ssh/id_ed25519\n"},
		{prefix: "ssh -G Zz-NoSuchHost", out: "user me\nhostname zz-nosuchhost\nidentityfile ~/.ssh/id_rsa\nidentityfile ~/.ssh/id_ed25519\n"},
	}}
	r := incus.Runner{Run: f.run()}
	if d, ids, _ := r.ResolveHost(context.Background(), "incus"); !d || len(ids) != 1 || ids[0] != "~/.ssh/k" {
		t.Fatalf("a ProxyCommand host is defined: %v %q", d, ids)
	}
	if d, _, _ := r.ResolveHost(context.Background(), "bare"); d {
		t.Fatal("a host ssh would reach by its bare name is not defined")
	}
	// ssh -G lowercases the hostname, so an alias with capitals and no Host
	// block must still read as undefined.
	if d, ids, _ := r.ResolveHost(context.Background(), "Zz-NoSuchHost"); d || len(ids) != 2 {
		t.Fatalf("an undefined mixed-case alias read as defined: %v %v", d, ids)
	}
}

func TestCheckHostCreatesAMissingContextAndReadsBothEngines(t *testing.T) {
	f := &fake{rules: []rule{
		{prefix: "ssh -o BatchMode=yes -o ConnectTimeout=20 incus true"},
		{prefix: "ssh -o BatchMode=yes -o ConnectTimeout=20 incus incus version", out: "Client version: 7.0.2\nServer version: 7.0.2\n"},
		{prefix: "docker context inspect incus", err: &vm.ExitError{Code: 1, Stderr: "context not found"}},
		{prefix: "docker context create incus --description Incus VM engine (local-ci vm incus setup) --docker host=ssh://incus"},
		{prefix: "docker --context incus version --format {{.Server.Version}}", out: "29.1.3\n"},
	}}
	h := incus.Runner{Run: f.run()}.CheckHost(context.Background(), "incus", true, true)
	if h.SSH != "ok" || h.Context != "created" || h.DockerVersion != "29.1.3" || h.IncusVersion != "7.0.2" {
		t.Fatalf("got %+v\ncalls %v", h, f.calls)
	}
	if fx := incus.Fixes(h, incus.VM{Name: "v"}, incus.ParseProbe("runner", fullProbe), true); len(fx) != 0 {
		t.Fatalf("a working engine needs no fixes: %v", fx)
	}
}

func TestCheckHostReportsAChangedHostKeyWithTheGuestsFingerprints(t *testing.T) {
	f := &fake{rules: []rule{
		{prefix: "ssh -o BatchMode=yes", err: &vm.ExitError{Code: 255, Stderr: "Host key for incus has changed and you have requested strict checking.\nHost key verification failed."}},
		{prefix: "docker context inspect incus", out: "ssh://incus\n"},
	}}
	h := incus.Runner{Run: f.run()}.CheckHost(context.Background(), "incus", true, true)
	if h.SSH != "host-key-changed" || h.Context != "ok" || h.DockerVersion != "" {
		t.Fatalf("got %+v", h)
	}
	p := incus.ParseProbe("runner", fullProbe)
	with := incus.Fixes(h, incus.VM{Name: "v"}, p, true)
	without := incus.Fixes(h, incus.VM{Name: "v"}, p, false)
	if len(with) != 1 || !strings.Contains(with[0], "SHA256:aaa, SHA256:bbb") || !strings.HasSuffix(with[0], "authama ssh vm sync --repin") {
		t.Fatalf("with authama: %v", with)
	}
	if len(without) != 1 || !strings.HasSuffix(without[0], "ssh-keygen -R incus") {
		t.Fatalf("without authama: %v", without)
	}
}

func TestFixesForAMissingHostAndStaleGroups(t *testing.T) {
	p := incus.ParseProbe("runner", fullProbe)
	fx := incus.Fixes(incus.HostCheck{Alias: "incus", SSH: "undefined", Context: "missing"}, incus.VM{Name: "Incus Test (Ubuntu)"}, p, true)
	if len(fx) != 1 || fx[0] != "authama ssh vm add <profile> incus --hypervisor vmpal --vm 'Incus Test (Ubuntu)' --user runner" {
		t.Fatalf("got %v", fx)
	}
	fx = incus.Fixes(incus.HostCheck{Alias: "incus", SSH: "ok", Context: "ok", DockerVersion: "29"}, incus.VM{Name: "v"}, p, false)
	if len(fx) != 1 || !strings.Contains(fx[0], "ssh -O exit incus") {
		t.Fatalf("incus silent over a working ssh means a stale shared connection: %v", fx)
	}
}

func TestClassifySSH(t *testing.T) {
	for in, want := range map[string]string{
		"@@@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @@@": "host-key-changed",
		"runner@incus: Permission denied (publickey).":             "auth-failed",
		"ssh: connect to host incus port 22: Connection refused":   "unreachable",
		"Connection closed by UNKNOWN port 65535":                  "unreachable",
	} {
		if got := incus.ClassifySSH(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func TestFirstPublicKeySkipsIdentitiesWithoutAPub(t *testing.T) {
	dir := t.TempDir()
	missing, present := dir+"/id_rsa", dir+"/id_ed25519"
	if err := os.WriteFile(present+".pub", []byte("ssh-ed25519 AAAA present\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, file, err := incus.FirstPublicKey([]string{missing, present})
	if err != nil || key != "ssh-ed25519 AAAA present" || file != present+".pub" {
		t.Fatalf("got %q %q %v", key, file, err)
	}
	if _, _, err := incus.FirstPublicKey([]string{missing}); err == nil || !strings.Contains(err.Error(), "--key") {
		t.Fatalf("no readable key must say how to pass one: %v", err)
	}
}
