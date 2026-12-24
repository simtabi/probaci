package config_test

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
)

func TestWhatWouldNotHappenIsRefused(t *testing.T) {
	const job = "jobs:\n  - {name: a, kind: custom, tiers: [full], run: make"
	const vms = "vms: {w: {provider: vmware, name: w, snapshot: s, os: linux}}\n"
	for name, c := range map[string]struct{ text, want string }{
		"vm without a vm":     {"version: 1\nrunner: {isolation: vm}\n" + job + "}\n", `job "a": runner.isolation is vm`},
		"vm with a vm":        {"version: 1\nrunner: {isolation: vm}\n" + vms + job + ", vm: w}\n  - {name: b, kind: secrets, tiers: [full], builtin: secret-scan}\n", ""},
		"no time for a job":   {"version: 1\n" + job + ", timeout: 0s}\n", `job "a": timeout is 0s`},
		"no time for any":     {"version: 1\nrunner: {max_timeout: 0m}\n" + job + "}\n", "runner.max_timeout is 0m"},
		"no time for a tier":  {"version: 1\ntiers: {full: {budget: 0s}}\n" + job + "}\n", "tiers.full.budget is 0s"},
		"a second document":   {"version: 1\n" + job + "}\n---\nversion: 9\njobs: nonsense\n", "second document"},
		"nothing after ---":   {"version: 1\n" + job + "}\n---\n# the end\n", ""},
		"a third document":    {"version: 1\n" + job + "}\n---\n---\nversion: 2\n", "second document"},
		"a marked start, end": {"---\nversion: 1\n" + job + "}\n...\n", ""},
	} {
		_, err := config.Parse([]byte(c.text), "x")
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheRunnersPlatformAndRegistriesAreUsed(t *testing.T) {
	c, err := config.Parse([]byte("version: 1\nrunner: {platform: linux/amd64, registry_allowlist: []}\njobs:\n  - {name: a, kind: custom, tiers: [full], run: make}\n  - {name: b, kind: custom, tiers: [full], run: make, platform: linux/arm64}\n"), "x")
	if err != nil {
		t.Fatal(err)
	}
	if a, b := c.JobPlatform(c.Jobs[0]), c.JobPlatform(c.Jobs[1]); a != "linux/amd64" || b != "linux/arm64" {
		t.Errorf("%q and %q", a, b)
	}
	if c.Runner.Registry == nil || len(c.Runner.Registry) != 0 {
		t.Errorf("an empty list became %v", c.Runner.Registry)
	}
	raw, err := config.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := config.Parse(raw, "x"); err != nil || len(again.Runner.Registry) != 0 {
		t.Errorf("written and read again: %v, %v", again, err)
	}
	c.Runner.Registry = nil
	if raw, err = config.Marshal(c); err != nil || strings.Contains(string(raw), "registry_allowlist") {
		t.Errorf("no list was written as one: %s %v", raw, err)
	}
	if p := c.JobPlatform(config.Job{Name: "lint", Image: "tools"}); p != "" {
		t.Errorf("the tools image, which is built here, as %s", p)
	}
	if c, err = config.Parse([]byte("version: 1\njobs: []\n"), "x"); err != nil || len(c.Runner.Registry) != len(config.DefaultRegistries) {
		t.Errorf("without a list: %v, %v", c, err)
	}
}
