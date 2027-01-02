package src_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The program was called local-ci until 2026-12-23. These files may still say so, this
// many times at most, for the reason given.
var oldNameAllowed = map[string]struct {
	most int
	why  string
}{
	"CHANGELOG.md":                  {2, "the entry about the rename"},
	"src/govulncheck_pin_test.go":   {1, "a test keeps its name, or the guardrails report it as removed"},
	"src/internal/config/config.go": {5, "the old file name, and what to do on finding it"},
	"src/internal/config/images.go": {1, "a tools image of that name was once configured"},
	"src/old_name_test.go":          {6, "this list"},
}

func TestTheOldNameIsGone(t *testing.T) {
	t.Parallel()
	old := regexp.MustCompile(`(?i)local[-_]?ci`)
	// Not part of the source, or left out of the copy a run tests.
	skip := map[string]bool{".git": true, "build": true, "vendor": true, ".cache": true, ".claude": true, ".agent": true, ".probaci": true, ".idea": true, ".vscode": true, ".playwright-mcp": true, "__pycache__": true}
	read, seen := 0, map[string]bool{}
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("..", p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() && skip[d.Name()] && d.Name() != "." {
			return filepath.SkipDir
		}
		if old.MatchString(rel) {
			t.Errorf("%s has the old name in its path", rel)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		read++
		if bytes.IndexByte(b, 0) >= 0 {
			return nil // an image or a font
		}
		n := len(old.FindAll(b, -1))
		if n > 0 {
			seen[rel] = true
		}
		if n > oldNameAllowed[rel].most {
			t.Errorf("%s has the old name %d times; %d allowed", rel, n, oldNameAllowed[rel].most)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if read < 400 {
		t.Fatalf("read only %d files; the search is broken", read)
	}
	for f := range oldNameAllowed {
		if !seen[f] {
			t.Errorf("%s no longer has the old name; take it off the list", f)
		}
	}
}
