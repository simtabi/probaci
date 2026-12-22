package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Lock is an exclusive lock the operating system holds for this process, so a
// killed run never leaves one behind. The file stays when the lock is dropped:
// removing it would let a waiter lock a file nobody else can see.
type Lock struct{ f *os.File }

var errHeld = errors.New("held")

// AcquireFile waits up to wait, or until ctx ends, for the lock at path.
func AcquireFile(ctx context.Context, path string, wait time.Duration) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		f, err := openLocked(path)
		if err == nil {
			return &Lock{f: f}, nil
		}
		if !errors.Is(err, errHeld) {
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("lock %s is held by another run", filepath.Base(path))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Release drops the lock.
func (l *Lock) Release() {
	if l != nil {
		_ = l.f.Close()
	}
}
