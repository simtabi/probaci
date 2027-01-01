//go:build unix

package fleet

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// fakeVMPal keeps one file for each VM. A runner in it works until its file in done says
// how it ended, and is deaf to a request to end while there is a file named deaf.
const fakeVMPal = `#!/bin/sh
d=$(dirname "$0")
cmd=$1; shift
printf '%s\n' "$cmd $*" >> "$d/vmpal-argv"
case "$cmd" in
info)
  [ -f "$d/base" ] || { echo "vmpal: no VM is named $1" >&2; exit 1; }
  cat "$d/base" ;;
list)
  printf '{"vms":[{"name":"mine"}'; for n in $(ls "$d/v"); do printf ',{"name":"%s"}' "$n"; done; echo ']}' ;;
delete) rm "$d/v/$1"; echo "$1" >> "$d/deleted" ;;
run)
  while [ $# -gt 0 ]; do
    case "$1" in --name) name=$2 ;; --copy-in) case "$2" in *:probaci-jit) jit=${2%:probaci-jit} ;; esac ;; --) break ;; esac
    shift
  done
  if [ -f "$d/refuse" ]; then echo "no space left on device" >&2; exit 125; fi
  trap '[ -f "$d/deaf" ] || { rm -f "$d/v/$name"; exit 143; }' TERM
  : > "$d/v/$name"
  cat "$d/log"; echo "on the second stream" >&2
  cat "$jit" >> "$d/given"
  i=0; while [ ! -f "$d/done/$name" ] && [ $i -lt 600 ]; do sleep 0.05; i=$((i+1)); done
  rm -f "$d/v/$name"
  exit "$(cat "$d/done/$name")" ;;
exec)
  echo "a warning" >&2; [ ! -f "$d/refuse" ] || { echo "E: no such package" >&2; exit 100; }
  echo "probaci has processor - arm64"
  awk '$1 == "add" { print "probaci has " $2 " " $3 " " $4 }' "$d/copied" | sort -u ;;
cp) cp "$1" "$d/copied" ;;
esac
`

// vmWorld is a world whose pool runs jobs in clones of a VM, without a container runtime.
func vmWorld(t *testing.T, pool string) *world {
	w := newWorld(t, pool)
	for _, d := range []string{"v", "done"} {
		w.ok(os.Mkdir(filepath.Join(w.dir, d), 0o700))
	}
	w.ok(os.WriteFile(filepath.Join(w.dir, "vmpal"), []byte(fakeVMPal), 0o700))
	w.base("linux", "stopped")
	w.noted(BaseVM)
	file, err := File()
	w.ok(err)
	raw, err := os.ReadFile(file)
	w.ok(err)
	w.ok(os.WriteFile(file, []byte(strings.Replace(string(raw), "backend: container", "backend: vm", 1)), 0o600))
	t.Cleanup(func() { // whatever a failed test leaves ends by itself
		for _, n := range w.clones() {
			w.ends(n, "0")
		}
	})
	return w
}

func (w *world) base(guest, state string) {
	w.ok(os.WriteFile(filepath.Join(w.dir, "base"), []byte(`{"guest":"`+guest+`","state":"`+state+`"}`), 0o600))
}

// noted writes down what probaci would after readying a VM for GitHub.
func (w *world) noted(vm string) {
	file, err := File()
	w.ok(err)
	testutil.Write(w.t, filepath.Join(filepath.Dir(file), "images"), map[string]string{vm + ".json": `{"name":"` + vm + `","processor":"arm64","parts":[{"kind":"runner","id":"github","version":"1.0.0"}]}`})
}

func (w *world) openedVM() *Supervisor {
	s := w.opened()
	s.Bin, s.VMPal = "", filepath.Join(w.dir, "vmpal")
	return s
}

func (w *world) names(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(w.dir, dir))
	w.ok(err)
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

func (w *world) clones() []string { return w.names("v") }

func (w *world) ends(name, code string) {
	tmp := filepath.Join(w.dir, "ending")
	w.ok(os.WriteFile(tmp, []byte(code), 0o600))
	w.ok(os.Rename(tmp, filepath.Join(w.dir, "done", name)))
}

// until waits for something another process does.
func (w *world) until(what string, is func() bool) {
	w.t.Helper()
	for end := time.Now().Add(15 * time.Second); !is(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			said, _ := Events(20)
			w.t.Fatalf("it never happened: %s; said: %v", what, said)
		}
	}
}

// begun starts one runner for a waiting job and waits until its clone runs.
func (w *world) begun(s *Supervisor) string {
	w.t.Helper()
	w.waiting = [][]string{{"self-hosted", "linux"}}
	if alive := w.step(s, false); len(alive) != 1 || !alive[0].vm {
		w.t.Fatalf("%+v\n%s", alive, w.said("problem"))
	}
	w.until("the clone runs", func() bool { return strings.Contains(w.read("given"), w.secret) })
	return w.clones()[0]
}

func (w *world) stopped(name string) {
	w.t.Helper()
	file, err := vmPath(name, "lock")
	w.ok(err)
	w.until(name+" has ended", func() bool { return !locked(file) })
}

// left is what a runner still has on disk, apart from its kept log.
func (w *world) left() []string {
	dir, err := Dir()
	w.ok(err)
	files, _ := filepath.Glob(filepath.Join(dir, prefix+"*"))
	return slices.DeleteFunc(files, func(f string) bool { return strings.HasSuffix(f, ".log") })
}

func TestAJobRunsInACloneThatIsClearedUp(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 2")
	s := w.openedVM()
	name := w.begun(s)
	jit, err := vmPath(name, "jit")
	w.ok(err)
	if fi, err := os.Stat(jit); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the registration is not a file only this user can read: %v %v", fi, err)
	}
	r := w.runner()
	if r.Name != name {
		t.Errorf("%s runs as %s", r.Name, name)
	}
	r.Status, r.Busy = "online", true
	w.waiting = nil
	if alive := w.step(s, false); len(alive) != 1 {
		t.Errorf("%+v", alive)
	}
	if _, err := os.Stat(jit); err == nil {
		t.Error("the registration is kept after the runner has read it")
	}
	if text, err := Log(context.Background(), "", name); err != nil || !strings.Contains(text, "hello") || !strings.Contains(text, "second stream") || strings.Contains(text, w.secret) || strings.Contains(text, "\x1b") {
		t.Errorf("the log of a running one: %q %v", text, err)
	}
	delete(w.runners, r.ID) // as GitHub does after its one job
	w.ends(name, "0")
	w.stopped(name)
	if alive := w.step(s, false); len(alive) != 0 || len(w.clones()) != 0 || len(w.left()) != 0 {
		t.Errorf("left: %v %v %v", alive, w.clones(), w.left())
	}
	if text, err := Log(context.Background(), "", name); err != nil || !strings.Contains(text, "hello") || strings.Contains(text, w.secret) {
		t.Errorf("the kept log: %q %v", text, err)
	}
	if argv := w.read("vmpal-argv"); strings.Contains(argv, w.secret) || strings.Contains(argv, "delete") {
		t.Errorf("the registration is in the arguments, or a deleted clone is deleted again: %s", argv)
	}
	if said := w.said("problem"); said != "" {
		t.Error(said)
	}
}

func TestACloneOutlivesItsSupervisorAndTheNextOneFindsIt(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	name := w.begun(w.openedVM())
	r := w.runner()
	r.Status, r.Busy = "online", true
	lock, err := vmPath(name, "lock")
	w.ok(err)
	raw, err := os.ReadFile(lock)
	w.ok(err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	w.ok(err)
	if group, err := syscall.Getpgid(pid); err != nil || group != pid {
		t.Errorf("Ctrl-C in the terminal would reach the clone: group %d of process %d, %v", group, pid, err)
	}
	next := w.openedVM()
	if alive := w.step(next, false); len(alive) != 1 || alive[0].name != name || alive[0].runner != r.ID {
		t.Fatalf("%+v", alive)
	}
	if alive := w.step(next, true); len(alive) != 1 || len(w.clones()) != 1 {
		t.Errorf("a running job was cut off: %+v %v", alive, w.clones())
	}
	r.Busy = false
	other := filepath.Join(w.dir, "v", strings.Replace(name, next.id, "00000000", 1))
	w.ok(os.WriteFile(other, nil, 0o600))
	w.step(next, true)
	w.stopped(name)
	defer os.Remove(other)
	if alive := w.step(next, true); len(alive) != 0 || len(w.clones()) != 1 || len(w.left()) != 0 || len(w.runners) != 0 {
		t.Errorf("left: %v %v %v %v", alive, w.clones(), w.left(), w.runners)
	}
	if w.read("deleted") != "" {
		t.Errorf("vmpal deletes its own clone when asked to end, but %s was deleted", w.read("deleted"))
	}
}

func TestACloneThatVMPalLeavesIsDeletedAndNoOther(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	defer func(d time.Duration) { haltWait = d }(haltWait)
	haltWait = 200 * time.Millisecond
	s := w.openedVM()
	name := w.begun(s)
	other := strings.Replace(name, s.id, "00000000", 1) // of another user of VMPal
	w.ok(os.WriteFile(filepath.Join(w.dir, "v", other), nil, 0o600))
	w.ok(os.WriteFile(filepath.Join(w.dir, "deaf"), nil, 0o600))
	w.step(s, true)
	w.stopped(name)
	w.step(s, true)
	if got := w.clones(); !slices.Equal(got, []string{other}) || strings.TrimSpace(w.read("deleted")) != name {
		t.Errorf("left %v, deleted %s", got, w.read("deleted"))
	}
	w.ok(os.Remove(filepath.Join(w.dir, "v", other)))
}

func TestAStartThatWasCutOffIsClearedUp(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	s := w.openedVM()
	name := prefix + "fast-" + s.id + "-0a1b2c"
	w.next++
	w.runners[w.next] = &Runner{ID: w.next, Name: name, Status: "offline"}
	file, err := vmPath(name, "")
	w.ok(err)
	w.ok(os.WriteFile(file+"vm", []byte(`{"pool":"fast","on":"widgets","runner":101,"started":1800000000}`), 0o600))
	w.ok(os.WriteFile(file+"jit", []byte(w.secret), 0o600))
	theirs := strings.Replace(file, s.id, "00000000", 1) + "vm" // kept from before the id changed
	w.ok(os.WriteFile(theirs, []byte(`{}`), 0o600))
	if alive := w.step(s, true); len(alive) != 0 || !slices.Equal(w.left(), []string{theirs}) || len(w.runners) != 0 || strings.Contains(w.said("problem"), "no longer a connection") {
		t.Errorf("%v %v %v %s", alive, w.left(), w.runners, w.said("problem"))
	}
}

func TestACloneThatCannotStartSaysWhy(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	w.ok(os.WriteFile(filepath.Join(w.dir, "refuse"), nil, 0o600))
	s := w.openedVM()
	w.waiting = [][]string{{"self-hosted", "linux"}}
	alive := w.step(s, false)
	if len(alive) != 1 {
		t.Fatalf("%+v %s", alive, w.said("problem"))
	}
	w.stopped(alive[0].name)
	if jit, err := vmPath(alive[0].name, "jit"); err != nil || exists(jit) {
		t.Error("the registration outlives its runner")
	}
	w.waiting = nil
	w.step(s, false)
	if said := w.said("problem"); !strings.Contains(said, "125") || !strings.Contains(said, "no space left") || len(w.runners) != 0 || len(w.left()) != 0 {
		t.Errorf("%q %v %v", said, w.runners, w.left())
	}
}

func TestOnlyALinuxVMThatIsShutDownIsCloned(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	bin := filepath.Join(w.dir, "vmpal")
	check := func(want string) {
		t.Helper()
		if err := CheckBase(context.Background(), bin, "base", "github"); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%v, not %q", err, want)
		}
	}
	check("vm prepare") // probaci never readied it
	w.base("plan9", "stopped")
	check("plan9")
	for _, guest := range []string{"macOS", "windows"} { // of these nothing is known
		w.base(guest, "stopped")
		check("vm prepare")
	}
	w.base("linux", "stopped")
	w.noted("base")
	check("")
	w.base("linux", "running")
	check("vmpal stop")
	w.waiting = [][]string{{"self-hosted", "linux"}}
	if alive := w.step(w.openedVM(), false); len(alive) != 0 || len(w.runners) != 0 || !strings.Contains(w.said("problem"), "vmpal stop") {
		t.Errorf("%v %v %s", alive, w.runners, w.said("problem"))
	}
	w.ok(os.Remove(filepath.Join(w.dir, "base")))
	check("image build")
	bin = ""
	check("VMPal")
}

func TestACloneGetsNothingOfThisComputer(t *testing.T) {
	args := VMArgs(Pool{Name: "fast", CPUs: 2, Memory: "4g"}, "github", "linux", "n", "/f")
	i := slices.Index(args, "--")
	windows := VMArgs(Pool{Name: "fast", CPUs: 2, Memory: "4g"}, "github", "windows", "n", "/f")
	if !slices.Equal(args[:i+1], windows[:i+1]) || args[i+1] != "/bin/sh" || windows[i+1] != "powershell.exe" {
		t.Errorf("%v\n%v", args, windows)
	}
	if read, gone, ran := strings.Index(inWindows, "Get-Content"), strings.Index(inWindows, "Remove-Item"), strings.Index(inWindows, "run.cmd; exit"); read < 0 || gone < read || ran < gone {
		t.Error("in Windows the registration is there when the job begins")
	}
	line := strings.Join(args[:i], " ")
	for _, want := range []string{"run " + BaseVM + " ", "--name n ", "--isolated ", "--cpus 2 ", "--memory 4G ", "--copy-in /f:probaci-jit"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q is missing: %s", want, line)
		}
	}
	for _, bad := range []string{"--admin", "--keep", "--env", "--copy-out"} {
		if strings.Contains(line, bad) {
			t.Errorf("%s is there: %s", bad, line)
		}
	}
}

// What runs in the clone: the registration reaches the runner's environment, and its file
// is gone before the runner starts.
func TestTheRegistrationIsGoneBeforeTheJobBegins(t *testing.T) {
	home := t.TempDir()
	run := func() (string, error) {
		c := exec.Command("/bin/sh", "-c", inClone)
		c.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		out, err := c.CombinedOutput()
		return string(out), err
	}
	jit := filepath.Join(home, "probaci-jit")
	write := func(file, text string, mode fs.FileMode) {
		if err := os.WriteFile(file, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(jit, "abc", 0o600)
	if out, err := run(); err == nil || !strings.Contains(out, "image build") {
		t.Errorf("without a runner: %q %v", out, err)
	}
	if err := os.Mkdir(filepath.Join(home, "actions-runner"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(jit, "abc", 0o600)
	write(filepath.Join(home, "actions-runner", "run.sh"), "#!/bin/sh\n[ ! -e \"$HOME/probaci-jit\" ] && echo \"got $ACTIONS_RUNNER_INPUT_JITCONFIG, $# arguments\"\n", 0o700)
	if out, err := run(); err != nil || out != "got abc, 0 arguments\n" {
		t.Errorf("%q %v", out, err)
	}
}

func TestPreparingLeavesTheVMShutDown(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	bin := filepath.Join(w.dir, "vmpal")
	prepare := func() error {
		_, err := Workshop{VMPal: bin, Say: func(string) {}}.Prepare(context.Background(), "base", Choice{})
		return err
	}
	if err := prepare(); err != nil {
		t.Fatal(err)
	}
	did := []string{}
	for _, l := range strings.Split(strings.TrimSpace(w.read("vmpal-argv")), "\n") {
		did = append(did, strings.Fields(l)[0])
	}
	if !slices.Equal(did, []string{"info", "info", "start", "cp", "exec", "stop"}) {
		t.Errorf("%v", did)
	}
	script := w.read("copied")
	if want, err := (Choice{}).Script("linux"); err != nil || script != want {
		t.Errorf("%v\n%s", err, script)
	}
	w.ok(os.WriteFile(filepath.Join(w.dir, "refuse"), nil, 0o600))
	if err := prepare(); err == nil || !strings.Contains(err.Error(), "no such package") || !strings.HasSuffix(strings.TrimSpace(w.read("vmpal-argv")), "stop base") {
		t.Errorf("%v\n%s", err, w.read("vmpal-argv"))
	}
	w.base("linux", "running")
	before := w.read("vmpal-argv")
	if err := prepare(); err == nil || strings.TrimSpace(strings.TrimPrefix(w.read("vmpal-argv"), before)) != "info base --json" {
		t.Errorf("a running VM was touched: %v", err)
	}
}

// Until it is in the clone, the registration is in a file that only this user can read.
func TestTheRegistrationFileIsPrivate(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	name := w.begun(w.openedVM())
	file, err := vmPath(name, "jit")
	w.ok(err)
	fi, err := os.Stat(file)
	w.ok(err)
	if mode := fi.Mode().Perm(); mode != 0o600 {
		t.Errorf("%o", mode)
	}
}
