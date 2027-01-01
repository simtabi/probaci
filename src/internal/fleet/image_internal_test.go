//go:build unix

package fleet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// imageVMPal keeps a folder for each VM, with its ID and state, and does what the script
// it is given would: it says what is in the VM. A file named fail-COMMAND makes one fail.
const imageVMPal = `#!/bin/sh
d=$(dirname "$0")
cmd=$1; shift
echo "$cmd $*" >> "$d/argv"
[ ! -f "$d/fail-$cmd" ] || { echo "$cmd went wrong" >&2; exit 1; }
json() { printf '{"id":"%s","name":"%s","guest":"%s","state":"%s"}' "$(cat "$1/id")" "$(basename "$1")" "$(cat "$1/guest" 2>/dev/null || echo linux)" "$(cat "$1/state")"; }
case "$cmd" in
create)
  n=$(cat "$d/count" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$d/count"
  name=$3; mkdir "$d/v/$name"; echo "ID-$n" > "$d/v/$name/id"; echo running > "$d/v/$name/state"
  case "$1" in *windows*) echo windows > "$d/v/$name/guest" ;; *macOS*) echo macOS > "$d/v/$name/guest" ;; esac
  while [ $# -gt 0 ]; do [ "$1" != --password-file ] || echo made-by-vmpal > "$2"; shift; done ;;
list) printf '{"vms":['; s=; for v in "$d"/v/*; do [ -d "$v" ] || continue; printf '%s' "$s"; json "$v"; s=,; done; echo ']}' ;;
info) [ -d "$d/v/$1" ] || { echo "no VM is named $1" >&2; exit 1; }; json "$d/v/$1" ;;
start) echo running > "$d/v/$1/state" ;;
stop) echo stopped > "$d/v/$1/state" ;;
cp) case "$2" in *password) cp "$1" "$d/password" ;; *) cp "$1" "$d/script" ;; esac ;;
set) mv "$d/v/$1" "$d/v/$3" ;;
delete) mv "$d/v/$1" "$d/gone/$(cat "$d/v/$1/id")" ;;
exec)
  echo "apt says something else"
  echo "probaci has processor - arm64"
  awk '$1 == "arm64)" || /-eq .arm64./ { on=1 } $1 == ";;" || $1 == "}" { on=0 } on && $1 == "add" { print "probaci has " $2 " " $3 " " $4 }' "$d/script" | grep -v "$(cat "$d/lose" 2>/dev/null || echo nothing-is-lost)"
  echo "probaci has package git 1:2.51" ;;
esac
`

type shopWorld struct {
	t    *testing.T
	dir  string
	shop Workshop
	said []string
}

func newShop(t *testing.T) *shopWorld {
	testutil.Isolate(t)
	w := &shopWorld{t: t, dir: t.TempDir()}
	for _, d := range []string{"v", "gone"} {
		if err := os.Mkdir(filepath.Join(w.dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.put("vmpal", imageVMPal)
	w.shop = Workshop{VMPal: filepath.Join(w.dir, "vmpal"), Say: func(s string) { w.said = append(w.said, s) }}
	was := doctor.FreeBytes
	t.Cleanup(func() { doctor.FreeBytes = was })
	doctor.FreeBytes = func(string) (uint64, bool) { return 100 << 30, true }
	return w
}

func (w *shopWorld) put(name, text string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.dir, name), []byte(text), 0o700); err != nil {
		w.t.Fatal(err)
	}
}

func (w *shopWorld) vms() string {
	there, err := makerOf(w.shop.VMPal).list(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, v := range there {
		out = append(out, v.Name+"="+v.ID+"="+v.State)
	}
	return strings.Join(out, " ")
}

func (w *shopWorld) build(name string, c Choice) VMImage {
	w.t.Helper()
	i, err := w.shop.Build(context.Background(), name, "ubuntu", "arm64", c)
	if err != nil {
		w.t.Fatal(err)
	}
	return i
}

func (w *shopWorld) state(name string) string {
	w.t.Helper()
	all, err := States(context.Background(), w.shop.VMPal)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, i := range all {
		if i.Name == name {
			return i.State
		}
	}
	return "unknown"
}

func TestAnImageIsBuiltAndWrittenDown(t *testing.T) {
	w := newShop(t)
	made := w.build("probaci-base", Choice{})
	if !made.Made || made.VM != "ID-1" || made.System != "ubuntu" || made.Processor != "arm64" || len(made.Of("runner")) != 8 || len(made.Of("tool")) != 7 || made.version("package", "git") != "1:2.51" || made.Built == "" {
		t.Errorf("%+v", made)
	}
	if got := w.vms(); got != "probaci-base=ID-1=stopped" {
		t.Errorf("left %q", got)
	}
	kept, known, err := FindImage("probaci-base")
	if err != nil || !known || kept.VM != made.VM || len(kept.Parts) != len(made.Parts) {
		t.Errorf("%+v %v %v", kept, known, err)
	}
	if s := w.state("probaci-base"); s != "ready" {
		t.Error(s)
	}
	work, err := LastWork()
	if err != nil || work.Running() || work.Ended == "" || work.Error != "" || work.Doing != "build" || !slices.Equal(work.Steps, w.said) || len(work.Steps) < 4 {
		t.Errorf("%+v %v", work, err)
	}
	if err := CheckBase(context.Background(), w.shop.VMPal, "probaci-base", "github"); err != nil {
		t.Error(err)
	}
	argv, _ := os.ReadFile(filepath.Join(w.dir, "argv"))
	if !strings.Contains(string(argv), "create download:ubuntu --name probaci-base ") {
		t.Errorf("%s", argv)
	}
	if _, err := w.shop.Build(context.Background(), "Probaci-Base", "ubuntu", "arm64", Choice{}); err == nil || w.vms() != "probaci-base=ID-1=stopped" {
		t.Errorf("a VM that was there is taken: %v %s", err, w.vms())
	}
}

func TestNothingIsLeftOfAnImageThatFails(t *testing.T) {
	for _, step := range []string{"create", "stop", "start", "cp", "exec"} {
		w := newShop(t)
		w.put("fail-"+step, "")
		if step == "create" { // it can fail when the VM is there already
			w.put("vmpal", strings.Replace(imageVMPal, `[ ! -f "$d/fail-$cmd" ] ||`, `[ ! -f "$d/fail-$cmd" ] || { [ "$cmd" != create ] || { mkdir "$d/v/$3"; echo x > "$d/v/$3/id"; echo installing > "$d/v/$3/state"; }; false; } ||`, 1))
		}
		_, err := w.shop.Build(context.Background(), "one", "ubuntu", "arm64", Choice{})
		if err == nil || !strings.Contains(err.Error(), step+" went wrong") || w.vms() != "" {
			t.Errorf("%s: %v, left %q", step, err, w.vms())
		}
		if all, _ := Images(); len(all) != 0 {
			t.Errorf("%s: written down as made: %+v", step, all)
		}
		if work, _ := LastWork(); !strings.Contains(work.Error, "went wrong") || work.Running() {
			t.Errorf("%s: %+v", step, work)
		}
	}
	w := newShop(t)
	w.put("lose", "forgejo")
	if _, err := w.shop.Build(context.Background(), "one", "ubuntu", "arm64", Choice{}); err == nil || !strings.Contains(err.Error(), "Forgejo") || w.vms() != "" {
		t.Errorf("a runner that is missing: %v %q", err, w.vms())
	}
}

func TestAVMThatDoesNotStartIsStartedOnceMore(t *testing.T) {
	w := newShop(t)
	w.put("fail-start", "")
	w.put("vmpal", strings.Replace(imageVMPal, `[ ! -f "$d/fail-$cmd" ] || {`, `[ ! -f "$d/fail-$cmd" ] || { rm "$d/fail-$cmd";`, 1))
	w.build("one", Choice{})
	if w.vms() != "one=ID-1=stopped" || !slices.Contains(w.said, "it did not start; trying once more") {
		t.Errorf("%s %q", w.vms(), w.said)
	}
}

func TestAnImageIsRefusedBeforeAnythingStarts(t *testing.T) {
	w := newShop(t)
	try := func(name, system, processor string, c Choice, want string) {
		t.Helper()
		if _, err := w.shop.Build(context.Background(), name, system, processor, c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, not %q", err, want)
		}
	}
	try("../x", "ubuntu", "arm64", Choice{}, "cannot be the name")
	try("--force", "ubuntu", "arm64", Choice{}, "cannot be the name")
	try("one", "fedora", "arm64", Choice{}, "of macos for arm64")
	try("one", "macos", "x64", Choice{}, "of macos for arm64")
	try("one", "windows", "arm64", Choice{Only: []string{"woodpecker"}}, "woodpecker")
	try("one", "ubuntu", "riscv", Choice{}, "x64")
	try("one", "ubuntu", "arm64", Choice{Only: []string{"jenkins"}}, "jenkins")
	doctor.FreeBytes = func(string) (uint64, bool) { return 11 << 30, true }
	try("one", "ubuntu", "arm64", Choice{}, "there are 11 GB")
	if _, err := os.Stat(filepath.Join(w.dir, "argv")); err == nil {
		t.Error("VMPal was asked")
	}
}

// A name that a VM already has is not built over.
func TestAnImageIsNotBuiltOverAVMThatIsThere(t *testing.T) {
	w := newShop(t)
	w.build("base", Choice{Only: []string{"github"}})
	if _, err := w.shop.Build(context.Background(), "Base", "ubuntu", "arm64", Choice{}); err == nil || !strings.Contains(err.Error(), "there is a VM called") {
		t.Error(err)
	}
}

func TestARefreshedImageTakesThePlaceOfTheOldOne(t *testing.T) {
	w := newShop(t)
	w.build("base", Choice{Only: []string{"github"}})
	old, _, _ := FindImage("base")
	old.Parts[0].Version = "1.0.0" // as an older probaci left it
	if err := old.keep(); err != nil {
		t.Fatal(err)
	}
	if s := w.state("base"); s != "outdated" {
		t.Error(s)
	}
	for _, step := range []string{"create", "exec", "set"} {
		w.put("fail-"+step, "")
		if _, err := w.shop.Refresh(context.Background(), "base"); err == nil || w.vms() != "base=ID-1=stopped" || w.state("base") != "outdated" {
			t.Errorf("%s: %v, left %q", step, err, w.vms())
		}
		if err := os.Remove(filepath.Join(w.dir, "fail-"+step)); err != nil {
			t.Fatal(err)
		}
	}
	fresh, err := w.shop.Refresh(context.Background(), "base")
	if err != nil || fresh.Name != "base" || w.vms() != "base="+fresh.VM+"=stopped" || w.state("base") != "ready" || !slices.Equal(fresh.Only, []string{"github"}) {
		t.Errorf("%+v %v %q", fresh, err, w.vms())
	}
	if all, err := Images(); err != nil || len(all) != 1 {
		t.Errorf("%+v %v", all, err)
	}
	if n := beside(strings.Repeat("a", 63), " next"); len(n) != 63 || !vmRe.MatchString(n) {
		t.Errorf("%q", n)
	}
}

func TestOnlyItsOwnUnusedImageIsRemoved(t *testing.T) {
	w := newShop(t)
	ctx := context.Background()
	refused := func(name, want string) {
		t.Helper()
		before := w.vms()
		if err := w.shop.Remove(ctx, name); err == nil || !strings.Contains(err.Error(), want) || w.vms() != before {
			t.Errorf("%v, not %q; left %q", err, want, w.vms())
		}
	}
	mine := filepath.Join(w.dir, "v", "mine")
	if err := os.Mkdir(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	w.put("v/mine/id", "ID-mine\n")
	w.put("v/mine/state", "stopped\n")
	refused("mine", "did not make")
	made, err := w.shop.Prepare(ctx, "mine", Choice{})
	if err != nil || made.Made || made.VM != "ID-mine" {
		t.Fatalf("%+v %v", made, err)
	}
	refused("mine", "did not make")
	if _, err := w.shop.Refresh(ctx, "mine"); err == nil || !strings.Contains(err.Error(), "did not make") {
		t.Errorf("a VM of the user's is replaced: %v", err)
	}

	w.build("base", Choice{})
	setup := &Setup{Pools: []Pool{{Name: "fast", Backend: "vm", VM: "base"}, {Name: "slow", Backend: "container"}}}
	if got := setup.Using("base"); !slices.Equal(got, []string{"fast"}) {
		t.Errorf("%v", got)
	}
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": "connections:\n  - {name: w, platform: github, repo: a/b, token: gh}\npools:\n  - {name: fast, on: w, backend: vm, vm: base, labels: [self-hosted], min: 0, max: 1, cpus: 1, memory: 1g, timeout: 30m}\n"})
	refused("base", "the pool fast uses")
	if err := os.Remove(filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "runners.yml")); err != nil {
		t.Fatal(err)
	}
	w.put("v/base/id", "ID-another\n") // made by someone with the same name
	refused("base", "not the one that probaci made")
	if s := w.state("base"); s != "replaced" {
		t.Error(s)
	}
	i, _, _ := FindImage("base")
	w.put("v/base/id", i.VM+"\n")
	if err := w.shop.Remove(ctx, "base"); err != nil || w.vms() != "mine=ID-mine=stopped" {
		t.Errorf("%v %q", err, w.vms())
	}
	argv, _ := os.ReadFile(filepath.Join(w.dir, "argv"))
	if !strings.HasSuffix(strings.TrimSpace(string(argv)), "delete base\nlist --json") {
		t.Errorf("not into the Trash: %s", argv)
	}
}

func TestAnImageWithoutGitHubsRunnerIsNotCloned(t *testing.T) {
	w := newShop(t)
	w.build("base", Choice{Only: []string{"gitlab"}})
	if err := CheckBase(context.Background(), w.shop.VMPal, "base", "github"); err == nil || !strings.Contains(err.Error(), "GitHub's runner is not in") {
		t.Error(err)
	}
}

func TestOneImageAtATime(t *testing.T) {
	w := newShop(t)
	err := w.shop.work(context.Background(), "build", "one", func(func(string)) error {
		if work, err := LastWork(); err != nil || !work.Running() || work.Image != "one" {
			t.Errorf("%+v %v", work, err)
		}
		_, err := w.shop.Build(context.Background(), "two", "ubuntu", "arm64", Choice{})
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "already: build of one, since ") || w.vms() != "" {
		t.Errorf("%v %q", err, w.vms())
	}
	if err := w.shop.work(context.Background(), "build", "one", func(func(string)) error { return errors.New("\x1b[31mred") }); err == nil {
		t.Error("an error is lost")
	}
	if work, _ := LastWork(); strings.Contains(work.Error, "\x1b") {
		t.Errorf("%q", work.Error)
	}
}

func TestWorkEndsBeforeTheDiskIsFull(t *testing.T) {
	was := lookEvery
	t.Cleanup(func() { lookEvery = was })
	lookEvery = 5 * time.Millisecond
	fill := func(w *shopWorld) { // it hangs as a VM does whose disk is full, and the space is gone then
		w.put("vmpal", strings.Replace(imageVMPal, "\nexec)\n", "\nexec) touch \"$d/full\"; exec sleep 60 ;;\nnever)\n", 1))
		doctor.FreeBytes = func(string) (uint64, bool) {
			if _, err := os.Stat(filepath.Join(w.dir, "full")); err == nil {
				return 1 << 30, true
			}
			return 100 << 30, true
		}
	}
	w := newShop(t)
	fill(w)
	began := time.Now()
	_, err := w.shop.Build(context.Background(), "one", "ubuntu", "arm64", Choice{})
	if err == nil || !strings.Contains(err.Error(), "less than 3 GB of free space") || time.Since(began) > 30*time.Second || w.vms() != "" {
		t.Errorf("%v after %s, left %q", err, time.Since(began), w.vms())
	}
	argv, _ := os.ReadFile(filepath.Join(w.dir, "argv"))
	if strings.Count(string(argv), "stop one") != 1 { // the one after it was made
		t.Errorf("a VM that hangs is asked to shut down: %s", argv)
	}

	w = newShop(t)
	w.build("base", Choice{})
	fill(w)
	if _, err := w.shop.Refresh(context.Background(), "base"); err == nil || !strings.Contains(err.Error(), "free space") || w.vms() != "base=ID-1=stopped" {
		t.Errorf("%v, left %q", err, w.vms())
	}
	if _, err := w.shop.Prepare(context.Background(), "base", Choice{}); err == nil || !strings.Contains(err.Error(), "free space") || w.vms() != "base=ID-1=stopped" {
		t.Errorf("%v, left %q", err, w.vms())
	}
}

// A build that may start must have what it takes before the watcher ends it.
func TestAnImageStartsOnlyWithTheSpaceItMayUse(t *testing.T) {
	n := 0
	for _, s := range Systems {
		for processor := range s.From {
			n++
			takes := room[s.Name+"-"+processor]
			if takes < 12<<30 {
				t.Errorf("%s for %s takes %d", s.Name, processor, takes)
			}
			if err := enough(s.Name, processor, takes+spare); err != nil {
				t.Errorf("%s for %s: %v", s.Name, processor, err)
			}
			if err := enough(s.Name, processor, takes+spare-1); err == nil {
				t.Errorf("%s for %s may start although it would be stopped", s.Name, processor)
			}
		}
	}
	if n != 7 || len(room) != n {
		t.Errorf("%d systems, and room for %d", n, len(room))
	}
}

func TestLinuxHasADesktopOnlyWhereItsSetupNeedsOne(t *testing.T) {
	for system, want := range map[string]string{"ubuntu": "create download:ubuntu ", "centos": "create download:centOS "} {
		w := newShop(t)
		if _, err := w.shop.Build(context.Background(), "one", system, "arm64", Choice{}); err != nil {
			t.Fatal(err)
		}
		if argv, _ := os.ReadFile(filepath.Join(w.dir, "argv")); !strings.Contains(string(argv), want) || !strings.Contains(string(argv), " --terminal-only") {
			t.Errorf("%s:\n%s", system, argv)
		}
	}
}

// Each system is filled in its own way, and what is written down says which it is.
func TestImagesOfWindowsAndMacOS(t *testing.T) {
	for system, want := range map[string]struct {
		runners  int
		has, not []string
	}{
		"windows": {5, []string{"create download:windows ", `--admin --timeout 2h -- powershell.exe `, `-File C:\Users\Public\probaci-prepare.ps1`}, []string{"--terminal-only", "password"}},
		"macos":   {7, []string{"create download:macOS ", "--password-file ", "exec one --timeout 2h -- /bin/bash probaci-prepare.sh", "one:probaci-password"}, []string{"--terminal-only", "--admin"}},
	} {
		w := newShop(t)
		made, err := w.shop.Build(context.Background(), "one", system, "arm64", Choice{})
		if err != nil {
			t.Fatal(err)
		}
		if made.Guest != system || made.Runs() != system || made.System != system || len(made.Of("runner")) != want.runners || made.Has("forgejo") || w.state("one") != "ready" {
			t.Errorf("%s: %+v %s", system, made, w.state("one"))
		}
		argv, _ := os.ReadFile(filepath.Join(w.dir, "argv"))
		for _, h := range want.has {
			if !strings.Contains(string(argv), h) {
				t.Errorf("%s: %q is missing in\n%s", system, h, argv)
			}
		}
		for _, n := range want.not {
			if strings.Contains(string(argv), n) {
				t.Errorf("%s: %q is there in\n%s", system, n, argv)
			}
		}
		if err := CheckBase(context.Background(), w.shop.VMPal, "one", "github"); err != nil {
			t.Errorf("%s: %v", system, err)
		}
		if system == "macos" { // the password is on this computer only while it is needed
			line := string(argv)[strings.Index(string(argv), "--password-file ")+len("--password-file "):]
			if _, err := os.Stat(strings.Fields(line)[0]); !os.IsNotExist(err) {
				t.Errorf("the password is still there: %v", err)
			}
			if raw, _ := os.ReadFile(filepath.Join(w.dir, "password")); string(raw) != "made-by-vmpal\n" {
				t.Errorf("the VM was given %q", raw)
			}
		}
		if _, err := w.shop.Build(context.Background(), "two", system, "arm64", Choice{Only: []string{"forgejo"}}); err == nil || !strings.Contains(err.Error(), `no runner "forgejo" for `+system) {
			t.Errorf("%s: %v", system, err)
		}
	}
	if err := Possible("one", "macos", "x64", Choice{}); err == nil {
		t.Error("an image of macOS for x64 is possible")
	}
}

func TestANoteWithoutAProcessorIsNotUpToDate(t *testing.T) {
	if n := (VMImage{Name: "one", Guest: "linux"}).newer(); len(n) != 1 || !strings.Contains(n[0], "no processor") {
		t.Errorf("%v", n)
	}
}

func TestPoolsKeepToWhatVMPalRuns(t *testing.T) {
	w := newShop(t)
	for name, system := range map[string]string{"mac": "macos", "win": "windows", "lin": "ubuntu"} {
		if _, err := w.shop.Build(context.Background(), name, system, "arm64", Choice{}); err != nil {
			t.Fatal(err)
		}
	}
	add := func(name, vm, memory string, most int) error {
		return Update(context.Background(), func(s *Setup) error {
			if len(s.Connections) == 0 {
				s.Connections = []Connection{{Name: "one", Platform: "github", Repo: "a/b", Token: "gh"}}
			}
			s.Pools = append(s.Pools, Pool{Name: name, On: "one", Backend: "vm", VM: vm, Labels: []string{name}, Max: most, CPUs: 1, Memory: memory, Timeout: "1h"})
			return nil
		})
	}
	for _, c := range []struct {
		name, vm, memory string
		most             int
		why              string
	}{
		{"a", "mac", "4g", 3, "at once"},
		{"a", "mac", "2g", 1, "4g"},
		{"a", "win", "2g", 1, "4g"},
		{"a", "lin", "1g", 3, ""},
		{"b", "win", "4g", 1, ""},
		{"c", "mac", "4g", 1, ""},
		{"d", "mac", "4g", 2, "would want 3"},
		{"d", "mac", "4g", 1, ""},
	} {
		if err := add(c.name, c.vm, c.memory, c.most); c.why == "" && err != nil || c.why != "" && (err == nil || !strings.Contains(err.Error(), c.why)) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// Making a macOS image takes one of the two VMs with macOS that a Mac runs at once.
func TestAMacOSImageWaitsForAFreePlace(t *testing.T) {
	w := newShop(t)
	runs := func(name, state string) {
		if err := os.MkdirAll(filepath.Join(w.dir, "v", name), 0o700); err != nil {
			t.Fatal(err)
		}
		for file, text := range map[string]string{"id": name, "state": state, "guest": "macOS"} {
			w.put(filepath.Join("v", name, file), text)
		}
	}
	runs("one", "running")
	runs("two", "running")
	build := func(name, system string) error {
		_, err := w.shop.Build(context.Background(), name, system, "arm64", Choice{})
		return err
	}
	if err := build("mac", "macos"); err == nil || !strings.Contains(err.Error(), "2 are running") {
		t.Errorf("%v", err)
	}
	if err := build("win", "windows"); err != nil {
		t.Errorf("Windows waits too: %v", err)
	}
	runs("two", "stopped")
	if err := build("mac", "macos"); err != nil {
		t.Errorf("one is free: %v", err)
	}
	if argv, _ := os.ReadFile(filepath.Join(w.dir, "argv")); strings.Count(string(argv), "--wait --timeout 3h ") != 2 {
		t.Errorf("a slow download is cut off\n%s", argv)
	}
}

func TestPoolsAreJudgedAgainWhenTheirImageIsThere(t *testing.T) {
	w := newShop(t)
	change := func(do func(*Setup)) error {
		return Update(context.Background(), func(s *Setup) error { do(s); return nil })
	}
	if err := change(func(s *Setup) {
		s.Connections = []Connection{{Name: "one", Platform: "github", Repo: "a/b", Token: "gh"}}
		s.Pools = []Pool{{Name: "early", On: "one", Backend: "vm", VM: "mac", Labels: []string{"x"}, Max: 3, CPUs: 1, Memory: "1g", Timeout: "1h"}}
	}); err != nil {
		t.Fatal(err)
	}
	judged := func() error {
		s, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		return s.FitGuests(nil)
	}
	if err := judged(); err != nil {
		t.Errorf("nothing is known of its image yet: %v", err)
	}
	if _, err := w.shop.Build(context.Background(), "mac", "macos", "arm64", Choice{}); err != nil {
		t.Fatal(err)
	}
	if err := judged(); err == nil || !strings.Contains(err.Error(), "at once") {
		t.Errorf("%v", err)
	}
	// A note that cannot be read keeps nobody from changing a pool.
	file, err := imageFile("broken")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := change(func(s *Setup) { s.Pools[0].Paused = true }); err != nil {
		t.Errorf("a pool cannot be paused: %v", err)
	}
}

// A clone is started as the note about its VM says, so an old note must not pass.
func TestANoteAboutAnotherVMIsNotBelieved(t *testing.T) {
	w := newShop(t)
	if _, err := w.shop.Build(context.Background(), "one", "windows", "arm64", Choice{}); err != nil {
		t.Fatal(err)
	}
	check := func() error { return CheckBase(context.Background(), w.shop.VMPal, "one", "github") }
	if err := check(); err != nil {
		t.Fatal(err)
	}
	w.put("v/one/id", "ID-9")
	w.put("v/one/guest", "linux")
	if err := check(); err == nil || !strings.Contains(err.Error(), "about another VM") {
		t.Errorf("%v", err)
	}
}
