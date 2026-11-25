package config_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
)

// The tools image's per-ecosystem stages (image/Dockerfile) and the job
// defaults (DefaultImages) must name the same pinned image: Dependabot updates
// the Dockerfile only, so without this test the two drift apart, as they did
// when Dependabot #3 moved node, python and php there alone.
func TestToolsImageStagesMatchTheJobDefaults(t *testing.T) {
	b, err := os.ReadFile("../../../image/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	stage := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^FROM (\S+@sha256:[0-9a-f]{64}) AS (\w+)$`).FindAllStringSubmatch(string(b), -1) {
		stage[m[2]] = m[1]
	}
	pairs := map[string]string{"go": "golang", "node": "node", "python": "python", "php": "php"}
	if len(stage) < len(pairs) {
		t.Fatalf("found %d pinned stages in image/Dockerfile, want at least %d: %v", len(stage), len(pairs), stage)
	}
	for st, key := range pairs {
		if stage[st] == "" {
			t.Errorf("image/Dockerfile has no pinned %q stage", st)
			continue
		}
		if stage[st] != config.DefaultImages[key] {
			t.Errorf("stage %q is %s but DefaultImages[%q] is %s", st, stage[st], key, config.DefaultImages[key])
		}
	}
}

// .local-ci/Dockerfile (this repository's own job image) is not watched by
// Dependabot, so its Go pin must equal the default too.
func TestOwnJobImagePinsTheDefaultGoImage(t *testing.T) {
	b, err := os.ReadFile("../../../.local-ci/Dockerfile")
	if os.IsNotExist(err) {
		// local-ci's own snapshot leaves .local-ci/ out (runner/snapshot.go), so
		// under `local-ci run` this checks nothing; `make ci` and `go test` run it.
		t.Skip(".local-ci/Dockerfile is not in this tree (running inside a local-ci snapshot)")
	}
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^FROM (golang:\S+@sha256:[0-9a-f]{64})`).FindStringSubmatch(string(b))
	if m == nil {
		t.Fatal(".local-ci/Dockerfile has no pinned golang FROM line")
	}
	if m[1] != config.DefaultImages["golang"] {
		t.Fatalf(".local-ci/Dockerfile pins %s, DefaultImages[golang] is %s", m[1], config.DefaultImages["golang"])
	}
}
