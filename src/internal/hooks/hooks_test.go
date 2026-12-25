package hooks_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/hooks"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestInstallKeepsAndRestoresExistingHook(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	hookDir := filepath.Join(dir, ".git", "hooks")
	_ = os.WriteFile(filepath.Join(hookDir, "pre-commit"), []byte("#!/bin/sh\necho mine\n"), 0o755)
	res, err := hooks.Install(dir, "git")
	if err != nil || len(res.Written) != 2 || len(res.Kept) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	b, _ := os.ReadFile(filepath.Join(hookDir, "pre-commit"))
	if !strings.Contains(string(b), hooks.Marker) || !strings.Contains(string(b), "pre-commit.pre-probaci") {
		t.Fatalf("hook: %s", b)
	}
	if fi, _ := os.Stat(filepath.Join(hookDir, "pre-push")); runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
		t.Fatal("hook not executable")
	}
	if _, err := hooks.Install(dir, "git"); err != nil {
		t.Fatal("reinstall must be idempotent:", err)
	}
	if _, err := hooks.Uninstall(dir); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(hookDir, "pre-commit"))
	if string(b) != "#!/bin/sh\necho mine\n" {
		t.Fatalf("original hook not restored: %s", b)
	}
	if _, err := os.Stat(filepath.Join(hookDir, "pre-push")); !os.IsNotExist(err) {
		t.Fatal("managed pre-push not removed")
	}
}

func TestLefthook(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	res, err := hooks.Install(dir, "lefthook")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "lefthook.yml"))
	if !strings.Contains(string(b), "probaci run . --tier pre-push --reviewed-only") || res.Manager != "lefthook" {
		t.Fatalf("lefthook.yml: %s", b)
	}
	testutil.Write(t, dir, map[string]string{"lefthook.yml": "pre-commit:\n  jobs: []\n"})
	if _, err := hooks.Install(dir, "lefthook"); err == nil {
		t.Fatal("an existing lefthook.yml must not be overwritten")
	}
}

func TestInstallRefusesASharedHooksFolder(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	shared := t.TempDir()
	testutil.Git(t, dir, "config", "core.hooksPath", shared)
	if _, err := hooks.Install(dir, "git"); err == nil || !strings.Contains(err.Error(), shared) {
		t.Errorf("got %v", err)
	}
	if left, _ := os.ReadDir(shared); len(left) != 0 {
		t.Errorf("wrote %v", left)
	}
	testutil.Git(t, dir, "config", "core.hooksPath", ".githooks")
	if _, err := hooks.Install(dir, "git"); err != nil {
		t.Errorf("a folder of the project's own: %v", err)
	}
}

func TestASecondInstallKeepsTheFirstSavedHook(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	p := filepath.Join(dir, ".git", "hooks", "pre-commit")
	for i, body := range []string{"#!/bin/sh\necho one\n", "#!/bin/sh\necho two\n"} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := hooks.Install(dir, "git"); (err != nil) != (i == 1) {
			t.Fatalf("install %d: %v", i+1, err)
		}
	}
	saved, _ := os.ReadFile(p + ".pre-probaci")
	now, _ := os.ReadFile(p)
	if !strings.Contains(string(saved), "one") || !strings.Contains(string(now), "two") {
		t.Errorf("saved %q, current %q", saved, now)
	}
}
