package runner_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// runWithRules runs two jobs of one image under runner settings, against a stand-in
// runtime, and returns the record and the images whose containers were started.
func runWithRules(t *testing.T, rules, image string) (*report.Record, []string) {
	t.Helper()
	testutil.Isolate(t)
	job := ", kind: test, tiers: [pre-commit], image: '" + image + "', run: 'true'}\n"
	dir := testutil.Repo(t, map[string]string{
		config.FileName: "version: 1\nproject: demo\nrunner: {" + rules + "}\njobs:\n  - {name: a" + job + "  - {name: b" + job,
		".gitignore":    ignored,
	})
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	var started []string
	fake := func(_ context.Context, _ io.Writer, _ string, args ...string) (int, error) {
		if args[0] == "run" {
			for _, a := range args {
				if strings.Contains(a, "golang@") || strings.Contains(a, "golang:") {
					started = append(started, a)
				}
			}
			if !slices.Contains(args, "77") {
				t.Errorf("the process limit is not 77: %v", args)
			}
		}
		return 0, nil
	}
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}, Executor: runner.Container{Bin: "docker", Run: fake}})
	if err != nil {
		t.Fatal(err)
	}
	return res.Record, started
}

func TestAnImageStartsOnlyWhenItsSignerIsRight(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the stand-in cosign is a shell script
	}
	const pinned = "golang@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const rules = "parallel: 1, pids: 77, registry_mirror: mirror.example, image_signer: {identity: ci@example.test, issuer: 'https://issuer.example'}"
	for name, c := range map[string]struct {
		image, cosign, wrong string
		calls                int
	}{
		"signed":     {pinned, "exit 0", "", 1},
		"not signed": {pinned, "echo no matching signatures >&2; exit 1", "not signed by ci@example.test: no matching signatures", 1},
		"no digest":  {"golang:1", "exit 0", "has no digest", 0},
		"no cosign":  {pinned, "", "needs cosign", 0},
	} {
		t.Run(name, func(t *testing.T) {
			bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls")
			if c.cosign != "" {
				if err := os.WriteFile(filepath.Join(bin, "cosign"), []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"+c.cosign+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+":/usr/bin:/bin")
			rec, started := runWithRules(t, rules, c.image)
			a, b := job(rec, "a"), job(rec, "b")
			if c.wrong == "" {
				if a.Status != report.StatusPass || b.Status != report.StatusPass || len(started) != 2 || started[0] != "mirror.example/"+pinned {
					t.Errorf("a %+v, b %+v, started %v", a, b, started)
				}
			} else if a.Status != report.StatusError || b.Status != report.StatusError || !strings.Contains(a.Reason, c.wrong) || len(started) != 0 {
				t.Errorf("a %+v, started %v", a, started)
			}
			calls, _ := os.ReadFile(log)
			if n := strings.Count(string(calls), "\n"); n != c.calls {
				t.Errorf("cosign ran %d times, want %d", n, c.calls)
			}
			if want := "verify --certificate-identity ci@example.test --certificate-oidc-issuer https://issuer.example mirror.example/" + pinned; c.calls > 0 && !strings.Contains(string(calls), want) {
				t.Errorf("cosign was asked %s", calls)
			}
		})
	}
}

func TestAnImageAllowedWithoutADigestNeedsNoSignature(t *testing.T) {
	const rules = "parallel: 1, pids: 77, unpinned_images: refuse, allow_unpinned: [golang], image_signer: {identity: ci@example.test, issuer: 'https://issuer.example'}"
	t.Setenv("PATH", t.TempDir()+":/usr/bin:/bin") // no cosign: nothing may ask for it
	rec, started := runWithRules(t, rules, "golang:1")
	if a := job(rec, "a"); a.Status != report.StatusPass || len(started) != 2 {
		t.Errorf("a %+v, started %v", a, started)
	}
}
