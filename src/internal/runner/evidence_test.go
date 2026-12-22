package runner_test

import (
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

const scanCfg = "version: 1\nproject: demo\nrunner: {isolation: host}\njobs:\n  - {name: scan, kind: secrets, tiers: [pre-commit], builtin: secret-scan}\n  - {name: look, kind: lint, tiers: [pre-commit], run: 'cat a.txt'}\n"

// awsShaped is a key of the right shape, new on every run.
func awsShaped(t *testing.T) string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("AKIA%s", base32.StdEncoding.EncodeToString(b))
}

// `local-ci init` ignores .local-ci/runs/, where the snapshot lives. The scan
// must still read the snapshot, and say how much of it.
func TestSecretScanReadsAnIgnoredSnapshot(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("PATH", "/usr/bin:/bin") // no gitleaks: only the builtin scanner
	dir := testutil.Repo(t, map[string]string{config.FileName: scanCfg, ".gitignore": ".local-ci/runs/\n", "a.txt": "a\n", "clé.txt": "key = " + awsShaped(t) + "\n"})
	for _, changedOnly := range []bool{false, true} {
		if changedOnly {
			testutil.Write(t, dir, map[string]string{"clé.txt": "key = " + awsShaped(t) + " \n"})
		}
		res := run(t, dir, "pre-commit", func(r *plan.Request) { r.ChangedOnly = changedOnly })
		j := job(res.Record, "scan")
		log, _ := os.ReadFile(j.LogPath)
		if j.Status != report.StatusFail || len(j.Failures) != 1 || j.Failures[0].File != "clé.txt" {
			t.Errorf("changed only %v: %s %+v\n%s", changedOnly, j.Status, j.Failures, log)
		}
		if regexp.MustCompile(`scanner: 0 files`).Match(log) {
			t.Errorf("changed only %v: nothing was scanned\n%s", changedOnly, log)
		}
	}
}

// An edit can land between the first git status and the copy. The record must
// not say clean for content that is in no commit.
func TestRecordIsDirtyWhenTheTreeChangesDuringTheSnapshot(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{config.FileName: scanCfg, ".gitignore": ".local-ci/runs/\n", "a.txt": "a\n"})
	if res := run(t, dir, "pre-commit", nil); res.Record.Dirty {
		t.Fatal("a committed tree must read as clean")
	}
	// A git that edits a.txt as soon as the first `git status` has answered.
	bin, real := t.TempDir(), gitPath(t)
	script := fmt.Sprintf("#!/bin/sh\n%q \"$@\"\ncode=$?\ncase \" $* \" in *' status '*) echo edited > %q;; esac\nexit $code\n", real, filepath.Join(dir, "a.txt"))
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	res := run(t, dir, "pre-commit", nil)
	log, _ := os.ReadFile(job(res.Record, "look").LogPath)
	if string(log) != "edited\n" {
		t.Fatalf("the fixture did not race the copy: %q", log)
	}
	if !res.Record.Dirty {
		t.Error("the record says clean, but the job saw an uncommitted edit")
	}
}
