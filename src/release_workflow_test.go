package src_test

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A Go release must never start by itself: release.yml may only be dispatched
// by hand, and must refuse to run without the release-go confirmation.
func TestReleaseRunsOnlyOnAConfirmedDispatch(t *testing.T) {
	raw, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		On map[string]struct {
			Inputs map[string]any `yaml:"inputs"`
		} `yaml:"on"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	if len(wf.On) != 1 {
		t.Fatalf("release.yml must have exactly one trigger, workflow_dispatch; has %d", len(wf.On))
	}
	d, ok := wf.On["workflow_dispatch"]
	if !ok || d.Inputs["confirm"] == nil {
		t.Fatal("release.yml must be workflow_dispatch with a confirm input")
	}
	if !strings.Contains(string(raw), `"${CONFIRM}" != "release-go"`) || !strings.Contains(string(raw), "refs/tags/v[0-9]*") {
		t.Fatal("release.yml must refuse without confirm=release-go on a v* tag")
	}
}

// CI triggers on pull_request, dispatch and a weekly schedule; never a branch push.
func TestCIHasNoPushTrigger(t *testing.T) {
	raw, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		On map[string]any `yaml:"on"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	if _, ok := wf.On["push"]; ok {
		t.Fatal("ci.yml must not trigger on push")
	}
	for _, k := range []string{"pull_request", "workflow_dispatch", "schedule"} {
		if _, ok := wf.On[k]; !ok {
			t.Fatalf("ci.yml lacks %s", k)
		}
	}
}
