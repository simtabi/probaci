package hooks_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/hooks"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const conf = "version: 1\njobs: []\n"

// git runs hooks at the top of the work tree, so a hook names the project it is for.
func TestAHookNamesAProjectInASubfolder(t *testing.T) {
	testutil.Isolate(t)
	odd := "it's $(touch made) here"
	dir := testutil.Repo(t, map[string]string{"app/.probaci.yml": conf, "app/src/a": "1", "other/.probaci.yml": conf, odd + "/.probaci.yml": conf})
	p := filepath.Join(dir, ".git", "hooks", "pre-push")
	if _, err := hooks.Install(filepath.Join(dir, "app", "src"), "git"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	for _, want := range []string{"probaci run './app' --tier pre-push", "probaci status post './app' --if-configured", "probaci hook git pre-push"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in\n%s", want, b)
		}
	}
	if old := hooks.Outdated(dir); len(old) != 0 {
		t.Errorf("called old: %v", old)
	}
	if _, err := hooks.Install(filepath.Join(dir, "app"), "git"); err != nil {
		t.Errorf("again for the same project: %v", err)
	}
	if _, err := hooks.Install(filepath.Join(dir, "other"), "git"); err == nil || !strings.Contains(err.Error(), `"app"`) {
		t.Errorf("a second project took the hook over: %v", err)
	}
	if now, _ := os.ReadFile(p); string(now) != string(b) {
		t.Error("a refused install changed the hook")
	}
	if runtime.GOOS == "windows" {
		return // the rest runs the script
	}
	if _, err := hooks.Uninstall(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := hooks.Install(filepath.Join(dir, odd), "git"); err != nil {
		t.Fatal(err)
	}
	progs := t.TempDir()
	log := filepath.Join(progs, "log")
	if err := os.WriteFile(filepath.Join(progs, "probaci"), []byte("#!/bin/sh\nprintf '%s|' \"$@\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", progs+string(os.PathListSeparator)+os.Getenv("PATH"))
	c := exec.Command(filepath.Join(dir, ".git", "hooks", "pre-commit"))
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if b, _ := os.ReadFile(log); !strings.HasPrefix(string(b), "run|./"+odd+"|--tier|") {
		t.Errorf("ran %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "made")); err == nil {
		t.Error("the folder's name ran as a command")
	}
}

func TestLefthookNamesTheProjectAtTheTop(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"app/.probaci.yml": conf})
	if _, err := hooks.Install(filepath.Join(dir, "app"), "lefthook"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "lefthook.yml"))
	if !strings.Contains(string(b), "probaci run './app' --tier pre-push") {
		t.Errorf("%s", b)
	}
}

// husky's script finds the project's hook by the name it is run under.
func TestHuskysHooksAreLeftAlone(t *testing.T) {
	testutil.Isolate(t)
	shim := "#!/usr/bin/env sh\n. \"$(dirname \"$0\")/h\"\n"
	dir := testutil.Repo(t, map[string]string{".husky/_/pre-commit": shim, ".husky/pre-commit": "exit 1\n"})
	testutil.Git(t, dir, "config", "core.hooksPath", ".husky/_")
	_, err := hooks.Install(dir, "auto")
	if err == nil || !strings.Contains(err.Error(), "probaci hook git pre-push && probaci run . --tier pre-push") {
		t.Errorf("got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".husky", "_", "pre-commit")); string(b) != shim {
		t.Errorf("husky's file is now %s", b)
	}
}

// Where sange runs probaci, a hook of our own would run every check twice.
func TestNoHooksWhereSangeRunsProbaci(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the stand-in is a shell script
	}
	testutil.Isolate(t)
	progs := t.TempDir()
	t.Setenv("PATH", progs+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, c := range []struct {
		name, answer string
		config       []string
		manager      string
	}{
		{"guarded", "0", []string{"hook.sange-pre-push.command", "sange hook run pre-push"}, "sange"},
		{"a sange without the gate", "64", []string{"hook.sange-pre-push.command", "sange hook run pre-push"}, "git"},
		{"switched off here", "0", []string{"hook.sange-pre-push.command", "x", "hook.sange-pre-push.enabled", "false"}, "git"},
		{"not guarded", "0", nil, "git"},
	} {
		if err := os.WriteFile(filepath.Join(progs, "sange"), []byte("#!/bin/sh\nexit "+c.answer+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		dir := testutil.Repo(t, map[string]string{"a": "1"})
		for i := 0; i < len(c.config); i += 2 {
			testutil.Git(t, dir, "config", c.config[i], c.config[i+1])
		}
		res, err := hooks.Install(dir, "auto")
		if err != nil || res.Manager != c.manager {
			t.Fatalf("%s: %+v %v", c.name, res, err)
		}
		_, missing := os.Stat(filepath.Join(dir, ".git", "hooks", "pre-push"))
		if (missing != nil) != (c.manager == "sange") {
			t.Errorf("%s: pre-push hook: %v", c.name, missing)
		}
		if c.manager == "sange" && (len(res.Notes) != 1 || !strings.Contains(res.Notes[0], hooks.SangeCommand)) {
			t.Errorf("%s: %v", c.name, res.Notes)
		}
		if res, err := hooks.Install(dir, "git"); err != nil || res.Manager != "git" {
			t.Errorf("%s: asked for by name: %+v %v", c.name, res, err)
		}
	}
}
