package guard_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/guard"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// A step or a schedule of a workflow is a list item with a slash or a star in it, and
// excludes nothing. What does exclude something is still reported there.
func TestTheStepsOfAWorkflowAreNoExclusions(t *testing.T) {
	testutil.Isolate(t)
	const jobs = "version: 1\njobs:\n  - {name: t, kind: test, tiers: [pre-push], run: go test ./...}\n"
	dir := testutil.Repo(t, map[string]string{config.FileName: jobs, "a.go": "package a\n"})
	steps := `on:
  schedule:
    - cron: '30 6 * * 1'
jobs:
  a:
    steps:
      - uses: actions/checkout@v7
      - run: go build ./...
      - name: Look at a/b
`
	for name, c := range map[string]struct {
		file, text string
		want       int
	}{
		"steps and a schedule":     {".github/workflows/a.yml", steps, 0},
		"ignored paths":            {".github/workflows/a.yml", steps + "x:\n  paths-ignore:\n    - 'src/**'\n", 2},
		"a step that leaves some":  {".github/workflows/a.yml", steps + "      - run: lint --exclude src/a\n", 1},
		"another kind of item":     {".github/workflows/a.yml", steps + "      - src/legacy/**\n", 1},
		"a linter's configuration": {".golangci.yml", "x:\n  - run: a/b\n  - uses: a/b\n", 2},
	} {
		p := filepath.Join(dir, c.file)
		testutil.Write(t, dir, map[string]string{c.file: c.text})
		res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, v := range rules(res.Violations)[guard.RuleIgnoreWidened] {
			got = append(got, v.Message)
		}
		if len(got) != c.want {
			t.Errorf("%s: %d reported, want %d:\n%s", name, len(got), c.want, strings.Join(got, "\n"))
		}
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
}
