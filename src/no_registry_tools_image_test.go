package src_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tools image is built on this machine and never pulled (owner,
// 2026-11-13), so nothing local-ci runs or generates may name the old
// registry image: not the Go code (outside the one deprecated constant that
// maps it to the local image), not bin/, not the Dockerfile init wrote here.
func TestNothingPullsTheRegistryToolsImage(t *testing.T) {
	const registry = "ghcr.io/simtabi/local-ci"
	// `.local-ci/` is optional, and only here. local-ci stages every job in a
	// snapshot of the tree (internal/runner/snapshot.go) that deliberately skips
	// .git, .local-ci, vendor, build and friends, so when this suite is run BY
	// local-ci -- which is how CI runs it -- the job's working directory has no
	// ../.local-ci at all and walking it failed the whole test with
	// "lstat ../.local-ci: no such file or directory". Under a plain `go test`
	// the directory is there and its Dockerfile is inspected as before. The
	// required roots stay required, and each one must contribute files, so an
	// absent directory cannot quietly shrink what this test looks at.
	type root struct {
		path     string
		optional bool
	}
	var files []string
	seen := map[string]int{}
	for _, r := range []root{{path: "."}, {path: "../bin"}, {path: "../.local-ci", optional: true}} {
		root := r.path
		if _, err := os.Stat(root); err != nil {
			if r.optional && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			t.Fatalf("%s must be inspected by this test: %v", root, err)
		}
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if p != root && (d.Name() == "testdata" || d.Name() == "runs" || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if root == "." && (!strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go")) {
				return nil
			}
			files = append(files, p)
			seen[root]++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if seen[root] == 0 {
			t.Errorf("%s exists but contributed no files; the walk is not reaching it", root)
		}
	}
	// 52 when written (49 Go files, the sandbox launcher, .local-ci/). The floor
	// counts the required roots only, so it holds whether or not .local-ci/ was
	// part of this run.
	if len(files) < 45 {
		t.Fatalf("inspected only %d files across %d root(s); the walk is not reaching the tree", len(files), len(seen))
	}
	allowed := filepath.Join("internal", "config", "images.go")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if !strings.Contains(line, registry) {
				continue
			}
			if f == allowed && strings.HasPrefix(line, "const LegacyToolsImage = ") {
				continue
			}
			t.Errorf("%s:%d names %s; the tools image is localhost/local-ci:tools, built locally", f, i+1, registry)
		}
	}
}
