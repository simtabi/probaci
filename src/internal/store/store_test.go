package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/simtabi/local-ci/src/internal/store"
)

func TestRunIDsAndDirsAreUnique(t *testing.T) {
	s := store.New(t.TempDir())
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		id := store.NewRunID()
		if seen[id] {
			t.Fatal("duplicate run id")
		}
		seen[id] = true
	}
	id := store.NewRunID()
	if _, err := s.Create(id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(id); err == nil {
		t.Fatal("two runs must never share a directory")
	}
}

func TestLockIsExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache", ".lock")
	ctx := context.Background()
	var inside, max atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := store.AcquireFile(ctx, path, 5*time.Second)
			if err != nil {
				t.Error(err)
				return
			}
			if n := inside.Add(1); n > max.Load() {
				max.Store(n)
			}
			time.Sleep(10 * time.Millisecond)
			inside.Add(-1)
			l.Release()
		}()
	}
	wg.Wait()
	if max.Load() != 1 {
		t.Fatalf("%d holders at once", max.Load())
	}
	held, err := store.AcquireFile(ctx, path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if _, err := store.AcquireFile(ctx, path, 50*time.Millisecond); err == nil {
		t.Fatal("a held lock must time out")
	}
	cctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := store.AcquireFile(cctx, path, time.Minute); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("waiting must end with the context: %v", err)
	}
}

// A file left by a run that was killed, in this version or an earlier one, does
// not hold anything up.
func TestALeftoverLockFileIsNotALock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".lock")
	if err := os.WriteFile(path, []byte("1 2026-01-01T00:00:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := store.AcquireFile(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
}

func TestAJobNameCannotLeaveItsFolder(t *testing.T) {
	for _, name := range []string{"..", ".", "a/../..", `a\..`, "", "..."} {
		s := store.Slug(name)
		if s == "" || strings.ContainsAny(s, `/\`) || strings.Trim(s, ".") == "" {
			t.Errorf("%q became %q", name, s)
		}
	}
}

func TestARunIsLiveUntilItHasARecord(t *testing.T) {
	s := store.New(t.TempDir())
	id := store.NewRunID()
	d, err := s.Create(id)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Live(id) {
		t.Error("this process is running it")
	}
	if err := store.WriteJSON(filepath.Join(d, "record.json"), map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if s.Live(id) || s.Live("none") {
		t.Error("a finished or missing run is not live")
	}
}
