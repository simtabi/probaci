package store_test

import (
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

func TestLockIsExclusiveAndBreaksWhenStale(t *testing.T) {
	s := store.New(t.TempDir())
	var inside, max atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := s.Acquire("cache", 5*time.Second, time.Hour)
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
	if _, err := s.Acquire("held", 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire("held", 50*time.Millisecond, 0); err == nil {
		t.Fatal("a held lock must time out")
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := s.Acquire("held", 50*time.Millisecond, 10*time.Millisecond); err != nil {
		t.Fatal("a stale lock must be broken:", err)
	}
}
