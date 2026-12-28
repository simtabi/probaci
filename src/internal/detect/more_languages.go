package detect

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"
)

// These need no image of their own with everything in it: what the image lacks, the install
// puts in a folder of the project, which only its jobs see.

// ---------- Zig ----------

type zigDetector struct{}

func (zigDetector) Name() string { return "zig" }

var (
	zigVersion = regexp.MustCompile(`\.minimum_zig_version\s*=\s*"(\d+\.\d+\.\d+)(-[^"]+)?"`)
	zigTests   = regexp.MustCompile(`\.step\(\s*"test"`)
)

func (zigDetector) Detect(t Tree, dir string) (*Package, bool) {
	build := t.Read(join(dir, "build.zig"))
	if build == "" || above(t, dir, "build.zig") {
		return nil, false
	}
	p := &Package{Languages: []string{"zig"}, PackageManagers: []string{"zig"}, Image: "python", Formatters: []string{"zig fmt"}}
	version := ""
	if m := zigVersion.FindStringSubmatch(t.Read(join(dir, "build.zig.zon"))); m != nil {
		p.VersionFiles = map[string]string{"build.zig.zon": m[1] + m[2]}
		if version = "~=" + m[1]; m[2] != "" {
			version = ""
			p.Warnings = append(p.Warnings, "build.zig.zon asks for Zig "+m[1]+m[2]+", which PyPI lacks: the newest release is used")
		}
	}
	// Zig has no official image, but it publishes itself on PyPI.
	p.Install = "python3 -m venv .zig-venv && .zig-venv/bin/pip install --quiet --disable-pip-version-check 'ziglang" + version + "' && .zig-venv/bin/python -m ziglang build --fetch"
	paths := []string{"**/*.zig", "**/*.zon"}
	p.Checks = []Check{{Name: "format", Kind: KindFormat, Run: ".zig-venv/bin/python -m ziglang fmt --check --exclude .zig-venv .", Tiers: pc, Paths: paths}}
	if zigTests.MatchString(build) {
		p.TestFrameworks = []string{"zig test"}
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: ".zig-venv/bin/python -m ziglang build test --summary all", Tiers: pp, Paths: paths})
	} else {
		p.Checks = append(p.Checks, Check{Name: "build", Kind: KindBuild, Run: ".zig-venv/bin/python -m ziglang build", Tiers: pp, Paths: paths})
	}
	return p, true
}

// ---------- OCaml ----------

type ocamlDetector struct{}

func (ocamlDetector) Name() string { return "ocaml" }

var (
	ocamlName          = regexp.MustCompile(`(?m)^\s*\(name\s+([\w.-]+)\)`)
	ocamlformatVersion = regexp.MustCompile(`(?m)^\s*version\s*=\s*([\w.]+)\s*$`)
)

func (ocamlDetector) Detect(t Tree, dir string) (*Package, bool) {
	project := t.Read(join(dir, "dune-project"))
	if project == "" || above(t, dir, "dune-project") {
		return nil, false
	}
	p := &Package{Languages: []string{"ocaml"}, PackageManagers: []string{"opam"}, Image: "ocaml", TestFrameworks: []string{"dune test"}}
	if m := ocamlName.FindStringSubmatch(project); m != nil {
		p.Name = m[1]
	}
	files := t.Glob(dir, "*.opam")
	if p.Name == "" && len(files) > 0 {
		p.Name = strings.TrimSuffix(path.Base(files[0]), ".opam")
	}
	// A switch of the project's own, in opam's folder and not in the project's, so that it is
	// there again at the next run: its compiler takes minutes to build.
	name := "probaci-" + slug(cmp.Or(p.Name, "project")+"/"+dir)
	in := "opam exec --switch=" + name + " -- "
	tools := "dune"
	paths := []string{"**/*.ml", "**/*.mli", "**/dune", "dune-project", "*.opam"}
	if t.Exists(join(dir, ".ocamlformat")) {
		tools += " ocamlformat"
		if m := ocamlformatVersion.FindStringSubmatch(t.Read(join(dir, ".ocamlformat"))); m != nil {
			tools += "." + m[1]
		}
		p.Formatters = []string{"ocamlformat"}
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: in + "dune build @fmt", Tiers: pp, Paths: append(paths, ".ocamlformat")})
	}
	// The compiler of the image is in the home folder of its own user, which a job is not.
	p.Install = "opam init --bare --no-setup --disable-sandboxing --yes >/dev/null && { opam switch list --short | grep -qx " + name + " || opam switch create " + name + " ocaml-base-compiler.5.3.0 --yes; } && opam install --switch=" + name + " --yes " + tools
	if len(files) > 0 {
		p.Install += " && opam install --switch=" + name + " --yes . --deps-only --with-test"
	}
	p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: in + "dune build @default @runtest", Tiers: pp, Paths: paths})
	p.Services = servicesIn(t, dir, project)
	return p, true
}

// ---------- Lua ----------

type luaDetector struct{}

func (luaDetector) Name() string { return "lua" }

var (
	luaVersion = regexp.MustCompile(`["']lua\s*(?:==|~>)\s*(5\.\d)`)
	rockName   = regexp.MustCompile(`^\w[\w.-]*$`) // it goes into a command
)

func (luaDetector) Detect(t Tree, dir string) (*Package, bool) {
	specs := t.Glob(dir, "*.rockspec")
	check, tests := t.Exists(join(dir, ".luacheckrc")), t.Exists(join(dir, ".busted")) || len(t.below(join(dir, "spec"), "*_spec.lua")) > 0
	if len(specs) == 0 && !check && !tests {
		return nil, false
	}
	p := &Package{Languages: []string{"lua"}, PackageManagers: []string{"luarocks"}, Image: "python-full"}
	version, rocks := "5.4", ""
	if len(specs) > 0 {
		spec := t.Read(specs[0])
		if m := luaVersion.FindStringSubmatch(spec); m != nil {
			version = m[1]
		}
		if name := path.Base(specs[0]); rockName.MatchString(name) {
			rocks = " && .lua/bin/luarocks install --only-deps " + name
		}
		p.Services = servicesIn(t, dir, spec)
	}
	paths := []string{"**/*.lua", "*.rockspec", ".luacheckrc", ".busted"}
	if check {
		p.Linters, rocks = []string{"luacheck"}, rocks+" && .lua/bin/luarocks install luacheck"
		p.Checks = append(p.Checks, Check{Name: "luacheck", Kind: KindLint, Run: ".lua/bin/luacheck . --exclude-files .lua .lua-venv --formatter plain --codes", Tiers: pc, Paths: paths})
	}
	if tests {
		p.TestFrameworks, rocks = []string{"busted"}, rocks+" && .lua/bin/luarocks install busted"
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: ".lua/bin/busted --output=junit -Xoutput " + junitOut, JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Paths: paths})
	}
	p.Install = "python3 -m venv .lua-venv && .lua-venv/bin/pip install --quiet --disable-pip-version-check hererocks && .lua-venv/bin/hererocks .lua --lua " + version + " --luarocks latest" + rocks
	return p, true
}

// ---------- Nim ----------

type nimDetector struct{}

func (nimDetector) Name() string { return "nim" }

func (nimDetector) Detect(t Tree, dir string) (*Package, bool) {
	files := t.Glob(dir, "*.nimble")
	if len(files) == 0 {
		return nil, false
	}
	p := &Package{Languages: []string{"nim"}, PackageManagers: []string{"nimble"}, Image: "nim", Install: "nimble --accept --noColor --useSystemNim install --depsOnly"}
	if t.Exists(join(dir, "nimble.lock")) {
		p.Lockfiles = []string{"nimble.lock"}
	}
	paths := []string{"**/*.nim", "**/*.nims", "**/*.cfg", "*.nimble", "nimble.lock"}
	if nimble := t.Read(files[0]); len(t.Glob(join(dir, "tests"), "t*.nim")) > 0 || strings.Contains(nimble, "task test") {
		p.TestFrameworks = []string{"nimble test"}
		p.Checks = []Check{{Name: "test", Kind: KindTest, Run: "nimble --accept --noColor --useSystemNim --offline test", Tiers: pp, Paths: paths}}
		p.Services = servicesIn(t, dir, nimble)
	} else {
		p.Checks = []Check{{Name: "build", Kind: KindBuild, Run: "nimble --accept --noColor --useSystemNim --offline build", Tiers: pp, Paths: paths}}
	}
	return p, true
}

// ---------- Meson ----------

type mesonDetector struct{}

func (mesonDetector) Name() string { return "meson" }

var (
	mesonProject = regexp.MustCompile(`(?m)^\s*project\s*\(`)
	mesonTests   = regexp.MustCompile(`(?m)^\s*test\s*\(`)
)

func (mesonDetector) Detect(t Tree, dir string) (*Package, bool) {
	build := t.Read(join(dir, "meson.build"))
	if !mesonProject.MatchString(build) || above(t, dir, "meson.build") {
		return nil, false
	}
	p := &Package{Languages: []string{"c++"}, PackageManagers: []string{"meson"}, Image: "python-full",
		Install: "python3 -m venv .meson-venv && .meson-venv/bin/pip install --quiet --disable-pip-version-check meson ninja"}
	if len(t.Glob(join(dir, "subprojects"), "*.wrap")) > 0 {
		p.Install += " && .meson-venv/bin/meson subprojects download"
	}
	paths := []string{"**/*.c", "**/*.cc", "**/*.cpp", "**/*.cxx", "**/*.h", "**/*.hpp", "**/meson.build", "**/meson_options.txt", "**/meson.options", "**/*.wrap"}
	const configure = `export PATH="$PWD/.meson-venv/bin:$PATH" && meson setup build && `
	for _, f := range t.below(dir, "meson.build") {
		if mesonTests.MatchString(t.Read(f)) {
			p.TestFrameworks = []string{"meson test"}
		}
	}
	if len(p.TestFrameworks) > 0 {
		p.Checks = []Check{{Name: "test", Kind: KindTest, Run: configure + "meson test -C build --print-errorlogs", JUnit: "build/meson-logs/testlog.junit.xml", Tiers: pp, Paths: paths}}
	} else {
		p.Checks = []Check{{Name: "build", Kind: KindBuild, Run: configure + "meson compile -C build", Tiers: pp, Paths: paths}}
	}
	return p, true
}

// ---------- PowerShell ----------

type powershellDetector struct{}

func (powershellDetector) Name() string { return "powershell" }

// powershellIn says what of PowerShell a folder has: settings of its linter, a module, tests.
func powershellIn(t Tree, dir string) (settings, module, tests bool) {
	const file = "PSScriptAnalyzerSettings.psd1"
	settings = t.Exists(join(dir, file))
	module = slices.ContainsFunc(append(t.Glob(dir, "*.psd1"), t.Glob(dir, "*.psm1")...), func(f string) bool { return path.Base(f) != file })
	tests = len(t.Glob(dir, "*.Tests.ps1")) > 0
	for _, d := range []string{"tests", "Tests", "test", "Test"} {
		tests = tests || len(t.below(join(dir, d), "*.Tests.ps1")) > 0
	}
	return settings, module, tests
}

func (powershellDetector) Detect(t Tree, dir string) (*Package, bool) {
	settings, module, tests := powershellIn(t, dir)
	if !settings && !module && !tests {
		return nil, false
	}
	for up := dir; up != "." && up != ""; {
		up = path.Dir(up)
		if s, m, tt := powershellIn(t, up); s || m || tt {
			return nil, false // its checks read this folder too
		}
	}
	const modules = `$ErrorActionPreference = "Stop"; $env:PSModulePath = "$PWD/.psmodules" + [IO.Path]::PathSeparator + $env:PSModulePath; `
	p := &Package{Languages: []string{"powershell"}, PackageManagers: []string{"psresourceget"}, Image: "dotnet", Linters: []string{"psscriptanalyzer"},
		Install: `pwsh -NoProfile -Command '$ErrorActionPreference = "Stop"; New-Item -ItemType Directory -Force .psmodules | Out-Null; Save-PSResource Pester, PSScriptAnalyzer -Path .psmodules -TrustRepository'`}
	paths := []string{"**/*.ps1", "**/*.psm1", "**/*.psd1"}
	with := ""
	if settings {
		with = " -Settings PSScriptAnalyzerSettings.psd1"
	}
	p.Checks = []Check{{Name: "lint", Kind: KindLint, Tiers: pp, Paths: paths,
		Run: `pwsh -NoProfile -Command '` + modules + `$found = @(Get-ChildItem -Recurse -File -Include *.ps1, *.psm1, *.psd1 | Where-Object FullName -NotMatch "[\\/]\.psmodules[\\/]" | Invoke-ScriptAnalyzer -Severity Warning, Error` + with + `); $found | ForEach-Object { "{0}:{1}:{2}: {3} [{4}]" -f $_.ScriptPath, $_.Line, $_.Column, $_.Message, $_.RuleName }; exit [int]($found.Count -gt 0)'`}}
	if tests {
		p.TestFrameworks = []string{"pester"}
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Paths: paths,
			Run: `pwsh -NoProfile -Command '` + modules + `$c = New-PesterConfiguration; $c.Run.Exit = $true; $c.TestResult.Enabled = $true; $c.TestResult.OutputFormat = "JUnitXml"; $c.TestResult.OutputPath = "$env:PROBACI_OUT/junit.xml"; Invoke-Pester -Configuration $c'`})
	}
	return p, true
}

// ---------- Solidity ----------

type solidityDetector struct{}

func (solidityDetector) Name() string { return "solidity" }

func (solidityDetector) Detect(t Tree, dir string) (*Package, bool) {
	toml := t.Read(join(dir, "foundry.toml"))
	if toml == "" {
		return nil, false
	}
	// The compiler goes to the home folder, which is another one in each job.
	const forge = `HOME="$PWD/.foundry-home" forge `
	p := &Package{Languages: []string{"solidity"}, PackageManagers: []string{"forge"}, Image: "foundry", Formatters: []string{"forge fmt"}, TestFrameworks: []string{"forge test"}}
	if strings.Contains(toml, "[dependencies]") {
		p.PackageManagers = append(p.PackageManagers, "soldeer")
		p.Install += forge + "soldeer install && "
	}
	p.Install += forge + "build"
	if t.Exists(join(dir, "soldeer.lock")) {
		p.Lockfiles = []string{"soldeer.lock"}
	}
	if t.Exists(join(dir, ".gitmodules")) {
		p.Warnings = append(p.Warnings, "git submodules are not part of a run, so the job lacks what forge install put in lib: take it from Soldeer ([dependencies] in foundry.toml), or fetch it in the job's install")
	}
	paths := []string{"**/*.sol", "foundry.toml", "remappings.txt", "soldeer.lock"}
	p.Checks = []Check{
		{Name: "format", Kind: KindFormat, Run: forge + "fmt --check", Tiers: pc, Paths: paths},
		{Name: "test", Kind: KindTest, Run: forge + "test --offline --junit > " + junitOut, JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Paths: paths},
	}
	return p, true
}
