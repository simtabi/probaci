package src_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/simtabi/local-ci/src/internal/gitx"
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
