package tui

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// charmV1Prefixes are the import paths the Charm libraries used before they
// moved to charm.land/<name>/v2. A file that imports one of them pulls the
// old line back in next to the v2 one the TUI is written against.
var charmV1Prefixes = []string{
	"github.com/charmbracelet/bubbletea",
	"github.com/charmbracelet/lipgloss",
	"github.com/charmbracelet/bubbles",
	"github.com/charmbracelet/huh",
	"github.com/charmbracelet/glamour",
}

// minGoFilesScanned fails the scan if the walk stops finding source, which
// would otherwise read as a clean tree.
const minGoFilesScanned = 100

func isCharmV1(path string) bool {
	for _, p := range charmV1Prefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's directory")
		}
		dir = parent
	}
}

// scanCharmV1 returns every "file: import" that uses a v1 Charm path under
// root, and how many Go files it read.
func scanCharmV1(t *testing.T, root string) (hits []string, files int) {
	t.Helper()
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", "node_modules", "testdata", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		files++
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if isCharmV1(p) {
				rel, _ := filepath.Rel(root, path)
				hits = append(hits, rel+": "+p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hits, files
}

func TestNoCharmV1Imports(t *testing.T) {
	// Controls first: the matcher must accept a v1 path and reject a v2 one,
	// or an empty result below proves nothing.
	if !isCharmV1("github.com/charmbracelet/lipgloss") {
		t.Fatal("positive control: a v1 lipgloss path was not recognised")
	}
	if isCharmV1("charm.land/lipgloss/v2") {
		t.Fatal("negative control: the v2 lipgloss path was reported as v1")
	}

	hits, files := scanCharmV1(t, moduleRoot(t))
	if files < minGoFilesScanned {
		t.Fatalf("read %d Go files, want at least %d: the walk is not finding the module", files, minGoFilesScanned)
	}
	if len(hits) > 0 {
		t.Fatalf("v1 Charm imports found (use charm.land/<name>/v2):\n%s", strings.Join(hits, "\n"))
	}
}
