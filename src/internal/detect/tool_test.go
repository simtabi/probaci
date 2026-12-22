package detect_test

import (
	"os"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// The runner looks for a job's tool on PATH before it starts. A tool installed
// inside the project (node_modules, vendor/bin, a virtualenv) is never there, so
// the tool must be the program the command itself starts.
func TestToolIsTheProgramTheCommandStarts(t *testing.T) {
	list, err := os.ReadDir(testutil.Fixtures(t))
	if err != nil {
		t.Fatal(err)
	}
	seen, local := 0, 0
	for _, f := range list {
		res, err := detect.Run(testutil.Fixture(t, f.Name()), detect.Options{})
		if err != nil {
			t.Fatalf("%s: %v", f.Name(), err)
		}
		for _, p := range res.Packages {
			for _, c := range p.Checks {
				w := strings.Fields(c.Run)
				if len(w) == 0 {
					continue
				}
				if strings.HasPrefix(w[0], "vendor/") || w[0] == "npx" || w[0] == "uv" || w[0] == "poetry" {
					local++
				}
				if c.Tool == "" {
					continue
				}
				seen++
				subcommand := w[0] == "cargo" && c.Tool == "cargo-"+w[1]
				if c.Tool != w[0] && !subcommand {
					t.Errorf("%s: %q wants %s on PATH", f.Name(), c.Run, c.Tool)
				}
			}
		}
	}
	if seen < 10 || local < 4 {
		t.Fatalf("too little inspected: %d tools, %d project-local commands", seen, local)
	}
}
