package report_test

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/simtabi/local-ci/src/internal/report"
)

// Records signed with different keys would refuse each other at status post.
func TestParallelFirstRunsShareOneKey(t *testing.T) {
	dir := t.TempDir()
	keys := make([]ed25519.PrivateKey, 16)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Go(func() {
			var err error
			if keys[i], err = report.SigningKey(dir); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, k := range keys {
		if !bytes.Equal(k, keys[0]) {
			t.Fatal("two runs made different keys")
		}
	}
	if l, _ := os.ReadDir(dir); len(l) != 1 {
		t.Errorf("left behind: %v", l)
	}
}

func TestACorruptKeyIsReportedAndKept(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "signing.key")
	if err := os.WriteFile(p, []byte("nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := report.SigningKey(dir); err == nil {
		t.Error("a corrupt key was accepted")
	}
	if b, _ := os.ReadFile(p); string(b) != "nope\n" {
		t.Error("the file was overwritten")
	}
}
