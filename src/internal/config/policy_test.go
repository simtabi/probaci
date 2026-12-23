package config_test

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
)

const digest = "@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func policyConfig(runner, image, service string) string {
	return "version: 1\nproject: demo\nrunner: {" + runner + "}\nservices:\n  db: {image: '" + service + "'}\njobs:\n  - {name: t, kind: test, tiers: [full], run: 'true', image: '" + image + "', services: [db]}\n"
}

func TestAnUnpinnedImageIsRefusedWhenThePolicySaysSo(t *testing.T) {
	const refuse = "unpinned_images: refuse"
	for name, c := range map[string]struct{ runner, image, service, wrong string }{
		"warn is the default":      {"parallel: 1", "alpine:3", "postgres:17", ""},
		"job image":                {refuse, "alpine:3", "postgres" + digest, "image alpine:3 is not pinned"},
		"service image":            {refuse, "alpine:3" + digest, "postgres:17", "service db, postgres:17, is not pinned"},
		"both pinned":              {refuse, "alpine" + digest, "postgres:17" + digest, ""},
		"allowed by name and tag":  {refuse + ", allow_unpinned: ['alpine:3']", "alpine:3", "postgres" + digest, ""},
		"allowed by name":          {refuse + ", allow_unpinned: [host.example:5000/alpine]", "host.example:5000/alpine:3", "postgres" + digest, ""},
		"another tag is not":       {refuse + ", allow_unpinned: ['alpine:3']", "alpine:4", "postgres" + digest, "alpine:4 is not pinned"},
		"a longer name is not":     {refuse + ", allow_unpinned: [alpine]", "alpine-evil:3", "postgres" + digest, "alpine-evil:3 is not pinned"},
		"allowed by its folder":    {refuse + ", allow_unpinned: [ghcr.io/acme/]", "ghcr.io/acme/tool:3", "postgres" + digest, ""},
		"a longer folder is not":   {refuse + ", allow_unpinned: [ghcr.io/acme]", "ghcr.io/acme-evil/tool:3", "postgres" + digest, "is not pinned"},
		"the local tools image is": {refuse, config.ToolsImage, "postgres" + digest, ""},
	} {
		_, err := config.Parse([]byte(policyConfig(c.runner, c.image, c.service)), "x")
		if c.wrong == "" && err != nil || c.wrong != "" && (err == nil || !strings.Contains(err.Error(), c.wrong)) {
			t.Errorf("%s: want %q, got %v", name, c.wrong, err)
		}
	}
}

func TestOnlyDockerHubsImagesComeFromTheMirror(t *testing.T) {
	c := &config.Config{Runner: config.Runner{Mirror: "mirror.example/hub"}}
	for ref, want := range map[string]string{
		"golang:1" + digest:        "mirror.example/hub/golang:1" + digest,
		"library/golang":           "mirror.example/hub/library/golang",
		"ghcr.io/a/b:1":            "ghcr.io/a/b:1",
		"registry:5000/a":          "registry:5000/a",
		"localhost/local-ci:tools": "localhost/local-ci:tools",
	} {
		if got := c.Mirrored(ref); got != want {
			t.Errorf("%s: got %s, want %s", ref, got, want)
		}
	}
	if got := (&config.Config{}).Mirrored("golang"); got != "golang" {
		t.Errorf("no mirror, yet %s", got)
	}
}

func TestRunnerLimitsAreChecked(t *testing.T) {
	for runner, ok := range map[string]bool{
		"pids: 512": true, "pids: 1": false, "registry_mirror: mirror.example/hub": true, "registry_mirror: 'https://mirror.example'": false, "registry_mirror: '--rm'": false,
		"unpinned_images: ignore": false, "image_signer: {identity: a}": false, "image_signer: {identity: a, issuer: b}": true,
	} {
		if _, err := config.Parse([]byte(policyConfig(runner, "alpine", "postgres")), "x"); (err == nil) != ok {
			t.Errorf("%s: %v", runner, err)
		}
	}
	c, err := config.Parse([]byte(policyConfig("parallel: 1", "alpine", "postgres")), "x")
	if err != nil || c.Runner.PIDs != 1024 {
		t.Errorf("the default is 1024 processes: %v", err)
	}
}
