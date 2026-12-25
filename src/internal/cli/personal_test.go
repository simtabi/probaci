package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestThePersonalSettingsFile(t *testing.T) {
	testutil.Isolate(t)
	dir, file := t.TempDir(), filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "config.yml")
	want := func(code int, args ...string) string {
		t.Helper()
		out, got := pbc(t, dir, args...)
		if got != code {
			t.Fatalf("%v: exit %d %s", args, got, out)
		}
		return out
	}
	want(0, "config", "init", "--json")
	want(2, "config", "init", "--json")
	want(2, "config", "restore", "--json") // no copy yet
	if err := os.WriteFile(file, []byte("pull: never\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want(0, "config", "reset", "--json")
	if b, _ := os.ReadFile(file); strings.HasPrefix(string(b), "pull: never") {
		t.Errorf("reset left %q", b)
	}
	want(0, "config", "restore", "--json")
	if b, _ := os.ReadFile(file); string(b) != "pull: never\n" {
		t.Errorf("restored %q", b)
	}
	if err := os.WriteFile(file, []byte("pull: sometimes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := want(3, "status", "--json"); !strings.Contains(out, "config.yml") {
		t.Errorf("a broken file: %s", out)
	}
	want(0, "version", "--json") // which needs no settings
	if out, _ := pbc(t, dir, "doctor", "--json"); !strings.Contains(out, `"settings"`) {
		t.Errorf("doctor does not mention it: %s", out)
	}
	want(0, "config", "reset", "--json")           // which must work with a broken file
	real := filepath.Join(t.TempDir(), "mine.yml") // as a dotfile manager keeps it
	if err := os.Rename(file, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, file); err == nil {
		want(0, "config", "reset", "--json")
		if to, err := os.Readlink(file); err != nil || to != real {
			t.Errorf("reset replaced the link: %q %v", to, err)
		}
		if err := os.WriteFile(real, []byte("pull: missing\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		want(0, "config", "reset", "--json") // which puts its copy beside the real file
		want(0, "config", "restore", "--json")
		if b, _ := os.ReadFile(real); string(b) != "pull: missing\n" {
			t.Errorf("restored through the link: %q", b)
		}
	}
	want(2, "config", "edit", "--json") // no terminal
}

func TestInstallAndUninstall(t *testing.T) {
	testutil.Isolate(t)
	dir, to := t.TempDir(), filepath.Join(t.TempDir(), "bin")
	name := "probaci"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for range 2 { // the second replaces the first
		if out, code := pbc(t, dir, "install", "--dir", to, "--json"); code != 0 || !strings.Contains(out, `"on_path": false`) {
			t.Fatalf("install: exit %d %s", code, out)
		}
	}
	if fi, err := os.Stat(filepath.Join(to, name)); err != nil || fi.Size() < 1<<20 {
		t.Fatalf("installed %v %v", fi, err)
	}
	pbc(t, dir, "config", "init")
	settings := filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "config.yml")
	key := filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "signing.key")
	if err := os.WriteFile(key, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code := pbc(t, dir, "uninstall", "--dir", to, "--purge", "--dry-run"); code != 0 {
		t.Fatal(code)
	}
	for _, f := range []string{settings, filepath.Join(to, name)} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("--dry-run removed %s", f)
		}
	}
	if out, code := pbc(t, dir, "uninstall", "--dir", to, "--purge", "--json"); code != 0 {
		t.Fatalf("uninstall: exit %d %s", code, out)
	}
	for f, kept := range map[string]bool{settings: false, filepath.Join(to, name): false, key: true} {
		if _, err := os.Stat(f); (err == nil) != kept {
			t.Errorf("%s: kept %v, want %v", f, err == nil, kept)
		}
	}
	// A copy removes itself too, which Windows makes hard for a program that runs.
	if out, code := pbc(t, dir, "install", "--dir", to, "--json"); code != 0 {
		t.Fatalf("install: exit %d %s", code, out)
	}
	if out, err := exec.Command(filepath.Join(to, name), "uninstall", "--dir", to).CombinedOutput(); err != nil {
		t.Errorf("a copy that removes itself: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(to, name)); err == nil {
		t.Error("the copy is still there")
	}
	if err := os.Symlink(key, filepath.Join(to, name)); err == nil {
		if err := os.WriteFile(settings, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, code := pbc(t, dir, "uninstall", "--dir", to, "--purge", "--json"); code != 4 {
			t.Errorf("exit %d %s", code, out)
		}
		if _, err := os.Stat(settings); err == nil {
			t.Error("the link kept --purge from removing the settings")
		}
		for _, c := range []string{"install", "uninstall"} {
			if out, code := pbc(t, dir, c, "--dir", to, "--json"); code != 4 {
				t.Errorf("%s over a link: exit %d %s", c, code, out)
			}
		}
	}
}

func TestDocsAndLogs(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": job("echo canary-in-the-output")})
	if out, code := pbc(t, dir, "docs", "guardrails"); code != 0 || !strings.HasPrefix(out, "# ") {
		t.Errorf("docs: exit %d %.80s", code, out)
	}
	if out, code := pbc(t, dir, "docs", "--json"); code != 0 || !strings.Contains(out, `"sandbox"`) {
		t.Errorf("topics: exit %d %.80s", code, out)
	}
	if out, code := pbc(t, dir, "docs", "nothing", "--json"); code != 2 || !strings.Contains(out, "sandbox") {
		t.Errorf("an unknown topic: exit %d %s", code, out)
	}
	if _, code := pbc(t, dir, "logs", "--json"); code != 2 {
		t.Errorf("logs before any run: exit %d", code)
	}
	if out, code := pbc(t, dir, "run", "-v", "--json"); code != 0 {
		t.Fatalf("run: exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "logs", "--json"); code != 0 || !strings.Contains(out, "log.txt") {
		t.Errorf("logs: exit %d %s", code, out)
	}
	out, code := pbc(t, dir, "logs", "--self", "--json")
	if code != 0 || !strings.Contains(out, "status=pass") || !strings.Contains(out, "name=check") || !strings.Contains(out, "msg=start") {
		t.Errorf("logs --self: exit %d %s", code, out)
	}
	if strings.Contains(out, "canary") {
		t.Error("the log about probaci has a job's output")
	}
}

func TestProjectsComeFromTheEnvironment(t *testing.T) {
	testutil.Isolate(t)
	a := testutil.Repo(t, map[string]string{".probaci.yml": job("true")})
	b := testutil.Repo(t, map[string]string{".probaci.yml": job("false")})
	t.Setenv("PROBACI_PROJECTS", a+string(os.PathListSeparator)+b)
	if out, code := pbc(t, t.TempDir(), "run", "--json"); code != 1 || strings.Count(out, `"exit_name"`) < 3 {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := pbc(t, t.TempDir(), "run", a, "--json"); code != 0 {
		t.Errorf("a path on the command line: exit %d %s", code, out)
	}
}

func TestRunsCanBeKeptElsewhere(t *testing.T) {
	testutil.Isolate(t)
	dir, state := testutil.Repo(t, map[string]string{".probaci.yml": job("true")}), t.TempDir()
	t.Setenv("PROBACI_STATE_DIR", state)
	if out, code := pbc(t, dir, "run", "--json"); code != 0 {
		t.Fatalf("exit %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".probaci")); err == nil {
		t.Error("the project got a .probaci folder")
	}
	if got, _ := filepath.Glob(filepath.Join(state, "*", "runs", "*", "record.json")); len(got) != 1 {
		t.Errorf("records %v", got)
	}
	if out, code := pbc(t, dir, "failures", "--json"); code != 0 {
		t.Errorf("failures: exit %d %s", code, out)
	}
}
