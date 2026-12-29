package detect_test

import (
	"strings"
	"testing"
)

const reportFile = "$PROBACI_OUT/junit.xml"

// A test script gets a report when it is one call of a runner that can write one. Any
// other runs as it is, since a job whose report is missing fails.
func TestTestScriptsThatCanReport(t *testing.T) {
	const node = `--test --test-reporter=spec --test-reporter-destination=stdout --test-reporter=junit --test-reporter-destination="$PROBACI_OUT/junit.xml"`
	for name, c := range map[string]struct{ lock, scripts, run, junit, framework string }{
		"bun":                {"bun.lock", `"test":"bun test"`, `bun run test --reporter=junit --reporter-outfile="$PROBACI_OUT/junit.xml"`, reportFile, "bun:test"},
		"bun, a folder":      {"bun.lock", `"test":"bun test src"`, `bun run test --reporter=junit --reporter-outfile="$PROBACI_OUT/junit.xml"`, reportFile, "bun:test"},
		"bun, two commands":  {"bun.lock", `"test":"bun test && echo ok"`, "bun run test", "", ""},
		"bun, its own":       {"bun.lock", `"test":"bun test --reporter=dots"`, "bun run test", "", "bun:test"},
		"node":               {"package-lock.json", `"test":"node --test"`, "node " + node, reportFile, "node:test"},
		"node, options":      {"package-lock.json", `"test":"node --import tsx --test test/*.ts"`, "node --import tsx " + node + " test/*.ts", reportFile, "node:test"},
		"node, a hook":       {"package-lock.json", `"test":"node --test","pretest":"tsc"`, "npm run test", "", "node:test"},
		"node, only a name":  {"package-lock.json", `"test":"node --test-only a.js"`, "npm run test", "", ""},
		"playwright by npm":  {"package-lock.json", `"test":"playwright test"`, `PLAYWRIGHT_JUNIT_OUTPUT_FILE="$PROBACI_OUT/junit.xml" npm run test -- --reporter=list,junit`, reportFile, ""},
		"playwright by pnpm": {"pnpm-lock.yaml", `"test":"playwright test"`, `PLAYWRIGHT_JUNIT_OUTPUT_FILE="$PROBACI_OUT/junit.xml" pnpm run test --reporter=list,junit`, reportFile, ""},
	} {
		_, p := project(t, "node", map[string]string{"package.json": `{"scripts":{` + c.scripts + `}}`, c.lock: "{}"})
		got := check(t, p, "test")
		if strings.TrimSpace(got.Run) != c.run || got.JUnit != c.junit {
			t.Errorf("%s: %q, report %q, want %q", name, got.Run, got.JUnit, c.run)
		}
		if c.framework != "" && !has(p.TestFrameworks, c.framework) {
			t.Errorf("%s: %v", name, p.TestFrameworks)
		}
	}
	_, p := project(t, "node", map[string]string{"package.json": `{"scripts":{"test:e2e":"playwright test"},"devDependencies":{"@playwright/test":"1"}}`, "package-lock.json": "{}"})
	if c := check(t, p, "e2e"); c.JUnit != reportFile {
		t.Errorf("%+v", c)
	}
}

func TestDotnetReportsOnlyWhereATestProjectKnowsHow(t *testing.T) {
	const test = `<Project Sdk="Microsoft.NET.Sdk"><ItemGroup><PackageReference Include="Microsoft.NET.Test.Sdk" Version="17.*" /><PackageReference Include="Npgsql" Version="9.*" /></ItemGroup></Project>`
	for name, c := range map[string]struct {
		files map[string]string
		trx   bool
	}{
		"one project":             {map[string]string{"a.csproj": test}, true},
		"a solution":              {map[string]string{"a.slnx": `<Project Path="t/t.vbproj" />`, "t/t.vbproj": test}, true},
		"not in the solution":     {map[string]string{"a.slnx": "<Solution/>", "t/t.csproj": test}, false},
		"no tests":                {map[string]string{"a.csproj": "<Project/>"}, false},
		"two projects":            {map[string]string{"a.csproj": test, "b.csproj": test}, false},
		"the other test platform": {map[string]string{"a.csproj": test, "global.json": `{"test":{"runner":"Microsoft.Testing.Platform"}}`}, false},
	} {
		_, p := project(t, "dotnet", c.files)
		got := check(t, p, "test")
		if strings.Contains(got.Run, "--logger trx") != c.trx || (got.JUnit == "$PROBACI_OUT/*.trx") != c.trx {
			t.Errorf("%s: %+v", name, got)
		}
		if name == "one project" && !has(p.Services, "postgres") {
			t.Errorf("its database: %v", p.Services)
		}
	}
	if _, p := project(t, "dotnet", map[string]string{"a.vbproj": test}); !has(p.Languages, "visualbasic") {
		t.Errorf("%v", p.Languages)
	}
}

func TestEveryKnownLinterRuns(t *testing.T) {
	for dep, want := range map[string]string{
		"oxlint": "npx --no-install oxlint --format=unix --ignore-pattern node_modules .", "xo": "npx --no-install xo", "standard": "npx --no-install standard",
	} {
		_, p := project(t, "node", map[string]string{"package.json": `{"devDependencies":{"` + dep + `":"1"}}`, "package-lock.json": "{}"})
		if c := check(t, p, "lint"); c.Run != want {
			t.Errorf("%s: %q", dep, c.Run)
		}
	}
	_, p := project(t, "node", map[string]string{"package.json": `{"devDependencies":{"oxlint":"1","eslint":"9"}}`, "package-lock.json": "{}"})
	if c := check(t, p, "lint"); !strings.Contains(c.Run, "eslint") {
		t.Errorf("beside ESLint: %q", c.Run)
	}
}

func TestLockFilesOfOtherLanguagesAreAudited(t *testing.T) {
	for eco, c := range map[string]struct{ manifest, text, lock string }{
		"swift":  {"Package.swift", `.package(url: "https://github.com/vapor/postgres-nio", from: "1.0.0")`, "Package.resolved"},
		"dart":   {"pubspec.yaml", "name: x\ndependencies:\n  postgres: ^3.0.0\n", "pubspec.lock"},
		"elixir": {"mix.exs", "{:postgrex, \"~> 0.19\"}, {:x, :postgres}", "mix.lock"},
	} {
		_, p := project(t, eco, map[string]string{c.manifest: c.text, c.lock: "{}"})
		if got := check(t, p, "audit"); !strings.HasSuffix(got.Run, " "+c.lock) || got.Tool != "trivy" || got.Image != "tools" {
			t.Errorf("%s: %+v", eco, got)
		}
		if !has(p.Services, "postgres") {
			t.Errorf("%s: its database: %v", eco, p.Services)
		}
		if _, p = project(t, eco, map[string]string{c.manifest: c.text}); hasCheck(p, "audit") {
			t.Errorf("%s: an audit without a lock file", eco)
		}
	}
	_, p := project(t, "swift", map[string]string{"Package.swift": `.package(url: "x", from: "1.0.0")`, "Package.resolved": "{}"})
	if p.Install != "swift package --force-resolved-versions resolve" {
		t.Errorf("%q", p.Install)
	}
	if _, p = project(t, "swift", map[string]string{"Package.swift": "let package = Package(name: \"x\")"}); p.Install != "" {
		t.Errorf("nothing to install: %q", p.Install)
	}
}

func TestDotnetOnTheOtherPlatformReportsWhereEveryProjectCan(t *testing.T) {
	const global = `{"test": {"runner": "Microsoft.Testing.Platform"}} // since .NET 10`
	ref := func(name string) string {
		return `<Project Sdk="Microsoft.NET.Sdk"><ItemGroup><PackageReference Include="` + name + `" Version="4.*" /></ItemGroup></Project>`
	}
	for name, c := range map[string]struct {
		files  map[string]string
		option string
	}{
		"MSTest":               {map[string]string{"a.csproj": ref("MSTest")}, "--report-trx"},
		"its SDK":              {map[string]string{"a.csproj": `<Project Sdk="MSTest.Sdk/4.5.3" />`}, "--report-trx"},
		"TUnit, in a solution": {map[string]string{"a.slnx": "", "t/a.csproj": ref("TUnit"), "src/b.csproj": ref("Npgsql")}, "--report-trx"},
		"xunit":                {map[string]string{"a.csproj": ref("xunit.v3.mtp-v2")}, "--report-xunit-trx"},
		"NUnit, without it":    {map[string]string{"a.csproj": ref("NUnit")}, ""},
		"NUnit, for all":       {map[string]string{"a.csproj": ref("NUnit"), "Directory.Build.props": ref("Microsoft.Testing.Extensions.TrxReport")}, "--report-trx"},
		"only a version":       {map[string]string{"a.csproj": ref("NUnit"), "Directory.Packages.props": `<PackageVersion Include="Microsoft.Testing.Extensions.TrxReport" Version="2.5.3" />`}, ""},
		"two that differ":      {map[string]string{"a.slnx": "", "t/a.csproj": ref("TUnit"), "u/b.csproj": ref("xunit.v3")}, ""},
		"a smaller profile":    {map[string]string{"a.csproj": `<Project Sdk="MSTest.Sdk/4.5.3"><TestingExtensionsProfile>None</TestingExtensionsProfile></Project>`}, ""},
	} {
		c.files["global.json"] = global
		_, p := project(t, "dotnet", c.files)
		want, junit := "dotnet test --no-restore", ""
		if c.option != "" {
			want, junit = want+" "+c.option+` --results-directory "$PROBACI_OUT/tests"`, "$PROBACI_OUT/tests/*.trx"
		}
		if got := check(t, p, "test"); got.Run != want || got.JUnit != junit {
			t.Errorf("%s: %q, %q", name, got.Run, got.JUnit)
		}
	}
}

func TestDotnetNamesEachOfSeveralProjects(t *testing.T) {
	const test = `<Project Sdk="Microsoft.NET.Sdk"><ItemGroup><PackageReference Include="Microsoft.NET.Test.Sdk" Version="17.*" /></ItemGroup></Project>`
	bin := tools(t, map[string]string{"dotnet": `echo "[$*]"; case "$*" in (*a.csproj*) exit 1 ;; esac`})
	dir, p := project(t, "dotnet", map[string]string{"a.csproj": test, "b c.csproj": test})
	for _, name := range []string{"format", "build", "test"} {
		out, code := sh(t, dir, bin, check(t, p, name).Run)
		if code == 0 || !strings.Contains(out, "a.csproj ") || !strings.Contains(out, "b c.csproj ") {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
	if out, code := sh(t, dir, bin, p.Install+" && echo installed"); code == 0 || strings.Contains(out, "installed") {
		t.Errorf("a failed restore: %s", out)
	}
	if c := check(t, p, "test"); !strings.Contains(c.Run, "--logger=trx") || c.JUnit != "$PROBACI_OUT/tests/*.trx" {
		t.Errorf("%+v", c)
	}
	if out, code := sh(t, dir, tools(t, map[string]string{"dotnet": `echo "[$*]"; echo '   > Old.Package 1.0'`}), check(t, p, "audit").Run); code != 1 || !strings.Contains(out, "[list b c.csproj package ") {
		t.Errorf("exit %d: %s", code, out)
	}
	// The other platform takes the name after an option.
	_, p = project(t, "dotnet", map[string]string{"a.csproj": `<Project Sdk="MSTest.Sdk/4.5.3" />`, "b.csproj": `<Project Sdk="MSTest.Sdk/4.5.3" />`, "global.json": `{"test":{"runner":"Microsoft.Testing.Platform"}}`})
	if c := check(t, p, "test"); !strings.Contains(c.Run, `dotnet test --project "$target" --no-restore --report-trx`) {
		t.Errorf("%s", c.Run)
	}
	// One solution in both formats is one, and is named where a project is beside it.
	_, p = project(t, "dotnet", map[string]string{"a.sln": "x", "a.slnx": "x", "a.csproj": test})
	if c := check(t, p, "build"); c.Run != "dotnet build a.slnx --no-restore" {
		t.Errorf("%s", c.Run)
	}
}
