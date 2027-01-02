package detect_test

import (
	"os"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/testutil"
)

type want struct {
	dir, eco  string
	pm        string
	lock      string
	framework string
	test      string
	service   string
	ai        string
	check     string // a check name that must be present
	platform  string
}

func find(t *testing.T, res *detect.Result, dir, eco string) detect.Package {
	t.Helper()
	for _, p := range res.Packages {
		if p.Dir == dir && p.Ecosystem == eco {
			return p
		}
	}
	var got []string
	for _, p := range res.Packages {
		got = append(got, p.Dir+"/"+p.Ecosystem)
	}
	t.Fatalf("no %s package at %s; got %v", eco, dir, got)
	return detect.Package{}
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func hasCheck(p detect.Package, name string) bool {
	for _, c := range p.Checks {
		if c.Name == name || strings.HasSuffix(c.Name, ":"+name) {
			return true
		}
	}
	return false
}

// Every ecosystem the brief names has a fixture and a row here.
func TestDetectors(t *testing.T) {
	t.Parallel()
	cases := map[string]want{
		"node-pnpm":      {dir: ".", eco: "node", pm: "pnpm", lock: "pnpm-lock.yaml", framework: "react", test: "vitest", service: "postgres", ai: "openai", check: "typecheck"},
		"node-npm":       {dir: ".", eco: "node", pm: "npm", lock: "package-lock.json", framework: "express", test: "jest", check: "audit"},
		"node-yarn":      {dir: ".", eco: "node", pm: "yarn", lock: "yarn.lock", test: "mocha", check: "test"},
		"node-bun":       {dir: ".", eco: "node", pm: "bun", lock: "bun.lock", check: "test"},
		"laravel":        {dir: ".", eco: "php", pm: "composer", lock: "composer.lock", framework: "laravel", test: "pest", service: "postgres", ai: "openai", check: "phpstan"},
		"python-uv":      {dir: ".", eco: "python", pm: "uv", lock: "uv.lock", framework: "fastapi", test: "pytest", service: "postgres", ai: "anthropic", check: "lint"},
		"python-poetry":  {dir: ".", eco: "python", pm: "poetry", lock: "poetry.lock", test: "pytest", check: "format"},
		"python-pip":     {dir: ".", eco: "python", pm: "pip", framework: "flask", test: "pytest", check: "test"},
		"go":             {dir: ".", eco: "go", pm: "go modules", lock: "go.sum", test: "go test", check: "golangci-lint"},
		"rust":           {dir: ".", eco: "rust", pm: "cargo", lock: "Cargo.lock", check: "clippy"},
		"java-maven":     {dir: ".", eco: "jvm", pm: "maven", framework: "spring-boot", check: "verify"},
		"kotlin-gradle":  {dir: ".", eco: "jvm", pm: "gradle", check: "check"},
		"dotnet":         {dir: ".", eco: "dotnet", pm: "nuget", check: "format"},
		"ruby":           {dir: ".", eco: "ruby", pm: "bundler", lock: "Gemfile.lock", framework: "rails", test: "rspec", check: "rubocop"},
		"swift":          {dir: ".", eco: "swift", pm: "swiftpm", check: "test", platform: "ios"},
		"flutter":        {dir: ".", eco: "dart", pm: "pub", lock: "pubspec.lock", framework: "flutter", check: "analyze", platform: "android"},
		"elixir":         {dir: ".", eco: "elixir", pm: "mix", lock: "mix.lock", framework: "phoenix", check: "credo"},
		"terraform":      {dir: ".", eco: "infra", pm: "terraform", lock: ".terraform.lock.hcl", check: "tflint"},
		"docker":         {dir: ".", eco: "docker", check: "image-scan"},
		"shell":          {dir: ".", eco: "shell", check: "shellcheck"},
		"deno":           {dir: ".", eco: "deno", pm: "deno", test: "deno test", check: "typecheck"},
		"cmake":          {dir: ".", eco: "cmake", pm: "cmake", test: "ctest", check: "lint"},
		"protobuf":       {dir: ".", eco: "protobuf", pm: "buf", check: "lint"},
		"kubernetes":     {dir: ".", eco: "kubernetes", pm: "kustomize", check: "kubeconform"},
		"opentofu":       {dir: ".", eco: "opentofu", pm: "opentofu", test: "tofu test", check: "tofu-test"},
		"gleam":          {dir: ".", eco: "gleam", pm: "gleam", test: "gleeunit", check: "typecheck"},
		"erlang":         {dir: ".", eco: "erlang", pm: "rebar3", test: "eunit", check: "test"},
		"clojure":        {dir: ".", eco: "clojure", pm: "clojure", test: "clojure.test", check: "test"},
		"haskell":        {dir: ".", eco: "haskell", pm: "cabal", test: "cabal test", check: "test"},
		"julia":          {dir: ".", eco: "julia", pm: "pkg", test: "Pkg.test", check: "test"},
		"r":              {dir: ".", eco: "r", pm: "cran", test: "R CMD check", check: "check"},
		"perl":           {dir: ".", eco: "perl", pm: "cpanm", test: "prove", check: "test"},
		"crystal":        {dir: ".", eco: "crystal", pm: "shards", test: "crystal spec", check: "format"},
		"zig":            {dir: ".", eco: "zig", pm: "zig", test: "zig test", check: "format"},
		"ocaml":          {dir: ".", eco: "ocaml", pm: "opam", test: "dune test", check: "format"},
		"lua":            {dir: ".", eco: "lua", pm: "luarocks", test: "busted", check: "luacheck"},
		"nim":            {dir: ".", eco: "nim", pm: "nimble", test: "nimble test", check: "test"},
		"meson":          {dir: ".", eco: "meson", pm: "meson", test: "meson test", check: "test"},
		"powershell":     {dir: ".", eco: "powershell", pm: "psresourceget", test: "pester", check: "lint"},
		"solidity":       {dir: ".", eco: "solidity", pm: "forge", test: "forge test", check: "format"},
		"scala":          {dir: ".", eco: "scala", pm: "sbt", test: "sbt test", check: "test"},
		"sql":            {dir: ".", eco: "sql", pm: "pip", check: "sqlfluff"},
		"openapi":        {dir: ".", eco: "openapi", check: "redocly"},
		"graphql":        {dir: ".", eco: "graphql", check: "graphql"},
		"groovy":         {dir: ".", eco: "groovy", check: "groovy"},
		"nix":            {dir: ".", eco: "nix", pm: "nix", check: "flake"},
		"bazel":          {dir: ".", eco: "bazel", pm: "bazel", test: "bazel test", check: "test"},
		"cloudformation": {dir: ".", eco: "cloudformation", check: "cfn-lint"},
		"bicep":          {dir: ".", eco: "bicep", check: "lint"},
	}
	entries, _ := os.ReadDir(testutil.Fixtures(t))
	covered := 0
	for name, w := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := detect.Run(testutil.Fixture(t, name), detect.Options{})
			if err != nil {
				t.Fatal(err)
			}
			p := find(t, res, w.dir, w.eco)
			if w.pm != "" && !has(p.PackageManagers, w.pm) {
				t.Errorf("package managers %v, want %s", p.PackageManagers, w.pm)
			}
			if w.lock != "" && !has(p.Lockfiles, w.lock) {
				t.Errorf("lockfiles %v, want %s", p.Lockfiles, w.lock)
			}
			if w.framework != "" && !has(p.Frameworks, w.framework) {
				t.Errorf("frameworks %v, want %s", p.Frameworks, w.framework)
			}
			if w.test != "" && !has(p.TestFrameworks, w.test) {
				t.Errorf("test frameworks %v, want %s", p.TestFrameworks, w.test)
			}
			if w.service != "" && !has(p.Services, w.service) {
				t.Errorf("services %v, want %s", p.Services, w.service)
			}
			if w.ai != "" && !has(p.AIProviders, w.ai) {
				t.Errorf("ai providers %v, want %s", p.AIProviders, w.ai)
			}
			if w.platform != "" && !has(p.Platforms, w.platform) {
				t.Errorf("platforms %v, want %s", p.Platforms, w.platform)
			}
			if !hasCheck(p, w.check) {
				t.Errorf("no %s check in %+v", w.check, p.Checks)
			}
			for _, c := range p.Checks {
				if len(c.Tiers) == 0 || c.Kind == "" || (c.Run == "" && c.Builtin == "") {
					t.Errorf("incomplete check %+v", c)
				}
			}
		})
		covered++
	}
	// Guard against a fixture being added without a detector row (or vice versa).
	single := 0
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != "monorepo" && e.Name() != "gha" && e.Name() != "llm-app" && e.Name() != "cheating" && e.Name() != "go-app" {
			single++
			if _, ok := cases[e.Name()]; !ok {
				t.Errorf("fixture %s has no detector expectation", e.Name())
			}
		}
	}
	if covered < 36 || single < 36 {
		t.Fatalf("only %d cases over %d fixtures; the table must cover every ecosystem", covered, single)
	}
}

func TestDockerUnpinnedWarning(t *testing.T) {
	res, _ := detect.Run(testutil.Fixture(t, "docker"), detect.Options{})
	p := find(t, res, ".", "docker")
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "node:24") {
		t.Fatalf("want one warning naming node:24 (and not the pinned distroless stage), got %v", p.Warnings)
	}
}

func TestMonorepo(t *testing.T) {
	res, err := detect.Run(testutil.Fixture(t, "monorepo"), detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Monorepo {
		t.Fatal("not flagged as a monorepo")
	}
	tools := map[string]bool{}
	for _, w := range res.Workspaces {
		tools[w.Tool] = true
	}
	for _, want := range []string{"pnpm-workspaces", "turborepo", "go-workspace"} {
		if !tools[want] {
			t.Errorf("missing workspace %s in %v", want, res.Workspaces)
		}
	}
	web := find(t, res, "packages/web", "node")
	if !has(web.DependsOn, "packages/ui") {
		t.Errorf("web should depend on packages/ui, got %v", web.DependsOn)
	}
	api := find(t, res, "services/api", "go")
	if !has(api.DependsOn, "services/worker") {
		t.Errorf("api should depend on services/worker via replace, got %v", api.DependsOn)
	}
	find(t, res, "packages/ui", "node")
	find(t, res, "services/worker", "go")
}

func TestRustWorkspaceMembers(t *testing.T) {
	res, _ := detect.Run(testutil.Fixture(t, "rust"), detect.Options{})
	for _, w := range res.Workspaces {
		if w.Tool == "cargo-workspace" && len(w.Members) == 2 {
			return
		}
	}
	t.Fatalf("cargo workspace members not found: %+v", res.Workspaces)
}

func TestDotnetProjectUnderSolutionIsNotDuplicated(t *testing.T) {
	res, _ := detect.Run(testutil.Fixture(t, "dotnet"), detect.Options{})
	n := 0
	for _, p := range res.Packages {
		if p.Ecosystem == "dotnet" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one dotnet package (the solution), got %d", n)
	}
}

func TestMalformedManifestStillDetected(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"package.json": "{not json"})
	res, err := detect.Run(dir, detect.Options{})
	if err != nil || len(res.Packages) != 1 || len(res.Packages[0].Warnings) == 0 {
		t.Fatalf("want one package with a warning, got %+v %v", res, err)
	}
}

func TestMissingPath(t *testing.T) {
	if _, err := detect.Run("/definitely/not/here", detect.Options{}); err == nil {
		t.Fatal("want an error")
	}
}
