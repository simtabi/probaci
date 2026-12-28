package detect

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// Languages with one toolchain each. Every command below was run with the real tool; see
// docs/detectors.md for the date.

const junitOut = `"$PROBACI_OUT/junit.xml"`

// above says whether a folder over dir holds file, whose checks then cover dir.
func above(t Tree, dir, file string) bool {
	for dir != "." && dir != "" {
		dir = path.Dir(dir)
		if t.Exists(join(dir, file)) {
			return true
		}
	}
	return false
}

// ---------- Deno ----------

type denoDetector struct{}

func (denoDetector) Name() string { return "deno" }

func (denoDetector) Detect(t Tree, dir string) (*Package, bool) {
	file := "deno.json"
	if !t.Exists(join(dir, file)) {
		file = "deno.jsonc"
	}
	conf := t.Read(join(dir, file))
	if conf == "" || above(t, dir, "deno.json") || above(t, dir, "deno.jsonc") {
		return nil, false
	}
	p := &Package{Languages: []string{"typescript"}, PackageManagers: []string{"deno"}, Image: "deno",
		Linters: []string{"deno lint"}, Formatters: []string{"deno fmt"}, TestFrameworks: []string{"deno test"}}
	p.Install = "deno install"
	if t.Exists(join(dir, "deno.lock")) {
		p.Lockfiles, p.Install = []string{"deno.lock"}, "deno install --frozen"
	}
	paths := []string{"**/*.ts", "**/*.tsx", "**/*.js", "**/*.jsx", "**/*.json", "**/*.jsonc", "deno.lock"}
	p.Checks = []Check{
		{Name: "format", Kind: KindFormat, Run: "deno fmt --check --ignore=.probaci.yml,AGENTS.md,CLAUDE.md", Tiers: pc, Paths: append(paths, "**/*.md")},
		{Name: "lint", Kind: KindLint, Run: "deno lint --compact", Tiers: pc, Paths: paths},
		{Name: "typecheck", Kind: KindTypecheck, Run: "deno check .", Tiers: pc, Paths: paths},
		// The container is the limit on what a test may do.
		{Name: "test", Kind: KindTest, Run: "deno test --allow-all --junit-path=" + junitOut, JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Paths: paths},
	}
	p.Services = servicesIn(t, dir, conf)
	return p, true
}

// ---------- C and C++ with CMake ----------

type cmakeDetector struct{}

func (cmakeDetector) Name() string { return "cmake" }

var (
	cmakeProject = regexp.MustCompile(`(?im)^\s*project\s*\(`)
	cmakeTests   = regexp.MustCompile(`(?im)^\s*(enable_testing|include\s*\(\s*CTest|add_test)\b`)
)

func (cmakeDetector) Detect(t Tree, dir string) (*Package, bool) {
	lists := t.Read(join(dir, "CMakeLists.txt"))
	if !cmakeProject.MatchString(lists) || above(t, dir, "CMakeLists.txt") {
		return nil, false
	}
	p := &Package{Languages: []string{"c++"}, PackageManagers: []string{"cmake"}, Image: "clang"}
	paths := []string{"**/*.c", "**/*.cc", "**/*.cpp", "**/*.cxx", "**/*.h", "**/*.hpp", "**/CMakeLists.txt", "**/*.cmake"}
	const sources = `find . \( -name build -o -name '.?*' \) -prune -o \( -name '*.c' -o -name '*.cc' -o -name '*.cpp' -o -name '*.cxx' -o -name '*.h' -o -name '*.hpp' \) -print0`
	const configure = "cmake -S . -B build -DCMAKE_EXPORT_COMPILE_COMMANDS=ON"
	if t.Exists(join(dir, ".clang-format")) {
		p.Formatters = []string{"clang-format"}
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: sources + " | xargs -0 clang-format --dry-run -Werror", Tiers: pc, Paths: paths})
	}
	if t.Exists(join(dir, ".clang-tidy")) {
		p.Linters = []string{"clang-tidy"}
		p.Checks = append(p.Checks, Check{Name: "lint", Kind: KindLint, Run: configure + " >/dev/null && run-clang-tidy -quiet -p build -warnings-as-errors='*'", Tiers: pp, Paths: paths})
	}
	if cmakeTests.MatchString(lists) || t.Exists(join(dir, "tests/CMakeLists.txt")) || t.Exists(join(dir, "test/CMakeLists.txt")) {
		p.TestFrameworks = []string{"ctest"}
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: configure + " && cmake --build build && ctest --test-dir build --output-on-failure --no-tests=error --output-junit " + junitOut, JUnit: "$PROBACI_OUT/junit.xml", Tool: "cmake", Tiers: pp, Paths: paths})
	} else {
		p.Checks = append(p.Checks, Check{Name: "build", Kind: KindBuild, Run: configure + " && cmake --build build", Tool: "cmake", Tiers: pp, Paths: paths})
		p.Warnings = append(p.Warnings, "CMakeLists.txt declares no tests: enable_testing() and add_test() let ctest run them")
	}
	for _, f := range []string{"conanfile.txt", "conanfile.py", "vcpkg.json"} {
		if t.Exists(join(dir, f)) {
			p.Warnings = append(p.Warnings, f+" is not installed by itself: put its command in the job's install")
		}
	}
	if t.Exists(join(dir, "conan.lock")) {
		p.Lockfiles = []string{"conan.lock"}
		p.Checks = append(p.Checks, trivyAudit("conan.lock"))
	}
	return p, true
}

// ---------- Protocol Buffers ----------

type protoDetector struct{}

func (protoDetector) Name() string { return "protobuf" }

func (protoDetector) Detect(t Tree, dir string) (*Package, bool) {
	if !t.Exists(join(dir, "buf.yaml")) || above(t, dir, "buf.yaml") {
		return nil, false
	}
	p := &Package{Languages: []string{"protobuf"}, PackageManagers: []string{"buf"}, Image: "buf", Linters: []string{"buf"}, Formatters: []string{"buf"}}
	net := ""
	if t.Exists(join(dir, "buf.lock")) {
		p.Lockfiles, net = []string{"buf.lock"}, "registry" // the modules it names are at buf.build
	}
	paths := []string{"**/*.proto", "buf.yaml", "buf.lock"}
	p.Checks = []Check{
		{Name: "format", Kind: KindFormat, Run: "buf format --diff --exit-code", Tiers: pc, Network: net, Paths: paths},
		{Name: "lint", Kind: KindLint, Run: "buf lint", Tiers: pc, Network: net, Paths: paths},
	}
	return p, true
}

// ---------- Kubernetes ----------

type kubernetesDetector struct{}

func (kubernetesDetector) Name() string { return "kubernetes" }

func (kubernetesDetector) Detect(t Tree, dir string) (*Package, bool) {
	file := ""
	for _, f := range []string{"kustomization.yaml", "kustomization.yml", "Kustomization"} {
		if t.Exists(join(dir, f)) {
			file = f
			break
		}
	}
	if file == "" {
		return nil, false
	}
	// A patch is only part of an object, so what is checked is what resources lists.
	var files []string
	for _, r := range yamlList(t.Read(join(dir, file)), "resources") {
		if (strings.HasSuffix(r, ".yaml") || strings.HasSuffix(r, ".yml")) && !strings.Contains(r, "://") && t.Exists(join(dir, r)) {
			files = append(files, shellArg(r))
		}
	}
	p := &Package{Languages: []string{"yaml"}, PackageManagers: []string{"kustomize"}, Image: "kubeconform"}
	if len(files) == 0 {
		p.Warnings = []string{file + " lists no manifest of its own folder, so there is nothing to compare with Kubernetes' schemas"}
		return p, true
	}
	p.Linters = []string{"kubeconform"}
	p.Checks = []Check{{Name: "kubeconform", Kind: KindLint, Tool: "/kubeconform", Tiers: pp, Network: "registry", JUnit: "$PROBACI_OUT/junit.xml",
		Run:   "/kubeconform -strict -ignore-missing-schemas -output junit " + strings.Join(files, " ") + " > " + junitOut,
		Paths: []string{"**/*.yaml", "**/*.yml"}}}
	return p, true
}

// ---------- OpenTofu ----------

type tofuDetector struct{}

func (tofuDetector) Name() string { return "opentofu" }

func (tofuDetector) Detect(t Tree, dir string) (*Package, bool) {
	if len(t.Glob(dir, "*.tofu")) == 0 {
		return nil, false
	}
	p := &Package{Languages: []string{"hcl"}, PackageManagers: []string{"opentofu"}, Image: "opentofu"}
	if t.Exists(join(dir, ".terraform.lock.hcl")) {
		p.Lockfiles = []string{".terraform.lock.hcl"}
	}
	paths := []string{"*.tofu", "*.tf", "*.tfvars", "**/*.hcl"}
	const start = "tofu init -backend=false -input=false >/dev/null && "
	p.Checks = []Check{
		{Name: "tofu-fmt", Kind: KindFormat, Run: "tofu fmt -check -recursive", Tiers: pc, Paths: paths},
		{Name: "tofu-validate", Kind: KindLint, Run: start + "tofu validate -no-color", Tiers: pp, Network: "registry", Paths: paths},
	}
	if hclTests(t, dir) {
		p.TestFrameworks = []string{"tofu test"}
		p.Checks = append(p.Checks, Check{Name: "tofu-test", Kind: KindTest, Run: start + "tofu test -no-color", Tiers: pp, Network: "registry", Paths: paths})
	}
	return p, true
}

// hclTests finds the test files of Terraform and OpenTofu, in the module or its tests folder.
func hclTests(t Tree, dir string) bool {
	for _, d := range []string{dir, join(dir, "tests")} {
		if len(t.Glob(d, "*.tftest.hcl"))+len(t.Glob(d, "*.tofutest.hcl")) > 0 {
			return true
		}
	}
	return false
}

// ---------- Gleam ----------

type gleamDetector struct{}

func (gleamDetector) Name() string { return "gleam" }

func (gleamDetector) Detect(t Tree, dir string) (*Package, bool) {
	conf := t.Read(join(dir, "gleam.toml"))
	if conf == "" {
		return nil, false
	}
	p := &Package{Name: tomlString(conf, "name"), Languages: []string{"gleam"}, PackageManagers: []string{"gleam"}, Image: "gleam", Install: "gleam deps download", Formatters: []string{"gleam format"}, TestFrameworks: []string{"gleeunit"}}
	if t.Exists(join(dir, "manifest.toml")) {
		p.Lockfiles = []string{"manifest.toml"}
	}
	paths := []string{"**/*.gleam", "gleam.toml", "manifest.toml"}
	p.Checks = []Check{
		{Name: "format", Kind: KindFormat, Run: "gleam format --check", Tiers: pc, Paths: paths},
		{Name: "typecheck", Kind: KindTypecheck, Run: "gleam build --warnings-as-errors", Tiers: pc, Paths: paths},
		{Name: "test", Kind: KindTest, Run: "gleam test", Tiers: pp, Paths: paths},
	}
	p.Services = servicesIn(t, dir, conf)
	return p, true
}

// ---------- Erlang ----------

type erlangDetector struct{}

func (erlangDetector) Name() string { return "erlang" }

func (erlangDetector) Detect(t Tree, dir string) (*Package, bool) {
	conf := t.Read(join(dir, "rebar.config"))
	if conf == "" || above(t, dir, "rebar.config") {
		return nil, false
	}
	p := &Package{Languages: []string{"erlang"}, PackageManagers: []string{"rebar3"}, Image: "erlang", Install: "rebar3 as test get-deps", TestFrameworks: []string{"eunit"}}
	if t.Exists(join(dir, "rebar.lock")) {
		p.Lockfiles = []string{"rebar.lock"}
	}
	paths := []string{"**/*.erl", "**/*.hrl", "**/*.app.src", "rebar.config", "rebar.lock"}
	p.Checks = []Check{{Name: "test", Kind: KindTest, Run: "rebar3 eunit", Tiers: pp, Paths: paths}}
	if len(t.Glob(join(dir, "test"), "*_SUITE.erl")) > 0 {
		p.TestFrameworks = append(p.TestFrameworks, "common_test")
		p.Checks = append(p.Checks, Check{Name: "common-test", Kind: KindTest, Run: "rebar3 ct", Tiers: pp, Paths: paths})
	}
	if has(conf, "{dialyzer,") {
		p.Checks = append(p.Checks, Check{Name: "dialyzer", Kind: KindTypecheck, Run: "rebar3 dialyzer", Tiers: full, Paths: paths})
	}
	if has(conf, "erlfmt") {
		p.Install += " && rebar3 fmt --version >/dev/null"
		p.Formatters = []string{"erlfmt"}
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: "rebar3 fmt --check", Tiers: pc, Paths: paths})
	}
	p.Services = servicesIn(t, dir, conf)
	return p, true
}

// ---------- Clojure ----------

type clojureDetector struct{}

func (clojureDetector) Name() string { return "clojure" }

func (clojureDetector) Detect(t Tree, dir string) (*Package, bool) {
	deps := t.Read(join(dir, "deps.edn"))
	if deps == "" {
		return nil, false
	}
	p := &Package{Languages: []string{"clojure"}, PackageManagers: []string{"clojure"}, Image: "clojure"}
	if !has(deps, ":test") {
		p.Install = "clojure -P"
		p.Warnings = append(p.Warnings, "deps.edn has no :test alias, so probaci does not know how the tests are run")
		p.Checks = []Check{{Name: "resolve", Kind: KindBuild, Run: "clojure -Spath >/dev/null", Tiers: pp, Paths: []string{"deps.edn"}}}
		return p, true
	}
	p.TestFrameworks = []string{"clojure.test"}
	flag := "-M:test"
	if has(deps, ":exec-fn") {
		flag = "-X:test"
	}
	p.Install = "clojure -P " + flag
	p.Checks = []Check{{Name: "test", Kind: KindTest, Run: "clojure " + flag, Tiers: pp, Paths: []string{"**/*.clj", "**/*.cljc", "**/*.edn"}}}
	p.Services = servicesIn(t, dir, deps)
	return p, true
}

// ---------- Haskell ----------

type haskellDetector struct{}

func (haskellDetector) Name() string { return "haskell" }

func (haskellDetector) Detect(t Tree, dir string) (*Package, bool) {
	cabal := t.Glob(dir, "*.cabal")
	project := t.Read(join(dir, "cabal.project"))
	if len(cabal) == 0 && project == "" || above(t, dir, "cabal.project") {
		return nil, false
	}
	p := &Package{Languages: []string{"haskell"}, PackageManagers: []string{"cabal"}, Image: "haskell", Install: "cabal update && cabal build all --enable-tests --only-dependencies"}
	if t.Exists(join(dir, "cabal.project.freeze")) {
		p.Lockfiles = []string{"cabal.project.freeze"}
	}
	paths := []string{"**/*.hs", "**/*.cabal", "cabal.project*"}
	text := project
	for _, f := range cabal {
		text += t.Read(f)
	}
	if project != "" || has(text, "test-suite") {
		p.TestFrameworks = []string{"cabal test"}
		p.Checks = []Check{{Name: "test", Kind: KindTest, Run: "cabal test all --enable-tests --test-show-details=direct", Tiers: pp, Paths: paths}}
	} else {
		p.Checks = []Check{{Name: "build", Kind: KindBuild, Run: "cabal build all", Tiers: pp, Paths: paths}}
	}
	p.Services = servicesIn(t, dir, text)
	return p, true
}

// ---------- Julia ----------

type juliaDetector struct{}

func (juliaDetector) Name() string { return "julia" }

func (juliaDetector) Detect(t Tree, dir string) (*Package, bool) {
	proj := t.Read(join(dir, "Project.toml"))
	if proj == "" || tomlString(proj, "uuid") == "" || !t.Exists(join(dir, "src")) {
		return nil, false // an environment, such as test/ and docs/ have, is no package
	}
	p := &Package{Name: tomlString(proj, "name"), Languages: []string{"julia"}, PackageManagers: []string{"pkg"}, Image: "julia", Install: `julia --project -e 'using Pkg; Pkg.instantiate()'`}
	paths := []string{"**/*.jl", "**/*.toml"}
	if t.Exists(join(dir, "Manifest.toml")) {
		p.Lockfiles = []string{"Manifest.toml"}
		p.Checks = append(p.Checks, trivyAudit("Manifest.toml"))
	}
	if t.Exists(join(dir, "test/runtests.jl")) {
		p.TestFrameworks = []string{"Pkg.test"}
		// The packages only tests need are fetched as the tests start.
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: `julia --project -e 'using Pkg; Pkg.test()'`, Tiers: pp, Network: "registry", Paths: paths})
	}
	p.Services = servicesIn(t, dir, proj)
	return p, true
}

// ---------- R ----------

type rDetector struct{}

func (rDetector) Name() string { return "r" }

func (rDetector) Detect(t Tree, dir string) (*Package, bool) {
	desc := t.Read(join(dir, "DESCRIPTION"))
	if yamlScalar(desc, "Package") == "" || !t.Exists(join(dir, "NAMESPACE")) {
		return nil, false
	}
	p := &Package{Name: yamlScalar(desc, "Package"), Languages: []string{"r"}, PackageManagers: []string{"cran"}, Image: "r"}
	if t.Exists(join(dir, "renv.lock")) {
		p.Lockfiles = []string{"renv.lock"}
	}
	p.Install = `Rscript -e 'l <- Sys.getenv("R_LIBS_USER"); dir.create(l, FALSE, TRUE); .libPaths(l)' -e 'install.packages("remotes")' -e 'remotes::install_deps(dependencies = TRUE)'`
	paths := []string{"**/*.R", "DESCRIPTION", "NAMESPACE"}
	if t.Exists(join(dir, "tests")) {
		p.TestFrameworks = []string{"R CMD check"}
	}
	p.Checks = []Check{{Name: "check", Kind: KindTest, Run: "R CMD build --no-build-vignettes . && R CMD check --no-manual --ignore-vignettes *.tar.gz", Tiers: pp, Paths: paths}}
	p.Services = servicesIn(t, dir, desc)
	return p, true
}

// ---------- Perl ----------

type perlDetector struct{}

func (perlDetector) Name() string { return "perl" }

func (perlDetector) Detect(t Tree, dir string) (*Package, bool) {
	deps := t.Read(join(dir, "cpanfile"))
	if deps == "" {
		return nil, false
	}
	p := &Package{Languages: []string{"perl"}, PackageManagers: []string{"cpanm"}, Image: "perl", Install: "cpanm --quiet --notest --local-lib-contained local --installdeps ."}
	paths := []string{"**/*.pl", "**/*.pm", "**/*.t", "cpanfile"}
	if t.Exists(join(dir, "t")) {
		p.TestFrameworks = []string{"prove"}
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: "prove -Ilocal/lib/perl5 -l -r t", Tiers: pp, Paths: paths})
	}
	if has(deps, "Perl::Critic") {
		p.Linters = []string{"perlcritic"}
		p.Checks = append(p.Checks, Check{Name: "lint", Kind: KindLint, Run: `PERL5LIB=local/lib/perl5 local/bin/perlcritic --quiet --verbose '%f:%l:%c: %m\n' lib`, Tiers: pc, Paths: paths})
	}
	p.Services = servicesIn(t, dir, deps)
	return p, true
}

// ---------- Crystal ----------

type crystalDetector struct{}

func (crystalDetector) Name() string { return "crystal" }

func (crystalDetector) Detect(t Tree, dir string) (*Package, bool) {
	shard := t.Read(join(dir, "shard.yml"))
	if shard == "" {
		return nil, false
	}
	p := &Package{Name: yamlScalar(shard, "name"), Languages: []string{"crystal"}, PackageManagers: []string{"shards"}, Image: "crystal", Install: "shards install", Formatters: []string{"crystal format"}}
	if t.Exists(join(dir, "shard.lock")) {
		p.Lockfiles, p.Install = []string{"shard.lock"}, "shards install --frozen"
	}
	paths := []string{"**/*.cr", "shard.yml", "shard.lock"}
	p.Checks = []Check{{Name: "format", Kind: KindFormat, Run: "crystal tool format --check src spec", Tiers: pc, Paths: paths}}
	if t.Exists(join(dir, "spec")) {
		p.TestFrameworks = []string{"crystal spec"}
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: `crystal spec --junit_output="$PROBACI_OUT"`, JUnit: "$PROBACI_OUT/*.xml", Tiers: pp, Paths: paths})
	}
	p.Services = servicesIn(t, dir, shard)
	return p, true
}

// ---------- Scala ----------

type scalaDetector struct{}

func (scalaDetector) Name() string { return "scala" }

func (scalaDetector) Detect(t Tree, dir string) (*Package, bool) {
	build := t.Read(join(dir, "build.sbt"))
	if build == "" || above(t, dir, "build.sbt") {
		return nil, false
	}
	p := &Package{Languages: []string{"scala"}, PackageManagers: []string{"sbt"}, Image: "scala", Install: "sbt --batch -no-colors 'Test / update' scalaCompilerBridgeBinaryJar", TestFrameworks: []string{"sbt test"}}
	paths := []string{"**/*.scala", "**/*.sbt", "project/**"}
	if has(t.Read(join(dir, "project/plugins.sbt")), "sbt-scalafmt") {
		p.Formatters = []string{"scalafmt"}
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: "sbt --batch -no-colors scalafmtCheckAll scalafmtSbtCheck", Tiers: pp, Network: "registry", Paths: append(paths, ".scalafmt.conf")})
	}
	p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: "sbt --batch -no-colors test", JUnit: "**/target/test-reports/*.xml", Tiers: pp, Paths: paths})
	p.Services = servicesIn(t, dir, build)
	return p, true
}

// ---------- SQL and API descriptions ----------

type sqlDetector struct{}

func (sqlDetector) Name() string { return "sql" }

func (sqlDetector) Detect(t Tree, dir string) (*Package, bool) {
	if !t.Exists(join(dir, ".sqlfluff")) {
		return nil, false
	}
	return &Package{Languages: []string{"sql"}, PackageManagers: []string{"pip"}, Image: "python", Linters: []string{"sqlfluff"},
		Install: "python3 -m venv .sqlfluff-venv && .sqlfluff-venv/bin/pip install --quiet --disable-pip-version-check 'sqlfluff>=3,<5'",
		Checks:  []Check{{Name: "sqlfluff", Kind: KindLint, Run: ".sqlfluff-venv/bin/sqlfluff lint --nocolor --disable-progress-bar .", Tiers: pc, Paths: []string{"**/*.sql", ".sqlfluff"}}}}, true
}

type apiDetector struct{}

func (apiDetector) Name() string { return "openapi" }

func (apiDetector) Detect(t Tree, dir string) (*Package, bool) {
	spec := slices.IndexFunc(apiFiles, func(f string) bool { return t.Exists(join(dir, f)) })
	if spec < 0 {
		return nil, false
	}
	p := &Package{Languages: []string{"openapi"}, Image: "node"}
	for _, f := range []string{".spectral.yaml", ".spectral.yml", ".spectral.json"} {
		if t.Exists(join(dir, f)) {
			p.Linters = []string{"spectral"}
			p.Checks = []Check{{Name: "spectral", Kind: KindLint, Run: "npx --yes @stoplight/spectral-cli@6 lint --format junit --output " + junitOut + " " + apiFiles[spec], JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Network: "registry", Paths: []string{apiFiles[spec], f}}}
			return p, true
		}
	}
	p.Linters = []string{"redocly"}
	p.Checks = []Check{{Name: "redocly", Kind: KindLint, Run: "npx --yes @redocly/cli@2 lint --format stylish " + apiFiles[spec], Tiers: pp, Network: "registry", Paths: []string{apiFiles[spec], "redocly.yaml"}}}
	return p, true
}

var apiFiles = []string{"openapi.yaml", "openapi.yml", "openapi.json"}

// tomlOrLine finds a short package name that is the start of others, in the lists of a
// pyproject.toml or the lines of a requirements file.
func tomlOrLine(text, name string) bool {
	return regexp.MustCompile(`(?m)(^|["'])` + regexp.QuoteMeta(name) + `(\[[^\]]*\])?\s*([=<>~!;"']|$)`).MatchString(text)
}
