package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// What each install downloads from. A new detector with an install needs a line here,
// and its host in DefaultRegistries or toolRegistries, or its first install in a container is refused.
var downloads = map[string][]string{
	"npm": {"registry.npmjs.org"}, "pnpm": {"registry.npmjs.org"}, "yarn": {"registry.yarnpkg.com"}, "bun": {"registry.npmjs.org"},
	"composer": {"repo.packagist.org", "codeload.github.com"}, "go": {"proxy.golang.org", "sum.golang.org"},
	"uv": {"pypi.org", "files.pythonhosted.org"}, "poetry": {"pypi.org", "files.pythonhosted.org"}, "python3": {"pypi.org", "files.pythonhosted.org", "github.com", "release-assets.githubusercontent.com"},
	"cargo": {"index.crates.io", "static.crates.io", "static.rust-lang.org"}, "mvn": {"repo.maven.apache.org"}, "gradle": {"repo.maven.apache.org", "plugins.gradle.org"},
	"dotnet": {"api.nuget.org"}, "bundle": {"rubygems.org", "index.rubygems.org"}, "swift": {"github.com"},
	"dart": {"pub.dev"}, "flutter": {"pub.dev"}, "mix": {"repo.hex.pm", "builds.hex.pm"},
	"deno": {"jsr.io", "npm.jsr.io", "registry.npmjs.org"}, "gleam": {"repo.hex.pm"}, "rebar3": {"repo.hex.pm"}, "clojure": {"repo.clojars.org", "repo1.maven.org", "github.com"},
	"cabal": {"hackage.haskell.org"}, "julia": {"pkg.julialang.org", "storage.julialang.net"}, "Rscript": {"p3m.dev", "rspm-sync.rstudio.com", "cloud.r-project.org"},
	"cpanm": {"cpanmetadb.plackperl.org", "www.cpan.org"}, "shards": {"github.com"}, "sbt": {"repo1.maven.org", "repo.scala-sbt.org"},
	"opam": {"opam.ocaml.org"}, "nimble": {"nim-lang.org", "raw.githubusercontent.com", "github.com"}, "pwsh": {"www.powershellgallery.com", "cdn.powershellgallery.com"}, "forge": {"binaries.soliditylang.org", "raw.githubusercontent.com"},
}

func TestEveryDetectorHasAnImageAndARegistry(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(testutil.Fixtures(t))
	if err != nil {
		t.Fatal(err)
	}
	ecosystems, installs := map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		res, err := detect.Run(filepath.Join(testutil.Fixtures(t), e.Name()), detect.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Packages {
			ecosystems[p.Ecosystem] = true
			images := []string{p.Image}
			for _, c := range p.Checks {
				images = append(images, c.Image)
			}
			for _, img := range images {
				if _, ok := config.DefaultImages[img]; img != "" && !ok {
					t.Errorf("%s: no image has the name %q", p.Ecosystem, img)
				}
			}
			if p.Install == "" {
				continue
			}
			words := strings.Fields(p.Install)
			if strings.Contains(words[0], "=") {
				words = words[1:] // a variable for the command
			}
			tool := strings.TrimSuffix(strings.TrimPrefix(words[0], "./"), "w") // mvnw, gradlew
			installs[tool] = true
			hosts := downloads[tool]
			if len(hosts) == 0 {
				t.Errorf("%s installs with %s: say here what it downloads from", p.Ecosystem, tool)
			}
			raw, err := config.Marshal(&config.Config{Version: 1, Jobs: []config.Job{{Name: "a", Kind: "custom", Tiers: []string{"full"}, Install: p.Install, Run: "true"}}})
			if err != nil {
				t.Fatal(err)
			}
			own, err := config.Parse(raw, "x")
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range hosts {
				if !slices.Contains(own.Runner.Registry, h) {
					t.Errorf("%s: %s is not a registry that jobs may reach", p.Ecosystem, h)
				}
			}
		}
	}
	if len(ecosystems) < 29 || len(installs) < 20 {
		t.Fatalf("only %d ecosystems and %d installs inspected", len(ecosystems), len(installs))
	}
}

func TestAProjectReachesOnlyTheRegistriesOfItsTools(t *testing.T) {
	reach := func(jobs string) []string {
		c, err := config.Parse([]byte("version: 1\njobs:\n  - {name: a, kind: custom, tiers: [full], run: "+jobs+"}\n"), "x")
		if err != nil {
			t.Fatal(err)
		}
		return c.Runner.Registry
	}
	if got := reach("make sbtx cabal-fmt"); len(got) != len(config.DefaultRegistries) {
		t.Errorf("a project with none of the tools reaches %v", got[len(config.DefaultRegistries):])
	}
	got := reach("cd web && sbt test")
	if extra := got[len(config.DefaultRegistries):]; !slices.Equal(extra, []string{"repo.scala-sbt.org"}) {
		t.Errorf("sbt adds %v", extra)
	}
	for _, h := range got {
		if h == "hackage.haskell.org" || h == "raw.githubusercontent.com" {
			t.Errorf("a Scala project reaches %s", h)
		}
	}
}
