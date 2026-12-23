package config

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryExtraIsAValidJob(t *testing.T) {
	names := Extras()
	if len(names) != 3 {
		t.Fatalf("extras %v", names)
	}
	for _, name := range names {
		c, err := Parse([]byte("version: 1\njobs:\n  - {name: a, kind: test, tiers: [full], run: 'true'}\n"), "x")
		if err != nil {
			t.Fatal(err)
		}
		for range 2 { // the second time adds nothing
			if !c.AddExtra(name) || len(c.Jobs) != 2 {
				t.Fatalf("%s: %d jobs", name, len(c.Jobs))
			}
		}
		j := c.Jobs[1]
		if !strings.Contains(c.Images[j.Image], "@sha256:") && j.Image != "tools" {
			t.Errorf("%s runs in %q, which is not pinned", name, c.Images[j.Image])
		}
		raw, err := Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		back, err := Parse(raw, "x")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if h := extras[name].host; h != "" && (!slices.Contains(back.Runner.Registry, h) || !slices.Contains(back.Runner.Registry, "pypi.org")) {
			t.Errorf("%s cannot reach %s, or lost the registries: %v", name, h, back.Runner.Registry)
		}
	}
	if (&Config{}).AddExtra("nothing") {
		t.Error("an extra that does not exist")
	}
}
