//go:build unix

package fleet

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// script writes a hook of a pool that adds its name and what it was told to a file.
func script(t *testing.T, dir, name, more string) string {
	t.Helper()
	file := filepath.Join(dir, name+".sh")
	testutil.Write(t, dir, map[string]string{name + ".sh": `echo "` + name + ` $PROBACI_POOL $PROBACI_RUNNER $PROBACI_EXIT" >> "` + dir + `/ran"` + "\n" + more + "\n"})
	return file
}

func contents(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (w *world) hooked(h Hooks) {
	w.t.Helper()
	w.ok(Update(context.Background(), func(s *Setup) error {
		return s.EditPool(s.Pools[0].Name, w.now.Add(-time.Hour), func(p *Pool) { p.Hooks = &h })
	}))
}

func TestHooksBelongToAPoolOfVMsAndAreWholePaths(t *testing.T) {
	good := Pool{Name: "fast", On: "w", Backend: "vm", Max: 1, CPUs: 1, Memory: "1g", Timeout: "1h", Hooks: &Hooks{OnEnd: "/x/end.sh"}}
	if err := good.check(); err != nil {
		t.Error(err)
	}
	container := good
	container.Backend = "container"
	relative := good
	relative.Hooks = &Hooks{BeforeJob: "setup.sh"}
	for _, p := range []Pool{container, relative} {
		if err := p.check(); err == nil {
			t.Errorf("%s with %+v is accepted", p.Backend, *p.Hooks)
		}
	}
}

// What a clone runs around the runner: the script before it, the runner, the script after.
func TestAJobHasItsHooksAroundItInTheClone(t *testing.T) {
	run := func(before, job string) (int, string) {
		home := t.TempDir()
		testutil.Write(t, home, map[string]string{"probaci-before": before, "probaci-after": `echo "after $PROBACI_EXIT"`})
		c := exec.Command("/bin/sh", "-c", hooked(Pool{Hooks: &Hooks{BeforeJob: "/b", AfterJob: "/a"}}, job))
		c.Env = append(os.Environ(), "HOME="+home)
		out, _ := c.CombinedOutput()
		return c.ProcessState.ExitCode(), string(out)
	}
	if code, out := run("echo before", "echo job; exec sh -c 'exit 7'"); code != 7 || out != "before\njob\nafter 7\n" {
		t.Errorf("exit %d: %q", code, out)
	}
	if code, out := run("exit 3", "echo job"); code != 78 || strings.Contains(out, "job\n") || !strings.HasSuffix(out, "the before-job script failed\n") {
		t.Errorf("exit %d: %q", code, out)
	}
	if got := hooked(Pool{}, "echo job"); got != "echo job" {
		t.Errorf("a pool without hooks changes what runs: %q", got)
	}
}

func TestTheCloneIsGivenTheScriptsAndNothingElseOfThisComputer(t *testing.T) {
	p := Pool{CPUs: 1, Memory: "1g", Hooks: &Hooks{BeforeJob: "/x/b.sh", AfterJob: "/x/a.sh", OnStart: "/x/s.sh", OnEnd: "/x/e.sh"}}
	args := strings.Join(VMArgs(p, "github", "linux", "n", "/f"), " ")
	for _, want := range []string{"--copy-in /f:probaci-jit", "--copy-in /x/b.sh:probaci-before", "--copy-in /x/a.sh:probaci-after", "--isolated"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in %s", want, args)
		}
	}
	if strings.Contains(args, "/x/s.sh") || strings.Contains(args, "/x/e.sh") {
		t.Error("a script for this computer is sent into the clone: " + args)
	}
}

func TestScriptsOnThisComputerRunWhenACloneStartsAndEnds(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	dir := t.TempDir()
	w.hooked(Hooks{OnStart: script(t, dir, "start", ""), OnEnd: script(t, dir, "end", `cp "$PROBACI_LOG" "`+dir+`/log"`)})
	s := w.openedVM()
	name := w.begun(s)
	if got := contents(t, filepath.Join(dir, "ran")); got != "start fast "+name+" \n" {
		t.Fatalf("%q", got)
	}
	// A pool that is gone does not take its clean-up with it.
	w.ok(Update(context.Background(), func(s *Setup) error { return s.RemovePool("fast") }))
	delete(w.runners, w.runner().ID)
	w.waiting = nil
	w.ends(name, "0")
	w.stopped(name)
	w.step(s, false)
	if got := contents(t, filepath.Join(dir, "ran")); got != "start fast "+name+" \nend fast "+name+" 0\n" {
		t.Errorf("%q", got)
	}
	if !strings.Contains(contents(t, filepath.Join(dir, "log")), "hello") {
		t.Error("the log was gone before the script could keep it")
	}
	if len(w.left()) != 0 {
		t.Error(w.left())
	}
}

func TestNoCloneStartsWhenTheStartScriptFailsOrAScriptIsMissing(t *testing.T) {
	for name, c := range map[string]struct {
		hooks Hooks
		want  string
		ended int
	}{
		"fails":   {Hooks{OnStart: "start"}, "no disk to mount", 1},
		"missing": {Hooks{BeforeJob: "/nowhere/setup.sh"}, "/nowhere/setup.sh", 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := vmWorld(t, "min: 0, max: 1")
			dir := t.TempDir()
			c.hooks.OnEnd = script(t, dir, "end", "")
			if c.hooks.OnStart != "" {
				c.hooks.OnStart = script(t, dir, "start", "echo no disk to mount >&2; exit 1")
			}
			w.hooked(c.hooks)
			w.waiting = [][]string{{"self-hosted", "linux"}}
			if alive := w.step(w.openedVM(), false); len(alive) != 0 || len(w.runners) != 0 || len(w.left()) != 0 || strings.Contains(w.read("vmpal-argv"), "run ") {
				t.Errorf("%+v %v %v", alive, w.runners, w.left())
			}
			if !strings.Contains(w.said("problem"), c.want) {
				t.Errorf("%q", w.said("problem"))
			}
			ran, _ := os.ReadFile(filepath.Join(dir, "ran"))
			if got := strings.Count(string(ran), "end "); got != c.ended {
				t.Errorf("the end script ran %s times", strconv.Itoa(got))
			}
		})
	}
}
