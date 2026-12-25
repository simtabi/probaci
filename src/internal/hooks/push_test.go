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

// The installed script must hand git's list of pushed refs to probaci, and to a
// hook that was there before it, and stop the push when probaci refuses.
func TestPrePushScriptPassesTheRefsOn(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the stand-in below is a shell script
	}
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	remote, bin := t.TempDir(), t.TempDir()
	testutil.Git(t, remote, "init", "-q", "--bare")
	testutil.Git(t, dir, "remote", "add", "origin", remote)
	log := filepath.Join(bin, "log")
	fake := "#!/bin/sh\necho \"$*\" >> " + log + "\n[ \"$1 $2\" = 'hook git' ] && { cat >> " + log + "; exit ${REFUSE:-0}; }\nexit 0\n"
	earlier := "#!/bin/sh\necho earlier >> " + log + "\ncat >> " + log + "\n"
	for p, body := range map[string]string{filepath.Join(bin, "probaci"): fake, filepath.Join(dir, ".git", "hooks", "pre-push"): earlier} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := hooks.Install(dir, "git"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	head := testutil.Git(t, dir, "rev-parse", "HEAD")

	t.Setenv("REFUSE", "1")
	if out, err := exec.Command("git", "-C", dir, "push", "origin", "main").CombinedOutput(); err == nil {
		t.Errorf("the push went through: %s", out)
	}
	b, _ := os.ReadFile(log)
	if strings.Contains(string(b), "run . --tier") {
		t.Errorf("the tier ran for a push that was already refused:\n%s", b)
	}
	t.Setenv("REFUSE", "0")
	if out, err := exec.Command("git", "-C", dir, "push", "origin", "main").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ = os.ReadFile(log)
	if n := strings.Count(string(b), "refs/heads/main "+head); n != 4 {
		t.Errorf("want the refs seen 4 times (two pushes, two readers), got %d:\n%s", n, b)
	}
	if !strings.Contains(string(b), "run . --tier pre-push --reviewed-only") {
		t.Errorf("the tier did not run:\n%s", b)
	}
}

// The pre-push tier tests the checked-out tree, so nothing else may be pushed.
func TestCheckPush(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	old := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Write(t, dir, map[string]string{"a": "2"})
	testutil.Git(t, dir, "commit", "-qam", "two")
	head := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Git(t, dir, "tag", "-a", "-m", "x", "v1", head)
	tag := testutil.Git(t, dir, "rev-parse", "v1")
	zero := strings.Repeat("0", 40)
	ref := func(sha string) string { return "refs/heads/x " + sha + " refs/heads/x " + zero + "\n" }
	check := func(refs string, ok bool) {
		t.Helper()
		if err := hooks.CheckPush(dir, strings.NewReader(refs)); (err == nil) != ok {
			t.Errorf("%q: %v", refs, err)
		}
	}
	check(ref(head), true)
	check(ref(tag), true) // an annotated tag on the checked-out commit
	check("", true)
	check(ref(zero), true)
	check(ref(old), false)
	check(ref(head)+ref(old), false)
	check("garbage\n", false)
	testutil.Write(t, dir, map[string]string{"a": "3"})
	check(ref(head), false)
	check(ref(zero), true) // a deletion pushes no code, whatever the tree holds
}

func TestOldHooksAreNamed(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	if _, err := hooks.Install(dir, "git"); err != nil {
		t.Fatal(err)
	}
	if old := hooks.Outdated(dir); len(old) != 0 {
		t.Errorf("new hooks are called old: %v", old)
	}
	p := filepath.Join(dir, ".git", "hooks", "pre-push")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+hooks.Marker+"\nexec probaci run --tier pre-push\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if old := hooks.Outdated(dir); len(old) != 1 || old[0] != "pre-push" {
		t.Errorf("got %v", old)
	}
}

func TestARunInASubfolderIsNoChange(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"app/a.go": "package a\n", "app/.probaci.yml": "version: 1\n"})
	testutil.Write(t, dir, map[string]string{"app/.probaci/last": "x", "app/.probaci/runs/x/record.json": "{}"})
	head := testutil.Git(t, dir, "rev-parse", "HEAD")
	refs := "refs/heads/main " + head + " refs/heads/main " + strings.Repeat("0", 40) + "\n"
	if err := hooks.CheckPush(dir, strings.NewReader(refs)); err != nil {
		t.Error(err)
	}
	testutil.Write(t, dir, map[string]string{"app/b.go": "package a\n"})
	if err := hooks.CheckPush(dir, strings.NewReader(refs)); err == nil {
		t.Error("a new file is no change")
	}
	if err := os.Remove(filepath.Join(dir, "app", "b.go")); err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{"lib/.probaci/last": "x"}) // no project there, so a run copies it
	if err := hooks.CheckPush(dir, strings.NewReader(refs)); err == nil {
		t.Error("a file named like run state is no change")
	}
}
