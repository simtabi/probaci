// Package diag is local-ci's log about itself: which command ran, which jobs it
// started and how they ended. It holds no output of a job and no value of a flag.
// One file a day, readable by its owner only, is kept for 14 days.
package diag

import (
	"cmp"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Keep is how long a day's log is kept.
const Keep = 14 * 24 * time.Hour

const layout = "2006-01-02"

var current atomic.Pointer[slog.Logger]

// Log is the logger, which drops everything until Open.
func Log() *slog.Logger {
	if l := current.Load(); l != nil {
		return l
	}
	return slog.New(slog.DiscardHandler)
}

// Dir is where the logs are: $LOCAL_CI_LOG_DIR, else this user's state folder.
func Dir() string {
	if d := os.Getenv("LOCAL_CI_LOG_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LocalAppData"); d != "" {
			return filepath.Join(d, "local-ci", "logs")
		}
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(cmp.Or(os.Getenv("XDG_STATE_HOME"), filepath.Join(home, ".local", "state")), "local-ci", "logs")
}

// Open starts the log for now's day and removes those older than Keep. No log is no
// reason to refuse a run, so a folder that cannot be written leaves it off.
func Open(dir string, verbose bool, now time.Time) io.Closer {
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	if dir == "" || os.MkdirAll(dir, 0o700) != nil {
		return io.NopCloser(nil)
	}
	for _, f := range Files(dir) {
		if day, ok := dayOf(f); ok && now.Sub(day) > Keep+24*time.Hour {
			_ = os.Remove(f)
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, now.Format(layout)+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return io.NopCloser(nil)
	}
	current.Store(slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: level})).With("pid", os.Getpid()))
	return f
}

func dayOf(file string) (time.Time, bool) {
	day, err := time.Parse(layout, strings.TrimSuffix(filepath.Base(file), ".log"))
	return day, err == nil
}

// Files lists the logs in dir, oldest first. Other files in it are not ours.
func Files(dir string) []string {
	all, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	var out []string
	for _, f := range all {
		if _, ok := dayOf(f); ok {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}
