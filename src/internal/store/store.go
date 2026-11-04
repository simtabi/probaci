// Package store owns run directories, run records and locks.
//
// Layout, under <project>/.local-ci/ (gitignored by `init`):
//
//	runs/<run-id>/record.json      the run record
//	runs/<run-id>/report.json      the compact agent report
//	runs/<run-id>/jobs/<job>/      per-job log, reports and $LOCAL_CI_OUT
//	runs/<run-id>/work/            the snapshot the run executed against
//	last -> runs/<run-id>          written atomically when a run finishes
//	locks/                         advisory locks for shared caches
//
// Each git worktree has its own project directory, so two agents in two worktrees
// never share state. Within one worktree every run gets a fresh ID and directory,
// so concurrent runs never share an output directory either.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Dir is the state directory name inside a project.
const Dir = ".local-ci"

// Store is one project's state.
type Store struct {
	Root string // project root
}

// New returns the store for project root.
func New(root string) *Store { return &Store{Root: root} }

func (s *Store) base() string { return filepath.Join(s.Root, Dir) }

// NewRunID returns a sortable, unique ID: UTC timestamp plus 6 random hex chars.
func NewRunID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b)
}

// RunDir is the directory for id.
func (s *Store) RunDir(id string) string { return filepath.Join(s.base(), "runs", id) }

// Create makes a new run directory and fails if it exists, so two runs can never
// share one.
func (s *Store) Create(id string) (string, error) {
	d := s.RunDir(id)
	if err := os.MkdirAll(filepath.Dir(d), 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(d, 0o755); err != nil {
		return "", fmt.Errorf("run directory %s: %w", d, err)
	}
	return d, nil
}

// WriteJSON writes v atomically (temp file + rename).
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(b, '\n'))
}

// WriteFileAtomic writes data via a temp file in the same directory.
func WriteFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ReadJSON decodes path into v.
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// SetLast records id as the most recent finished run. The pointer is a small file
// rather than a symlink so it works on Windows without developer mode.
func (s *Store) SetLast(id string) error {
	return WriteFileAtomic(filepath.Join(s.base(), "last"), []byte(id+"\n"))
}

// Last returns the most recent finished run ID.
func (s *Store) Last() (string, error) {
	b, err := os.ReadFile(filepath.Join(s.base(), "last"))
	if err != nil {
		return "", errors.New("no previous run in this worktree (run `local-ci run` first)")
	}
	return strings.TrimSpace(string(b)), nil
}

// SetLastPassing records the last passing run per tier and branch; guardrails
// compare test counts against it.
func (s *Store) SetLastPassing(tier, branch, id string) error {
	return WriteFileAtomic(filepath.Join(s.base(), "passing", sanitize(branch)+"."+tier), []byte(id+"\n"))
}

// LastPassing returns the last passing run ID for tier on branch.
func (s *Store) LastPassing(tier, branch string) string {
	b, err := os.ReadFile(filepath.Join(s.base(), "passing", sanitize(branch)+"."+tier))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Runs lists run IDs, oldest first.
func (s *Store) Runs() []string {
	entries, _ := os.ReadDir(filepath.Join(s.base(), "runs"))
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == ' ' {
			return '_'
		}
		return r
	}, s)
}

// Slug makes a job name safe as a directory name.
func Slug(name string) string { return sanitize(name) }

// Lock is an exclusive advisory lock implemented with O_EXCL lock files, which
// behave the same on every OS and every filesystem local-ci supports. A lock older
// than its stale age is presumed abandoned by a killed process and is broken.
type Lock struct{ path string }

// Acquire waits up to wait for the named lock.
func (s *Store) Acquire(name string, wait, stale time.Duration) (*Lock, error) {
	dir := filepath.Join(s.base(), "locks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return AcquireFile(filepath.Join(dir, sanitize(name)+".lock"), wait, stale)
}

// AcquireFile locks an explicit path.
func AcquireFile(path string, wait, stale time.Duration) (*Lock, error) {
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%d %s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
			f.Close()
			return &Lock{path: path}, nil
		}
		if fi, serr := os.Stat(path); serr == nil && stale > 0 && time.Since(fi.ModTime()) > stale {
			os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("lock %s is held by another run", filepath.Base(path))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Release drops the lock.
func (l *Lock) Release() {
	if l != nil {
		os.Remove(l.path)
	}
}
