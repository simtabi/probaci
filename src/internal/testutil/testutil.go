// Package testutil holds helpers shared by tests: temporary git repositories,
// fixture copies and file writers.
package testutil

import (
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Fixtures is the absolute path of src/testdata/fixtures.
func Fixtures(t testing.TB) string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "fixtures")
}

// Fixture returns one fixture's path, failing the test if it is missing.
func Fixture(t testing.TB, name string) string {
	p := filepath.Join(Fixtures(t), name)
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return p
}

// CopyFixture copies a fixture into a temp dir so a test may modify it.
func CopyFixture(t testing.TB, name string) string {
	src := Fixture(t, name)
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, _ := d.Info()
		return os.WriteFile(target, b, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// Write creates files (path -> content) under root.
func Write(t testing.TB, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Git runs git in dir with a fixed test identity and no user or system config.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test Human", "-c", "user.email=human@example.com", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// GitAs commits as a specific identity.
func GitAs(t testing.TB, dir, name, email string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email, "GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+email)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// Repo makes a git repo with files committed on main.
func Repo(t testing.TB, files map[string]string) string {
	dir := t.TempDir()
	Git(t, dir, "init", "-q", "-b", "main")
	Write(t, dir, files)
	Git(t, dir, "add", "-A")
	Git(t, dir, "commit", "-q", "-m", "base")
	return dir
}

// Hex is n random bytes as text, for a credential that no file may hold.
func Hex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// Isolate points HOME, config and cache dirs at temp dirs so tests never touch
// the developer's real signing key or caches.
func Isolate(t testing.TB) {
	for name, value := range isolation(t.TempDir()) {
		t.Setenv(name, value)
	}
}

// Isolated is Isolate for a whole package, whose tests can then run side by side.
func Isolated(m *testing.M) int {
	dir, err := os.MkdirTemp("", "probaci-test")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	for name, value := range isolation(dir) {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	return m.Run()
}

func isolation(dir string) map[string]string {
	return map[string]string{
		"PROBACI_CONFIG_DIR": filepath.Join(dir, "config"), "PROBACI_CACHE_DIR": filepath.Join(dir, "cache"), "PROBACI_LOG_DIR": filepath.Join(dir, "logs"),
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_AUTHOR_NAME": "Test Human", "GIT_AUTHOR_EMAIL": "human@example.com",
		"GIT_COMMITTER_NAME": "Test Human", "GIT_COMMITTER_EMAIL": "human@example.com",
	}
}

// RequireListen skips a test that needs a local TCP listener when the
// environment forbids binding (some sandboxes do), instead of panicking.
func RequireListen(t testing.TB) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("local port binding not permitted here: %v", err)
	}
	ln.Close()
}
