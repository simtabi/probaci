package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheLogKeepsFourteenDaysAndNothingOfOthers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"2026-12-01.log", "2026-12-10.log", "mine.log", "2026-01-01.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f := Open(dir, false, now)
	Log().Info("hello", "job", "x")
	Log().Debug("quiet")
	f.Close()
	for name, want := range map[string]bool{"2026-12-01.log": false, "2026-12-10.log": true, "mine.log": true, "2026-01-01.txt": true, "2026-12-23.log": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: kept %v, want %v", name, err == nil, want)
		}
	}
	text, _ := os.ReadFile(filepath.Join(dir, "2026-12-23.log"))
	if !strings.Contains(string(text), "hello") || strings.Contains(string(text), "quiet") {
		t.Errorf("log %q", text)
	}
	f = Open(dir, true, now)
	Log().Debug("loud")
	f.Close()
	if text, _ = os.ReadFile(filepath.Join(dir, "2026-12-23.log")); !strings.Contains(string(text), "loud") {
		t.Errorf("verbose log %q", text)
	}
	if fi, err := os.Stat(filepath.Join(dir, "2026-12-23.log")); err != nil || fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others can read it: %v %v", fi, err)
	}
}
