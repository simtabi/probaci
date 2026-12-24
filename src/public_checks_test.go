package src_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Every workflow besides CI and the release waits for the repository to be public, and
// only Scorecard may start on a push to a branch.
func TestPublicChecksWaitForAPublicRepository(t *testing.T) {
	files, _ := filepath.Glob("../.github/workflows/*.y*ml")
	seen := 0
	for _, f := range files {
		name := filepath.Base(f)
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var wf struct {
			On   map[string]any `yaml:"on"`
			Jobs map[string]struct {
				If      string `yaml:"if"`
				Uses    string `yaml:"uses"`
				Timeout int    `yaml:"timeout-minutes"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(raw, &wf); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if push, _ := wf.On["push"].(map[string]any); push["branches"] != nil && name != "scorecard.yml" {
			t.Errorf("%s starts on a push to a branch", name)
		}
		for id, j := range wf.Jobs {
			if j.Uses == "" && j.Timeout == 0 {
				t.Errorf("%s: %s has no timeout", name, id)
			}
			if name == "ci.yml" || name == "release.yml" {
				continue
			}
			seen++
			if !strings.HasPrefix(j.If, "vars.PUBLIC_CHECKS == 'true'") {
				t.Errorf("%s: %s runs in a private repository: if %q", name, id, j.If)
			}
		}
	}
	if seen < 3 {
		t.Fatalf("only %d jobs checked", seen)
	}
}
