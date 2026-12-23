package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

// A push goes through on the run the reviewed file asks for, not on one that .env, a
// variable or another project made pass.
func TestThePushHookTakesOnlyTheReviewedRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the hooks are shell scripts
	}
	testutil.Isolate(t)
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	conf := func(run string) map[string]string {
		return map[string]string{
			".local-ci.yml": "version: 1\nrunner: {isolation: host, timeout: 1s}\njobs:\n  - {name: a, kind: custom, tiers: [pre-push], run: '" + run + "'}\n",
			".gitignore":    ".local-ci/\n.env\n",
		}
	}
	slow, good, remote := testutil.Repo(t, conf("sleep 2")), testutil.Repo(t, conf("true")), t.TempDir()
	testutil.Git(t, remote, "init", "-q", "--bare")
	push := func(dir string) (string, bool) {
		out, err := exec.Command("git", "-C", dir, "push", remote, "HEAD:refs/heads/x").CombinedOutput()
		return string(out), err == nil
	}
	for _, dir := range []string{slow, good} {
		if out, code := lci(t, dir, "hooks", "install", "--manager", "git", "--json"); code != 0 {
			t.Fatal(out)
		}
	}
	if out, ok := push(slow); ok {
		t.Fatalf("the job takes too long, and the push went through\n%s", out)
	}
	if err := os.WriteFile(filepath.Join(slow, ".env"), []byte("LOCAL_CI_TIMEOUT=60s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, ok := push(slow); ok || !strings.Contains(out, "timeout 60s") {
		t.Errorf(".env relaxed the run and the push went through: %v\n%s", ok, out)
	}
	if err := os.Remove(filepath.Join(slow, ".env")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCAL_CI_PROJECTS", good)
	if out, ok := push(slow); ok {
		t.Errorf("another project was tested in its place\n%s", out)
	}
	if out, ok := push(good); !ok {
		t.Errorf("a good push is refused\n%s", out)
	}
}

func TestCleanUsesTheRuntimeOfThisMachine(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the stand-ins are shell scripts
	}
	testutil.Isolate(t)
	dir, progs, tmp := t.TempDir(), t.TempDir(), t.TempDir()
	log := filepath.Join(progs, "log")
	for _, p := range []string{"docker", "podman"} {
		if err := os.WriteFile(filepath.Join(progs, p), []byte("#!/bin/sh\necho "+p+" >> "+log+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old, fresh := filepath.Join(tmp, "local-ci.AbC123"), filepath.Join(tmp, "local-ci.XyZ789")
	for _, d := range []string{old, fresh} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	t.Setenv("PATH", progs+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LOCAL_CI_RUNTIME", "podman")
	if out, code := lci(t, dir, "clean", "--containers", "--json"); code != 0 {
		t.Fatal(out)
	}
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), "podman") || strings.Contains(string(b), "docker") {
		t.Errorf("called %q", b)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the folder of an old killed run is still there")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("the folder of a run that may be going is gone")
	}
}
