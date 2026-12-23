package runner

import (
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
)

func TestAJobHasNoNetworkUnlessItAsksForOne(t *testing.T) {
	e := &engine{cfg: &config.Config{}}
	for asked, want := range map[string]string{"": "none", "none": "none", "registry": "registry", "open": "registry"} {
		if got := e.networkFor(config.Job{Network: asked}); got != want {
			t.Errorf("network %q: %s, want %s", asked, got, want)
		}
	}
}

func TestAJobIsWhoeverStartedIt(t *testing.T) {
	for uid, want := range map[string][]string{"501:20": {"--user", "501:20"}, "0:0": {"--user", "10001:10001"}} {
		if got := userArgs("docker", uid); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", uid, got, want)
		}
	}
	if args := strings.Join(Container{Bin: "docker"}.Args(Spec{RunID: "r", Job: "a", Image: "x"}), " "); strings.Contains(args, "seccomp") || strings.Contains(args, "apparmor") {
		t.Errorf("the runtime's own profiles are changed: %s", args)
	}
}

func TestTheCacheFolderCanBeNamed(t *testing.T) {
	t.Setenv("LOCAL_CI_CACHE_DIR", "/named")
	if got := CacheRoot(""); got != "/named" {
		t.Error(got)
	}
}
