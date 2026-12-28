package src_test

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// build/targets.txt says what is released, and .goreleaser.yaml is what does it.
func TestTheReleaseBuildsWhatTargetsSays(t *testing.T) {
	raw, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Builds []struct {
			GOOS, GOARCH, GOARM []string
			Ignore              []struct{ GOOS, GOARCH string }
		}
		NFPMs []struct {
			IDs     []string
			Formats []string
		}
		Universal []struct{ Replace bool } `yaml:"universal_binaries"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Builds) != 1 {
		t.Fatalf("%d builds, want 1", len(cfg.Builds))
	}
	if len(cfg.Universal) != 1 || cfg.Universal[0].Replace {
		t.Errorf("one universal macOS program beside the two others is wanted: %+v", cfg.Universal)
	}
	var built []string
	b := cfg.Builds[0]
	for _, goos := range b.GOOS {
		for _, arch := range b.GOARCH {
			switch {
			case slices.ContainsFunc(b.Ignore, func(i struct{ GOOS, GOARCH string }) bool { return i.GOOS == goos && i.GOARCH == arch }):
			case arch == "arm":
				for _, v := range b.GOARM {
					built = append(built, goos+" arm "+v)
				}
			default:
				built = append(built, goos+" "+arch)
			}
		}
	}
	list, err := os.ReadFile("../build/targets.txt")
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, l := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		if !strings.HasPrefix(l, "#") {
			said = append(said, l)
		}
	}
	slices.Sort(built)
	slices.Sort(said)
	if len(said) < 6 || !slices.Equal(built, said) {
		t.Errorf("targets.txt %v\nGoReleaser  %v", said, built)
	}
	if len(cfg.NFPMs) != 1 || !slices.Equal(cfg.NFPMs[0].Formats, []string{"deb", "rpm", "apk"}) {
		t.Errorf("Linux packages: %+v", cfg.NFPMs)
	}
}

// The cross-compile job builds 64-bit targets only, and an int is smaller elsewhere: a
// constant that did not fit broke the build of every 32-bit file of the first release.
func TestItCompilesWhereAnIntHas32Bits(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "windows"} {
		cmd := exec.CommandContext(t.Context(), "go", "build", "-o", os.DevNull, "./cmd/probaci")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=386", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", goos, err, out)
		}
	}
}
