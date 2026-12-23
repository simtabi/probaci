package src_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A release builds on a pushed version tag, or on request naming one, and
// publishes to the GitHub release only (owner, 2026-11-13). release.yml is a
// thin caller of simtabi/.github's shared go-release.yml: a branch push,
// pull_request, schedule or release trigger, or a pipeline of its own, fails.
func TestReleaseRunsOnAVersionTagOrOnRequest(t *testing.T) {
	raw, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		On struct {
			Push *struct {
				Tags     []string `yaml:"tags"`
				Branches []string `yaml:"branches"`
			} `yaml:"push"`
			Dispatch *struct {
				Inputs map[string]struct {
					Required bool `yaml:"required"`
				} `yaml:"inputs"`
			} `yaml:"workflow_dispatch"`
		} `yaml:"on"`
		Jobs map[string]struct {
			Uses  string            `yaml:"uses"`
			With  map[string]string `yaml:"with"`
			Steps []any             `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	var all struct {
		On   map[string]any `yaml:"on"`
		Jobs map[string]any `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	var triggers []string
	for k := range all.On {
		triggers = append(triggers, k)
	}
	sort.Strings(triggers)
	if strings.Join(triggers, ",") != "push,workflow_dispatch" {
		t.Fatalf("release.yml triggers %v, want exactly push (version tags) and workflow_dispatch", triggers)
	}
	push, _ := all.On["push"].(map[string]any)
	for k := range push {
		if k != "tags" {
			t.Fatalf("release.yml push has %q; it must push-trigger on version tags only, never a branch", k)
		}
	}
	if wf.On.Push == nil || len(wf.On.Push.Tags) == 0 {
		t.Fatal("release.yml has no version tag filter")
	}
	for _, tag := range wf.On.Push.Tags {
		if !strings.HasPrefix(tag, "v[0-9]+.") {
			t.Errorf("tag filter %q is not a version tag", tag)
		}
	}
	if wf.On.Dispatch == nil {
		t.Fatal("release.yml has no workflow_dispatch")
	}
	if in, ok := wf.On.Dispatch.Inputs["tag"]; !ok || !in.Required {
		t.Fatal("release.yml has no required tag input on workflow_dispatch")
	}
	if len(all.Jobs) != 1 {
		t.Fatalf("release.yml has %d jobs, want one: release", len(all.Jobs))
	}
	job, ok := wf.Jobs["release"]
	if !ok || !regexp.MustCompile(`^simtabi/\.github/\.github/workflows/go-release\.yml@[0-9a-f]{40}$`).MatchString(job.Uses) {
		t.Fatalf("the release job must call simtabi/.github's shared go-release.yml pinned to a commit; it uses %q", job.Uses)
	}
	if len(job.Steps) > 0 {
		t.Error("the release job runs steps of its own; the pipeline belongs in the shared workflow")
	}
	if job.With["tag"] != "${{ inputs.tag || github.ref_name }}" {
		t.Errorf("the release job passes tag %q", job.With["tag"])
	}
}

// The GitHub release is the only channel: go.md's list of GoReleaser blocks
// that publish anywhere else.
var otherChannels = []string{
	"brews", "homebrew_casks", "scoops", "winget", "chocolateys", "aurs", "aur_sources",
	"snapcrafts", "flatpaks", "nix", "dockers", "dockers_v2", "docker_manifests", "docker_signs",
	"kos", "krews", "npms", "cloudsmiths", "furies", "publishers", "blobs", "uploads", "artifactories",
}

func TestGoReleaserPublishesNowhereElse(t *testing.T) {
	raw, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg["release"]; !ok {
		t.Fatal("src/.goreleaser.yaml has no release block; the GitHub release is the channel")
	}
	for _, k := range otherChannels {
		if _, ok := cfg[k]; ok {
			t.Errorf("src/.goreleaser.yaml publishes through %q; binaries go to the GitHub release only", k)
		}
	}
}

// The binary comes from the GitHub release or from a build of a checkout.
func TestNoPageOffersGoInstall(t *testing.T) {
	pages, err := filepath.Glob("../docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	more, _ := filepath.Glob("../docs/*/*.md")
	pages = append(append(pages, more...), "../README.md")
	if len(pages) < 15 {
		t.Fatalf("%d pages, so the search is broken", len(pages))
	}
	offer := regexp.MustCompile(`go (install|get) [^|` + "`" + `\n]*simtabi/local-ci`)
	if !offer.MatchString("go install github.com/simtabi/local-ci/src/cmd/local-ci@latest") {
		t.Fatal("the pattern misses the command it is for")
	}
	for _, p := range pages {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if at := offer.Find(raw); at != nil {
			t.Errorf("%s offers %q", p, at)
		}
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

// GoReleaser writes into an ignored scratch dist, never into build/: build/
// holds one folder per OS and nothing else (src/internal/tools/buildlayout),
// and flatdist copies only the binaries and archives out of the scratch dist.
func TestGoReleaserDistIsScratchNotBuild(t *testing.T) {
	raw, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Dist string `yaml:"dist"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Dist != ".cache/goreleaser" {
		t.Fatalf("src/.goreleaser.yaml dist is %q; want .cache/goreleaser, the scratch dir flatdist reads and .gitignore ignores", cfg.Dist)
	}
	ignore, err := os.ReadFile("../.gitignore")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^/\.cache/$`).Match(ignore) {
		t.Fatal(".gitignore does not ignore /.cache/, GoReleaser's scratch dist")
	}
}

// The release carries the tag's CHANGELOG section, which the shared workflow passes with --release-notes, and a
// pre-release tag is published as a pre-release. `changelog: disable: true` drops those notes, and without
// `prerelease: auto` an rc tag becomes the latest release (simtabi/browser-foreman's v0.1.0-rc.1 had both).
func TestGoReleaserKeepsTheNotesAndMarksPreReleases(t *testing.T) {
	raw, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(raw)
	if regexp.MustCompile(`(?m)^changelog:\s*\n\s+disable:\s*true`).MatchString(cfg) {
		t.Error("src/.goreleaser.yaml disables the changelog, which also drops the release notes the shared workflow passes")
	}
	if !regexp.MustCompile(`(?m)^release:\s*\n(?:\s+.*\n)*?\s+prerelease:\s*auto\b`).MatchString(cfg) {
		t.Error("src/.goreleaser.yaml's release block needs `prerelease: auto`, so an rc tag is not published as the latest release")
	}
}
