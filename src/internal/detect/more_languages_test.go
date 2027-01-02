package detect_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func only(t *testing.T, files map[string]string) *detect.Package {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, files)
	res, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packages) != 1 {
		t.Fatalf("%d packages", len(res.Packages))
	}
	return &res.Packages[0]
}

func TestTheVersionAProjectAsksForIsInstalled(t *testing.T) {
	const zon = "build.zig.zon"
	for want, files := range map[string]map[string]string{
		"'ziglang~=0.15.1'":                {"build.zig": "x", zon: `.{ .minimum_zig_version = "0.15.1" }`},
		"'ziglang'":                        {"build.zig": "x", zon: `.{ .minimum_zig_version = "0.17.0-dev.1" }`},
		"dune ocamlformat.0.27.0":          {"dune-project": "(lang dune 3.17)", ".ocamlformat": "profile = default\nversion = 0.27.0\n"},
		"--lua 5.1 ":                       {"a-1-1.rockspec": `dependencies = { "lua ~> 5.1" }`},
		"--lua 5.4 ":                       {"a-1-1.rockspec": `dependencies = { "lua >= 5.1" }`},
		"install --only-deps a-1-1.rocksp": {"a-1-1.rockspec": ""},
		"meson subprojects download":       {"meson.build": "project('a')", "subprojects/a.wrap": "x"},
		"forge soldeer install":            {"foundry.toml": "[dependencies]\n"},
	} {
		if p := only(t, files); !strings.Contains(p.Install, want) {
			t.Errorf("%q is not in %s", want, p.Install)
		}
	}
	if p := only(t, map[string]string{"build.zig": "x", zon: `.{ .minimum_zig_version = "0.17.0-dev.1" }`}); len(p.Warnings) != 1 {
		t.Errorf("%v", p.Warnings)
	}
	if p := only(t, map[string]string{"a;id.rockspec": ""}); strings.Contains(p.Install, ";") {
		t.Errorf("a name went into a command: %s", p.Install)
	}
}

func TestAFolderOfTestsIsNoPowerShellProjectOfItsOwn(t *testing.T) {
	p := only(t, map[string]string{"Shop.psm1": "", "tests/Shop.Tests.ps1": "", "PSScriptAnalyzerSettings.psd1": "@{}"})
	if p.Dir != "." || len(p.Checks) != 2 || !strings.Contains(p.Checks[0].Run, "-Settings PSScriptAnalyzerSettings.psd1") {
		t.Errorf("%+v", p)
	}
}

func TestOnlyANewPestChoosesItsTests(t *testing.T) {
	lock := func(v string) string { return `{"packages-dev": [{"name": "pestphp/pest", "version": "` + v + `"}]}` }
	for _, c := range []struct {
		asked, lock string
		new         bool
	}{
		{"^5.0", "", true}, {"^4.0 || ^5.0", "", true}, {"~5", "", true}, {"^4.5", "", false}, {"^3.5.2", "", false}, {"^4.0 || ^5.0", lock("v4.1.0"), false}, {"*", lock("v5.5.0"), true},
	} {
		files := map[string]string{"composer.json": `{"name": "acme/shop", "require-dev": {"pestphp/pest": "` + c.asked + `"}}`}
		if c.lock != "" {
			files["composer.lock"] = c.lock
		}
		p := only(t, files)
		for _, check := range p.Checks {
			if check.Name == "test" && (strings.Contains(check.TIA, "--tia") != c.new || (p.Image == "pest") != c.new || c.new && !strings.Contains(check.TIA, `/acme-shop"`)) {
				t.Errorf("%s %s: image %s, %s", c.asked, c.lock, p.Image, check.TIA)
			}
		}
	}
}

func TestAWholeRunOfPestReplaysNothing(t *testing.T) {
	lock := func(v string) string { return `{"packages-dev": [{"name": "pestphp/pest", "version": "` + v + `"}]}` }
	for _, c := range []struct {
		asked, lock string
		off         bool
	}{
		{"^5.0", "", true}, {"~5", "", true}, {"^5.0.1", "", true}, {"*", lock("v5.5.0"), true}, {"^4.0 || ^5.0", lock("v5.1.0"), true},
		// A Pest older than 5 does not know --no-tia and would fail on it.
		{"^4.0 || ^5.0", "", false}, {"^4.5", "", false}, {"^4.0 || ^5.0", lock("v4.1.0"), false},
	} {
		files := map[string]string{"composer.json": `{"name": "acme/shop", "require-dev": {"pestphp/pest": "` + c.asked + `"}}`}
		if c.lock != "" {
			files["composer.lock"] = c.lock
		}
		if run := check(t, *only(t, files), "test").Run; strings.Contains(run, " --no-tia ") != c.off {
			t.Errorf("%s %s: %s", c.asked, c.lock, run)
		}
	}
}

func TestChecksForToolsTheProjectUses(t *testing.T) {
	composer := `{"name": "acme/shop", "require-dev": {"shipmonk/composer-dependency-analyser": "^1.8", "pestphp/pest": "^5.0", "pestphp/pest-plugin-type-coverage": "^5.0"}, "scripts": {"types": "pest --type-coverage --compact --min=98.5"}}`
	p := only(t, map[string]string{"composer.json": composer})
	if c := check(t, *p, "dependencies"); c.Run != "vendor/bin/composer-dependency-analyser" {
		t.Error(c.Run)
	}
	if c := check(t, *p, "type-coverage"); c.Run != "vendor/bin/pest --type-coverage --min=98.5" {
		t.Error(c.Run)
	}
	for _, c := range []struct{ file, name, run string }{
		{"_typos.toml", "typos", "typos --format brief"},
		{".markdownlint.json", "markdownlint", "markdownlint-cli2@0"},
		{"lychee.toml", "links", "lychee --offline"},
	} {
		if got := check(t, *only(t, map[string]string{c.file: ""}), c.name); !strings.Contains(got.Run, c.run) || got.Image == "" || got.Network != "registry" {
			t.Errorf("%s: %+v", c.file, got)
		}
	}
}

func TestAChangeThatNoTestUsesIsNoFailureOfPest(t *testing.T) {
	t.Parallel()
	p := only(t, map[string]string{"composer.json": `{"name": "acme/shop", "require-dev": {"pestphp/pest": "^5.0"}}`})
	script := ""
	for _, c := range p.Checks {
		if c.Name == "test" {
			script = c.TIA + "\ncat \"$PROBACI_OUT/junit.xml\""
		}
	}
	for says, want := range map[string]struct {
		code int
		out  string
	}{
		"INFO No affected tests found.": {0, "<testsuites>"},
		"1 failed":                      {1, "1 failed"},
	} {
		dir := t.TempDir()
		testutil.Write(t, dir, map[string]string{"vendor/bin/pest": "#!/bin/sh\necho ' --tia  only what a change affects'\n", "src/A.php": "<?php"})
		if err := os.Chmod(filepath.Join(dir, "vendor/bin/pest"), 0o755); err != nil {
			t.Fatal(err)
		}
		bin := tools(t, map[string]string{"php": "echo '" + says + "'; exit 1"})
		if out, code := sh(t, dir, bin, script); code != want.code || !strings.Contains(out, want.out) {
			t.Errorf("%s: exit %d, %s", says, code, out)
		}
	}
}
