package src_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/gitx"
)

// A page can be on this disk and never have been added: docs/agents.md was, because a
// personal ignore rule for AGENTS.md matched it.
func TestEveryPageOfTheDocumentationIsInGit(t *testing.T) {
	pages, _ := filepath.Glob("../docs/*.md")
	tools, _ := filepath.Glob("../docs/tools/*.md")
	pages = append(pages, tools...)
	if len(pages) < 20 {
		t.Fatalf("only %d pages found", len(pages))
	}
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`\]\((docs/[^)#]+)`).FindAllStringSubmatch(string(readme), -1) {
		if _, err := os.Stat("../" + m[1]); err != nil {
			t.Errorf("README links to %s: %v", m[1], err)
		}
	}
	// In a run's snapshot an ignored page is missing, which the links above show. Git
	// is asked only in the checkout itself: it ignores the folder of a snapshot.
	here, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	top, err := filepath.EvalSymlinks(gitx.Toplevel(".."))
	if real, _ := filepath.EvalSymlinks(here); err != nil || top != real {
		return
	}
	for _, p := range pages {
		if out, err := gitx.Run("..", "check-ignore", "--no-index", filepath.ToSlash(p[3:])); err == nil {
			t.Errorf("git ignores %s: %s", p, out)
		}
	}
}

// A variable that changes what probaci does is of no use to people who cannot find it.
func TestEveryVariableThatProbaciReadsIsDocumented(t *testing.T) {
	var docs strings.Builder
	for _, pattern := range []string{"../docs/*.md", "../docs/tools/*.md"} {
		pages, _ := filepath.Glob(pattern)
		for _, p := range pages {
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			docs.Write(raw)
		}
	}
	read := regexp.MustCompile(`(?i:getenv|lookupenv)\("(PROBACI_[A-Z_]+)"\)`)
	found := map[string]bool{}
	err := filepath.WalkDir("internal", func(p string, _ os.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		raw, err := os.ReadFile(p)
		for _, m := range read.FindAllStringSubmatch(string(raw), -1) {
			found[m[1]] = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) < 5 {
		t.Fatalf("only %d variables found: %v", len(found), found)
	}
	for name := range found {
		if !strings.Contains(docs.String(), name) {
			t.Errorf("%s is in no page of docs/", name)
		}
	}
}
