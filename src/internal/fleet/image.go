package fleet

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/store"
	"github.com/simtabi/probaci/src/internal/version"
)

// An image is a VM that is only ever cloned. What probaci put into it is written down when
// it is done, in a file for each image beside runners.yml, so that nobody has to start
// the VM to learn it. Of a VM without that file probaci knows nothing.

// VMImage is what is written down.
type VMImage struct {
	Name      string `json:"name"`
	VM        string `json:"vm"` // VMPal's own ID, which another VM of the same name does not have
	System    string `json:"system,omitempty"`
	Guest     string `json:"guest,omitempty"` // linux | macos | windows; "" is linux
	Processor string `json:"processor"`
	Made      bool   `json:"made"` // by probaci, which may therefore replace and remove it
	Choice
	Parts []Part `json:"parts"`
	Built string `json:"built"`
	By    string `json:"by"` // the version of probaci
}

// Part is one thing in an image.
type Part struct {
	Kind    string `json:"kind"` // runner | tool | language | package
	ID      string `json:"id"`
	Version string `json:"version"`
}

// Has reports whether a runner is in it.
func (i VMImage) Has(runner string) bool { return i.version("runner", runner) != "" }

// Of lists the parts of one kind.
func (i VMImage) Of(kind string) []Part {
	return slices.DeleteFunc(slices.Clone(i.Parts), func(p Part) bool { return p.Kind != kind })
}

// Runs is the kind of system in it: linux, macos or windows.
func (i VMImage) Runs() string { return cmp.Or(i.Guest, "linux") }

func (i VMImage) version(kind, id string) string {
	for _, p := range i.Parts {
		if p.Kind == kind && p.ID == id {
			return p.Version
		}
	}
	return ""
}

// newer says what this probaci would install in another version, or anew.
func (i VMImage) newer() []string {
	out, items := []string{}, i.Items(i.Runs(), i.Processor)
	if len(items) == 0 {
		return append(out, "the note about it names no processor that probaci knows")
	}
	for _, it := range items {
		switch have := i.version(it.Kind, it.ID); have {
		case it.Version:
		case "":
			out = append(out, it.Name+" "+it.Version+" is not in it")
		default:
			out = append(out, fmt.Sprintf("%s %s, now %s", it.Name, have, it.Version))
		}
	}
	return out
}

func imagesDir() (string, error) {
	dir := report.KeyDir()
	if dir == "" {
		return "", exitcode.New(exitcode.Environment, "this user has no configuration folder; set PROBACI_CONFIG_DIR")
	}
	return filepath.Join(dir, "images"), nil
}

func imageFile(name string) (string, error) {
	if !vmRe.MatchString(name) {
		return "", exitcode.New(exitcode.Usage, "%q cannot be the name of an image: letters, digits, spaces, dots, dashes and underscores, 63 at most", name)
	}
	dir, err := imagesDir()
	return filepath.Join(dir, name+".json"), err
}

// Images lists what is written down.
func Images() ([]VMImage, error) {
	dir, err := imagesDir()
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	all := []VMImage{}
	for _, f := range files {
		var i VMImage
		if err := store.ReadJSON(f, &i); err != nil {
			return nil, exitcode.New(exitcode.Environment, "%s: %v", f, err)
		}
		all = append(all, i)
	}
	return all, nil
}

// FindImage finds one by name.
func FindImage(name string) (VMImage, bool, error) {
	all, err := Images()
	if i := slices.IndexFunc(all, func(i VMImage) bool { return i.Name == name }); i >= 0 {
		return all[i], true, err
	}
	return VMImage{}, false, err
}

func forget(name string) error {
	file, err := imageFile(name)
	if err != nil {
		return err
	}
	if err := os.Remove(file); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Work is what is being done to an image, or was done last. Like Status it is only shown.
type Work struct {
	Image   string   `json:"image"`
	Doing   string   `json:"doing"` // build | refresh | remove | prepare
	Steps   []string `json:"steps"`
	Started string   `json:"started"`
	Ended   string   `json:"ended,omitempty"`
	Error   string   `json:"error,omitempty"`
	PID     int      `json:"pid"`
}

// Running reports whether the process that wrote it is still at it.
func (w Work) Running() bool { return w.PID != 0 && w.Ended == "" && store.Alive(w.PID) }

// Busy says why nothing else can be done to images while it goes on.
func (w Work) Busy() string {
	since := w.Started
	if t, err := time.Parse(time.RFC3339, w.Started); err == nil {
		since = t.Local().Format("15:04")
	}
	return fmt.Sprintf("an image is being worked on already: %s of %s, since %s, by process %d; try again when that is done", w.Doing, w.Image, since, w.PID)
}

func workFile(name string) (string, error) {
	dir, err := imagesDir()
	return filepath.Join(dir, "work", name), err
}

// LastWork reads it. It is empty when there never was any.
func LastWork() (Work, error) {
	var w Work
	file, err := workFile("last.json")
	if err != nil {
		return w, err
	}
	if err := store.ReadJSON(file, &w); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Work{}, err
	}
	return w, nil
}

// Workshop makes and changes images, one at a time for this user.
type Workshop struct {
	VMPal string
	Say   func(string) // told each step
}

// work does something to an image, and writes down how it goes.
func (w Workshop) work(ctx context.Context, doing, name string, do func(say func(string)) error) error {
	if _, err := imageFile(name); err != nil {
		return err
	}
	lockFile, err := workFile("lock")
	if err != nil {
		return err
	}
	file, err := workFile("last.json")
	if err != nil {
		return err
	}
	lock, err := store.AcquireFile(ctx, lockFile, 0)
	if err != nil {
		if at, err := LastWork(); err == nil && at.Running() {
			return exitcode.New(exitcode.Environment, "%s", at.Busy())
		}
		return exitcode.New(exitcode.Environment, "another image is being worked on; try again when that is done")
	}
	defer lock.Release()
	now := func() string { return time.Now().UTC().Format(time.RFC3339) }
	at := Work{Image: name, Doing: doing, Steps: []string{}, Started: now(), PID: os.Getpid()}
	if err := store.WriteJSON(file, at); err != nil {
		return err
	}
	err = do(func(step string) {
		at.Steps = append(at.Steps, step)
		_ = store.WriteJSON(file, at) // it is only shown
		w.Say(step)
	})
	if at.Ended = now(); err != nil {
		at.Error = report.Plain(err.Error())
	}
	return errors.Join(err, store.WriteJSON(file, at))
}

// room is what making an image takes for a while: the system that is downloaded, the
// VM, and in it all runners with their archives.
var room = map[string]uint64{
	"ubuntu-arm64": 12 << 30, "ubuntu-x64": 18 << 30,
	"fedora-arm64": 18 << 30, "fedora-x64": 24 << 30, // it comes with a desktop
	"centos-arm64": 12 << 30, "centos-x64": 18 << 30,
	"windows-arm64": 32 << 30, "windows-x64": 32 << 30,
	"macos-arm64": 75 << 30,
}

// Possible says why there can be no such image, or nothing.
func Possible(name, from, processor string, c Choice) error {
	if _, err := imageFile(name); err != nil {
		return err
	}
	of := system(from)
	if of.From[processor] == "" {
		return exitcode.New(exitcode.Usage, "probaci cannot make an image of %q for %q; it can of ubuntu, fedora, centos and windows for arm64 and x64, and of macos for arm64", from, processor)
	}
	if err := c.check(of.Guest, processor); err != nil {
		return exitcode.New(exitcode.Usage, "%v", err)
	}
	return nil
}

// Room says that there is too little space to make an image, or nothing.
func Room(system, processor string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if left, ok := doctor.FreeBytes(home); ok {
		return enough(system, processor, left)
	}
	return nil
}

// enough counts what has to stay free too: a build that starts with less stops itself.
func enough(system, processor string, left uint64) error {
	if need := room[system+"-"+processor] + spare; left < need {
		return exitcode.New(exitcode.Environment, "an image of %s for %s needs %d GB of free space while it is made, and there are %d GB", system, processor, need>>30, left>>30)
	}
	return nil
}

// While it works, this much has to stay free. Without any, the VM's disk fails and it
// hangs, and so does everything else on this computer that writes.
const spare = 3 << 30

var lookEvery = 2 * time.Second // shorter in tests

// watchRoom ends the context when other programs, or the VM itself, take the space.
func watchRoom(ctx context.Context) (context.Context, func()) {
	ctx, end := context.WithCancelCause(ctx)
	home, err := os.UserHomeDir()
	if err != nil { // Room has said so
		return ctx, func() { end(nil) }
	}
	over := make(chan struct{})
	go func() {
		defer close(over)
		tick := time.NewTicker(lookEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if left, ok := doctor.FreeBytes(home); ok && left < spare {
					end(exitcode.New(exitcode.Environment, "stopped, because this computer has less than %d GB of free space left", spare>>30))
					return
				}
			}
		}
	}()
	return ctx, func() { end(nil); <-over }
}

// Build makes a new VM, puts the choice into it and shuts it down. Nothing is left of
// one that fails.
func (w Workshop) Build(ctx context.Context, name, system, processor string, c Choice) (made VMImage, err error) {
	if err := errors.Join(Possible(name, system, processor, c), Room(system, processor)); err != nil {
		return made, err
	}
	err = w.work(ctx, "build", name, func(say func(string)) (err error) {
		made, err = w.build(ctx, name, system, processor, c, say)
		return err
	})
	return made, err
}

func (w Workshop) build(ctx context.Context, name, from, processor string, c Choice, say func(string)) (made VMImage, err error) {
	there, err := vmList(ctx, w.VMPal)
	if err != nil {
		return made, err
	}
	if slices.ContainsFunc(there, func(v vmInfo) bool { return strings.EqualFold(v.Name, name) }) {
		return made, exitcode.New(exitcode.Usage, "there is a VM called %s already; probaci runners image refresh renews an image, and probaci runners vm prepare readies a VM of yours", name)
	}
	of := system(from)
	running := func(v vmInfo) bool { return v.Guest == "macos" && v.State != "stopped" }
	if n := len(slices.DeleteFunc(there, func(v vmInfo) bool { return !running(v) })); of.Guest == "macos" && n >= macOSVMs {
		return made, exitcode.New(exitcode.Environment, "a Mac runs %d VMs with macOS at once, and %d are running; making an image takes one more", macOSVMs, n)
	}
	ctx, done := watchRoom(ctx)
	defer done()
	say("making the VM " + name + " with " + from + " for " + processor + "; the first time, its system is downloaded")
	defer func() {
		if err != nil {
			say("removing what was made of " + name)
			// Not ctx: after Ctrl-C too, nothing half made may stay.
			err = errors.Join(err, w.discard(context.WithoutCancel(ctx), name))
		}
	}()
	args := []string{"create", of.From[processor], "--name", name, "--cpus", "4", "--memory", "8", "--disk", "60", "--wait", "--timeout", "3h", "--json"}
	password := ""
	switch of.Guest {
	case "linux":
		if of.Name != "fedora" { // without its desktop, VMPal's setup of Fedora 44 stops and waits for somebody
			args = append(args, "--terminal-only")
		}
	case "macos": // it asks for the password of its account before anything runs as root
		dir, err := os.MkdirTemp("", "probaci-new-")
		if err != nil {
			return made, err
		}
		defer os.RemoveAll(dir)
		password = filepath.Join(dir, "password") // vmpal makes it, for this user only
		args = append(args, "--password-file", password)
	}
	if _, err = vmpal(ctx, w.VMPal, 3*time.Hour+time.Minute, args...); err != nil {
		return made, err
	}
	if _, err = vmpal(ctx, w.VMPal, 6*time.Minute, "stop", name); err != nil {
		return made, err
	}
	made, err = w.fill(ctx, name, password, c, say)
	if err != nil {
		return made, err
	}
	made.System, made.Made = from, true
	return made, made.keep()
}

// discard deletes a VM for good, if it is there.
func (w Workshop) discard(ctx context.Context, name string) error {
	there, err := vmList(ctx, w.VMPal)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(there, func(v vmInfo) bool { return v.Name == name }) {
		_, err = vmpal(ctx, w.VMPal, 5*time.Minute, "delete", name, "--force", "--permanently")
	}
	return err
}

// Prepare puts the choice into a VM that is there already and shut down.
func (w Workshop) Prepare(ctx context.Context, name string, c Choice) (i VMImage, err error) {
	err = w.work(ctx, "prepare", name, func(say func(string)) error {
		before, _, err := FindImage(name)
		if err != nil {
			return err
		}
		vm, err := checkBase(ctx, w.VMPal, name)
		if err != nil {
			return err
		}
		// Its processor is not known yet.
		if err := c.check(vm.Guest, "arm64"); err != nil && c.check(vm.Guest, "x64") != nil {
			return exitcode.New(exitcode.Usage, "%v", err)
		}
		if err := forget(name); err != nil { // until it is done, nothing is known of it
			return err
		}
		ctx, done := watchRoom(ctx)
		defer done()
		if i, err = w.fill(ctx, name, "", c, say); err != nil {
			// Not ctx: after Ctrl-C too, the VM is left as it was found.
			return errors.Join(err, w.shut(context.WithoutCancel(ctx), name, say))
		}
		if before.VM == i.VM {
			i.System, i.Made = before.System, before.Made
		}
		return i.keep()
	})
	return i, err
}

func (i VMImage) keep() error {
	file, err := imageFile(i.Name)
	if err != nil {
		return err
	}
	return store.WriteJSON(file, i)
}

func (w Workshop) shut(ctx context.Context, name string, say func(string)) error {
	say("shutting " + name + " down")
	_, err := vmpal(ctx, w.VMPal, 6*time.Minute, "stop", name)
	return err
}

// fill starts a VM, installs the choice, and shuts it down again. After an error it may
// still run: a VM that is thrown away then need not shut down first. The password is a
// file, for a system that wants it.
func (w Workshop) fill(ctx context.Context, name, password string, c Choice, say func(string)) (i VMImage, err error) {
	vm, err := checkBase(ctx, w.VMPal, name)
	if err != nil {
		return i, err
	}
	i = VMImage{Name: name, VM: vm.ID, Guest: vm.Guest, Choice: c, Built: time.Now().UTC().Format(time.RFC3339), By: version.Version}
	said, err := w.install(ctx, name, vm.Guest, password, c, say)
	if err != nil {
		return i, err
	}
	for line := range strings.Lines(clean(said)) {
		f := strings.Fields(line)
		if len(f) != 5 || f[0] != "probaci" || f[1] != "has" {
			continue
		}
		if f[2] == "processor" {
			i.Processor = f[4]
			continue
		}
		i.Parts = append(i.Parts, Part{f[2], f[3], f[4]})
	}
	if err := c.check(i.Guest, i.Processor); err != nil {
		return i, exitcode.New(exitcode.Usage, "%s: %v", name, err)
	}
	if missing := i.newer(); len(missing) > 0 {
		return i, exitcode.New(exitcode.Environment, "%s is not as it should be: %s", name, strings.Join(missing, "; "))
	}
	return i, nil
}

func (w Workshop) install(ctx context.Context, name, guest, password string, c Choice, say func(string)) (said string, err error) {
	script, err := c.Script(guest)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "probaci-prepare-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(script)
	if err := errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	say("starting " + name)
	if _, err := vmpal(ctx, w.VMPal, 15*time.Minute, "start", name, "--background", "--wait"); err != nil {
		return "", err
	}
	to, run := "/tmp/probaci-prepare.sh", []string{"--admin", "--timeout", "2h", "--", "/bin/bash", "/tmp/probaci-prepare.sh"}
	switch guest {
	case "macos": // vmpal's --admin waits there for someone to agree in the VM, so sudo does it
		to, run = "probaci-prepare.sh", []string{"--timeout", "2h", "--", "/bin/bash", "probaci-prepare.sh"}
	case "windows":
		to = `C:\Users\Public\probaci-prepare.ps1`
		run = []string{"--admin", "--timeout", "2h", "--", "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", to}
	}
	copies := [][2]string{{f.Name(), to}}
	if password != "" {
		copies = append(copies, [2]string{password, "probaci-password"})
	}
	for _, c := range copies {
		if _, err := vmpal(ctx, w.VMPal, 5*time.Minute, "cp", c[0], name+":"+c[1]); err != nil {
			return "", err
		}
	}
	var names []string
	for _, it := range c.Items(guest, "arm64") { // or x64, for which there may be one more
		if it.Kind != "tool" {
			names = append(names, it.Name)
		}
	}
	if guest == "linux" {
		names = append(names, "Docker")
	}
	say("installing " + strings.Join(names, ", ") + " and the tools in it, and starting each once; this takes some minutes")
	said, err = vmpal(ctx, w.VMPal, 2*time.Hour, append([]string{"exec", name}, run...)...)
	if err != nil {
		return "", err
	}
	return said, w.shut(ctx, name, say)
}

// own finds an image that probaci made and that is still the same VM.
func (w Workshop) own(ctx context.Context, name string) (VMImage, error) {
	i, _, err := FindImage(name)
	if err != nil {
		return i, err
	}
	if !i.Made {
		return i, exitcode.New(exitcode.Usage, "probaci did not make %s, so it neither replaces nor removes it; probaci runners vm prepare renews what is in a VM of yours", name)
	}
	vm, err := checkBase(ctx, w.VMPal, name)
	if err != nil {
		return i, err
	}
	if vm.ID != i.VM {
		return i, exitcode.New(exitcode.Usage, "the VM %s is not the one that probaci made, so it leaves it alone", name)
	}
	return i, nil
}

// Refresh makes the image anew beside the old one and then puts it in its place, so jobs
// go on meanwhile and a failure changes nothing.
func (w Workshop) Refresh(ctx context.Context, name string) (fresh VMImage, err error) {
	err = w.work(ctx, "refresh", name, func(say func(string)) error {
		was, err := w.own(ctx, name)
		if err != nil {
			return err
		}
		next, old := beside(name, " next"), beside(name, " old")
		if err := errors.Join(Possible(next, was.System, was.Processor, was.Choice), Room(was.System, was.Processor)); err != nil {
			return err
		}
		if fresh, err = w.build(ctx, next, was.System, was.Processor, was.Choice, say); err != nil {
			return err
		}
		say("putting the new " + name + " in the place of the old one")
		// Not ctx: this is quick, and half of it would leave no image of this name.
		ctx := context.WithoutCancel(ctx)
		if _, err := vmpal(ctx, w.VMPal, time.Minute, "set", name, "--name", old); err != nil {
			return errors.Join(err, w.discard(ctx, next), forget(next))
		}
		if _, err := vmpal(ctx, w.VMPal, time.Minute, "set", next, "--name", name); err != nil {
			_, back := vmpal(ctx, w.VMPal, time.Minute, "set", old, "--name", name)
			return errors.Join(err, back, w.discard(ctx, next), forget(next))
		}
		fresh.Name = name
		return errors.Join(fresh.keep(), forget(next), w.discard(ctx, old))
	})
	return fresh, err
}

// beside is a name for a second VM, no longer than a name may be.
func beside(name, what string) string { return name[:min(len(name), 63-len(what))] + what }

// Remove puts an image that probaci made and no pool uses into VMPal's Trash.
func (w Workshop) Remove(ctx context.Context, name string) error {
	return w.work(ctx, "remove", name, func(say func(string)) error {
		if _, err := w.own(ctx, name); err != nil {
			return err
		}
		s, err := Load()
		if err != nil {
			return err
		}
		if pools := s.Using(name); len(pools) > 0 {
			return exitcode.New(exitcode.Usage, "the pool %s uses %s; change or remove that first", strings.Join(pools, ", "), name)
		}
		say("moving " + name + " to the Trash")
		if _, err := vmpal(ctx, w.VMPal, 5*time.Minute, "delete", name); err != nil {
			return err
		}
		return forget(name)
	})
}

// Using names the pools whose jobs run in clones of a VM.
func (s *Setup) Using(vm string) []string {
	pools := []string{}
	for _, p := range s.Pools {
		if p.Backend == "vm" && p.Base() == vm {
			pools = append(pools, p.Name)
		}
	}
	return pools
}

// ImageState is an image as it is now.
type ImageState struct {
	VMImage
	State string   `json:"state"` // ready | outdated | busy | gone | replaced; "" when VMPal was not asked
	Newer []string `json:"newer"` // what this probaci has in another version
	Pools []string `json:"pools"`
}

// States compares what is written down with what VMPal has now. Without VMPal's command
// it says only what is written down.
func States(ctx context.Context, bin string) ([]ImageState, error) {
	all, err := Images()
	if err != nil {
		return nil, err
	}
	s, err := Load()
	if err != nil {
		return nil, err
	}
	var there []vmInfo
	if bin != "" && len(all) > 0 {
		if there, err = vmList(ctx, bin); err != nil {
			return nil, err
		}
	}
	out := []ImageState{}
	for _, i := range all {
		one := ImageState{VMImage: i, Newer: i.newer(), Pools: s.Using(i.Name)}
		if bin != "" {
			one.State = stateOf(one, there)
		}
		out = append(out, one)
	}
	return out, nil
}

func stateOf(i ImageState, there []vmInfo) string {
	at := slices.IndexFunc(there, func(v vmInfo) bool { return v.Name == i.Name })
	switch {
	case at < 0:
		return "gone"
	case there[at].ID != i.VM:
		return "replaced"
	case there[at].State != "stopped":
		return "busy"
	case len(i.Newer) > 0:
		return "outdated"
	}
	return "ready"
}

// vmInfo is what VMPal says of a VM.
type vmInfo struct{ ID, Name, Guest, State string }

func vmList(ctx context.Context, bin string) ([]vmInfo, error) {
	out, err := vmpal(ctx, bin, time.Minute, "list", "--json")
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
