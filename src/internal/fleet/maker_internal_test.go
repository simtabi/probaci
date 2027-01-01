//go:build unix

package fleet

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// fakeIncus writes down what it is asked, keeps a folder for each VM, and runs what a clone
// is told to do on this computer. A file named fail-WORD makes that command fail.
const fakeIncus = `#!/bin/sh
d=$(dirname "$0")
echo "$*" >> "$d/argv"
[ ! -f "$d/fail-$1" ] || { echo "$1 went wrong" >&2; exit 1; }
case "$1 $2" in
"list --format") cat "$d/list" ;;
"network list") cat "$d/networks" ;;
"network acl") [ "$3" != show ] || [ -f "$d/acl" ] || exit 1; [ "$3" != create ] || : > "$d/acl" ;;
"file push") for to; do :; done; case "$to" in *probaci-jit) cp "$9" "$d/given" ;; *prepare.sh) cp "$5" "$d/script" ;; esac ;;
copy*) : > "$d/v/$3" ;;
delete*) for n; do :; done; rm "$d/v/$n" ;;
exec*)
  shift 2; [ "$1" != -T ] || shift
  while [ "$1" != -- ] && [ $# -gt 0 ]; do shift; done; shift
  case "$1" in
  true) ;;
  id) echo ci ;;
  runuser) echo "the job runs"; [ ! -f "$d/slow" ] || { trap 'exit 143' TERM; : > "$d/begun"; i=0; while [ $i -lt 200 ]; do sleep 0.05; i=$((i+1)); done; }; exit 7 ;;
  /bin/sh) echo "probaci has processor - arm64"; cat "$d/script" ;;
  sh) case "$3" in *route*) PATH="$d/guest:$PATH" /bin/sh -c "$3" ;; *) echo /home/ci ;; esac ;;
  esac ;;
esac
`

type incusWorld struct {
	t   *testing.T
	dir string
	v   incusVMs
}

func newIncus(t *testing.T) *incusWorld {
	t.Helper()
	testutil.Isolate(t)
	w := &incusWorld{t: t, dir: t.TempDir()}
	for _, d := range []string{"v", "guest"} {
		if err := os.Mkdir(filepath.Join(w.dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.put("guest/ip", "#!/bin/sh\necho default via 10.0.0.1\n")
	w.put("guest/systemctl", "#!/bin/sh\necho degraded\n")
	w.put("incus", fakeIncus)
	w.put("networks", `[{"name":"incusbr0","config":{}}]`)
	w.put("list", `[{"name":"base","status":"Stopped","config":{"volatile.uuid":"U-1"},"expanded_config":{"image.os":"Ubuntu"},
	  "expanded_devices":{"root":{"type":"disk","path":"/"},"eth0":{"type":"nic"},"home":{"type":"disk","path":"/mnt","source":"/home/me"},"lan":{"type":"nic"}}},
	  {"name":"open","status":"Stopped","expanded_config":{"security.privileged":"true"}},
	  {"name":"win","status":"Running","expanded_config":{"image.os":"Windows"}}]`)
	w.v = incusVMs{filepath.Join(w.dir, "incus")}
	return w
}

func (w *incusWorld) put(name, text string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.dir, name), []byte(text), 0o700); err != nil {
		w.t.Fatal(err)
	}
}

func (w *incusWorld) read(name string) string {
	raw, _ := os.ReadFile(filepath.Join(w.dir, name))
	return string(raw)
}

// job starts one, with a timeout command of its own, since macOS has none.
func (w *incusWorld) job() (*exec.Cmd, *strings.Builder) {
	w.t.Helper()
	w.put("timeout", "#!/bin/sh\nshift 2\nexec \"$@\"\n")
	w.put("jit", "the registration")
	args, err := w.v.job(context.Background(), Pool{Name: "fast", VM: "base", CPUs: 2, Memory: "4g"}, "github", "linux", "clone", filepath.Join(w.dir, "jit"))
	if err != nil {
		w.t.Fatal(err)
	}
	var said strings.Builder
	c := exec.Command(args[0], args[1:]...)
	c.Env = append(os.Environ(), "PATH="+w.dir+":"+os.Getenv("PATH"))
	c.Stdout, c.Stderr, c.SysProcAttr = &said, &said, &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	return c, &said
}

func TestAJobRunsInACloneOfIncus(t *testing.T) {
	w := newIncus(t)
	c, said := w.job()
	_ = c.Wait()
	if c.ProcessState.ExitCode() != 7 || !strings.Contains(said.String(), "the job runs") {
		t.Errorf("exit %d: %s", c.ProcessState.ExitCode(), said)
	}
	if got := w.read("given"); got != "the registration" {
		t.Errorf("the clone was given %q", got)
	}
	argv := strings.Split(strings.TrimSpace(w.read("argv")), "\n")
	at := -1
	for _, want := range []string{ // in this order
		"network acl create probaci",
		"network acl rule add probaci egress action=reject destination=" + private,
		"network create probaci ipv6.address=none security.acls=probaci security.acls.default.egress.action=allow security.acls.default.ingress.action=allow",
		"copy base clone --instance-only --ephemeral --config limits.cpu=2 --config limits.memory=4GiB",
		"config device add clone home none",
		"config device add clone lan none",
		"config device add clone eth0 nic name=eth0 network=probaci security.port_isolation=true",
		"start clone",
		"delete --force clone",
	} {
		next := slices.Index(argv, want)
		if next <= at {
			t.Fatalf("%q is not in its place:\n%s", want, strings.Join(argv, "\n"))
		}
		at = next
	}
	if all := w.read("argv"); strings.Contains(all, "the registration") || strings.Contains(all, "add clone root") || strings.Contains(all, "add clone eth0 none") {
		t.Errorf("a secret in an argument, or a device that is needed was taken away:\n%s", all)
	}
	if left, _ := os.ReadDir(filepath.Join(w.dir, "v")); len(left) != 0 {
		t.Errorf("the clone is still there: %v", left)
	}
}

func TestACloneOfIncusGoesWithItsJob(t *testing.T) {
	w := newIncus(t)
	w.put("slow", "")
	c, said := w.job()
	for end := time.Now().Add(20 * time.Second); w.read("argv") == "" || !there(filepath.Join(w.dir, "begun")); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the job never began: %s", said)
		}
	}
	if err := signalGroup(c.Process.Pid, false); err != nil {
		t.Fatal(err)
	}
	_ = c.Wait()
	if left, _ := os.ReadDir(filepath.Join(w.dir, "v")); c.ProcessState.ExitCode() != 143 || len(left) != 0 {
		t.Errorf("exit %d, left %v: %s", c.ProcessState.ExitCode(), left, said)
	}
	for _, word := range []string{"copy", "start"} {
		w := newIncus(t)
		w.put("fail-"+word, "")
		c, said := w.job()
		_ = c.Wait()
		if c.ProcessState.ExitCode() != 125 || strings.Contains(said.String(), "the job runs") || !strings.Contains(w.read("argv"), "delete --force clone") {
			t.Errorf("%s failed: exit %d: %s", word, c.ProcessState.ExitCode(), said)
		}
	}
}

func TestIncusRefusesWhatIsNotSafe(t *testing.T) {
	w := newIncus(t)
	ctx := context.Background()
	refused := func(err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, wanted %q", err, want)
		}
	}
	_, err := w.v.job(ctx, Pool{VM: "open", CPUs: 1, Memory: "1g"}, "github", "linux", "n", "/f")
	refused(err, "privileged")
	_, err = w.v.info(ctx, "none")
	refused(err, "no VM named none")
	refused(w.v.create(ctx, "n", system("windows"), "arm64", ""), "not of windows")
	refused(w.v.create(ctx, "n", system("ubuntu"), "mips", ""), "processor of this computer")
	w.put("networks", `[{"name":"probaci","config":{"ipv6.address":"none"}}]`)
	refused(w.v.network(ctx), "not as probaci makes it")
	w.put("networks", `[{"name":"probaci","config":{"ipv6.address":"none","security.acls":"probaci"}}]`)
	if err := w.v.network(ctx); err != nil || strings.Contains(w.read("argv"), "network create") {
		t.Errorf("%v; a network that is right was made again", err)
	}
	all, err := w.v.list(ctx)
	if err != nil || len(all) != 3 || all[0] != (vmInfo{"U-1", "base", "linux", "stopped"}) || all[2].Guest != "windows" {
		t.Errorf("%+v %v", all, err)
	}
}

func TestIncusWaitsUntilTheSystemHasStarted(t *testing.T) {
	w := newIncus(t)
	w.put("guest/systemctl", "#!/bin/sh\nd=$(dirname \"$0\"); echo x >> \"$d/asked\"\n[ $(wc -l < \"$d/asked\") -gt 1 ] && echo running || echo starting\n")
	if err := w.v.start(context.Background(), "base"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(w.read("guest/asked"), "x"); n != 2 {
		t.Errorf("asked %d times, wanted once more after it was still starting", n)
	}
}

func TestAnInstanceOfIncusIsFilled(t *testing.T) {
	w := newIncus(t)
	w.put("mine.sh", "echo what it says")
	said, err := w.v.fill(context.Background(), "base", "linux", filepath.Join(w.dir, "mine.sh"), "")
	if err != nil || !strings.Contains(said, "probaci has processor - arm64") || !strings.Contains(said, "what it says") {
		t.Errorf("%q %v", said, err)
	}
	if err := w.v.start(context.Background(), "base"); err != nil || !strings.Contains(w.read("argv"), "start base") {
		t.Error(err)
	}
	if _, yes := makerOf("/usr/bin/incus").(incusVMs); !yes {
		t.Error("incus is not known by its name")
	}
	if _, yes := makerOf("/usr/local/bin/vmpal").(vmpalVMs); !yes {
		t.Error("vmpal is not known by its name")
	}
}

func TestACloneOfIncusIsGivenThePoolsScripts(t *testing.T) {
	w := newIncus(t)
	p := Pool{Name: "fast", VM: "base", CPUs: 2, Memory: "4g", Hooks: &Hooks{BeforeJob: "/x/b.sh", AfterJob: "/x/a.sh"}}
	args, err := w.v.job(context.Background(), p, "github", "linux", "clone", filepath.Join(w.dir, "jit"))
	if err != nil {
		t.Fatal(err)
	}
	// sh -c SCRIPT sh, then what the script reads: the two paths are its 9th and 10th.
	if len(args) < 14 || args[12] != "/x/b.sh" || args[13] != "/x/a.sh" || !strings.Contains(args[11], "probaci-before") {
		t.Errorf("%q", args[4:])
	}
	for _, want := range []string{`"$before" "$name$home/probaci-before"`, `"$after" "$name$home/probaci-after"`} {
		if !strings.Contains(args[2], want) {
			t.Errorf("no %s in the script", want)
		}
	}
}
