package src_test

import (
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
	var files []string
	for _, root := range []string{".", "../bin", "../.local-ci"} {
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
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) < 45 { // 52 when written (49 Go files, the sandbox launcher, .local-ci/)
		t.Fatalf("inspected only %d files; the walk is not reaching the tree", len(files))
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
