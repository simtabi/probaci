package detect_test

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/detect"
)

func ofPackage(p *detect.Package, name string) string {
	for _, c := range p.Checks {
		if c.Name == name {
			return c.Run
		}
	}
	return ""
}

func TestGradleRunsTheLintersAProjectApplies(t *testing.T) {
	const catalog = "gradle/libs.versions.toml"
	for name, c := range map[string]struct {
		files map[string]string
		tasks string // "" for no job
	}{
		"Kotlin":             {map[string]string{"build.gradle.kts": "plugins {\n  java\n  checkstyle\n  id(\"io.gitlab.arturbosch.detekt\") version \"1\"\n}"}, "detekt checkstyleMain checkstyleTest"},
		"Groovy":             {map[string]string{"build.gradle": "plugins {\n  id 'checkstyle'\n  id 'com.diffplug.spotless' version '8'\n}", "gradlew": "x"}, "spotlessCheck checkstyleMain checkstyleTest"},
		"the old way":        {map[string]string{"build.gradle": "apply plugin: 'org.jlleitschuh.gradle.ktlint'"}, "ktlintCheck"},
		"a catalog":          {map[string]string{"build.gradle.kts": "plugins { alias(libs.plugins.lint.kt) }", catalog: "[versions]\nx = \"1:2\"\n[plugins]\nlint-kt = { id = \"org.jmailen.kotlinter\", version = \"5\" }\n"}, "lintKotlin"},
		"a short catalog":    {map[string]string{"build.gradle.kts": "plugins { alias(libs.plugins.detekt) }", catalog: "[plugins]\ndetekt = \"dev.detekt:2.0\"\n"}, "detekt"},
		"named, not applied": {map[string]string{"build.gradle.kts": "plugins { id(\"dev.detekt\") version \"2\" apply false }\n// id(\"com.diffplug.spotless\")\nplugins.withId(\"org.jmailen.kotlinter\") {}\ncheckstyle {\n}"}, ""},
		"only in a catalog":  {map[string]string{"build.gradle.kts": "plugins { java }", catalog: "[plugins]\ndetekt = \"dev.detekt:2.0\"\n"}, ""},
		"a longer alias":     {map[string]string{"build.gradle.kts": "plugins { alias(libs.plugins.detekt.mine) }", catalog: "[plugins]\ndetekt = \"dev.detekt:2.0\"\n"}, ""},
		"SpotBugs":           {map[string]string{"build.gradle": "plugins { id 'com.github.spotbugs' version '6' }"}, ""},
		"Android":            {map[string]string{"build.gradle": "plugins {\nid 'com.android.library'\nid 'checkstyle'\n}"}, ""},
	} {
		want := ""
		if c.tasks != "" {
			want = "gradle --no-daemon --continue " + c.tasks
			if _, ok := c.files["gradlew"]; ok {
				want = "./gradlew" + strings.TrimPrefix(want, "gradle")
			}
		}
		if got := ofPackage(only(t, c.files), "lint"); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if p := only(t, map[string]string{"build.gradle": "plugins { id 'com.github.spotbugs' version '6' }"}); !has(p.Linters, "spotbugs") {
		t.Errorf("%v", p.Linters)
	}
	p := only(t, map[string]string{"build.gradle": "plugins { id 'com.diffplug.spotless' version '8' }\nspotless { ratchetFrom 'origin/main' }"})
	if ofPackage(p, "lint") != "" || !strings.Contains(strings.Join(p.Warnings, " "), "ratchetFrom") {
		t.Errorf("a job has no history to compare with: %+v", p)
	}
}

func TestALinterOfAModuleRunsFromTheRoot(t *testing.T) {
	_, jobs := generated(t, map[string]string{"settings.gradle.kts": "include(\"app\")", "build.gradle.kts": "plugins { id(\"dev.detekt\") apply false }", "app/build.gradle.kts": "plugins { id(\"dev.detekt\") }"})
	var got []string
	for _, j := range jobs {
		if strings.Contains(j.Run, "detekt") {
			got = append(got, j.Dir+" "+j.Run)
		}
	}
	if len(got) != 1 || strings.TrimLeft(got[0], ". ") != "gradle --no-daemon --continue detekt" {
		t.Errorf("%q", got)
	}
}

func TestMavenRunsTheLintersThatNoPhaseRuns(t *testing.T) {
	plugin := func(name, more string) map[string]string {
		return map[string]string{"pom.xml": "<project><build><plugins><plugin><artifactId>" + name + "</artifactId>" + more + "</plugin></plugins></build></project>"}
	}
	const rules, phase = "<configuration><configLocation>c.xml</configLocation></configuration>", "<executions><execution><goals><goal>check</goal></goals></execution></executions>"
	for name, c := range map[string]struct {
		files     map[string]string
		job, want string
	}{
		"Checkstyle":              {plugin("maven-checkstyle-plugin", rules), "checkstyle", "mvn -B -q checkstyle:check"},
		"Checkstyle, no rules":    {plugin("maven-checkstyle-plugin", ""), "checkstyle", ""},
		"Checkstyle in a phase":   {plugin("maven-checkstyle-plugin", rules+phase), "checkstyle", ""},
		"SpotBugs":                {plugin("spotbugs-maven-plugin", ""), "spotbugs", "mvn -B -q compile spotbugs:check"},
		"Spotless":                {plugin("spotless-maven-plugin", ""), "spotless", "mvn -B -q spotless:check"},
		"Spotless, with a branch": {plugin("spotless-maven-plugin", "<configuration><ratchetFrom>origin/main</ratchetFrom></configuration>"), "spotless", ""},
		"ktlint":                  {plugin("ktlint-maven-plugin", ""), "ktlint", "mvn -B -q ktlint:check"},
		"detekt":                  {plugin("detekt-maven-plugin", ""), "detekt", "mvn -B -q detekt:check"},
	} {
		if got := ofPackage(only(t, c.files), c.job); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	files := plugin("spotbugs-maven-plugin", "")
	files["mvnw"] = "x"
	if got := ofPackage(only(t, files), "spotbugs"); got != "./mvnw -B -q compile spotbugs:check" {
		t.Errorf("with a wrapper: %q", got)
	}
}

func TestNextestAndCargoDenyRunWhereAProjectSetsThemUp(t *testing.T) {
	p := only(t, map[string]string{"Cargo.toml": "[package]\nname = \"x\"\n", "Cargo.lock": ""})
	if !strings.HasPrefix(ofPackage(p, "test"), "cargo test") || ofPackage(p, "deny") != "" || strings.Contains(p.Install, "nextest") {
		t.Errorf("neither is set up: %+v", p)
	}
	for text, want := range map[string]string{
		"": "$PROBACI_OUT/junit.xml",
		"[profile.ci.junit]\npath = \"ci.xml\"\n":                             reportFile,
		"[profile.default.junit]\npath = \"j.xml\"\n":                         "target/nextest/default/j.xml",
		"[profile.default.junit] # x\n# y\nreport-name = \"a\"\npath = \"j\"": "target/nextest/default/j",
	} {
		p = only(t, map[string]string{"Cargo.toml": "[package]\nname = \"x\"\n", "Cargo.lock": "", ".config/nextest.toml": text, "deny.toml": ""})
		if c := check(t, *p, "test"); !strings.Contains(c.Run, "cargo nextest run --workspace") || c.JUnit != want || c.Network != "" {
			t.Errorf("%q: %+v", text, c)
		}
	}
	if !strings.Contains(p.Install, "cargo fetch --locked && ") || !strings.Contains(p.Install, "cargo-nextest@") {
		t.Errorf("%q", p.Install)
	}
	if c := check(t, *p, "deny"); !strings.HasSuffix(c.Run, "\ncargo deny check") || c.Image != "rust-git" || c.Network != "registry" {
		t.Errorf("%+v", c)
	}
}

func TestToxAndNoxRunInTheFullTierOnly(t *testing.T) {
	const pyproject = "[project]\nname = \"x\"\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  bool
	}{
		"tox.ini":             {map[string]string{"tox.ini": "[tox]\nenv_list = py3\n"}, true},
		"only environments":   {map[string]string{"tox.ini": "[testenv:lint]\n"}, true},
		"settings of flake8":  {map[string]string{"tox.ini": "[flake8]\nmax-line-length = 90\n"}, false},
		"setup.cfg":           {map[string]string{"setup.cfg": "[tox:tox]\n"}, true},
		"setup.cfg, no tox":   {map[string]string{"setup.cfg": "[metadata]\n"}, false},
		"pyproject.toml":      {map[string]string{"pyproject.toml": pyproject + "[tool.tox]\n"}, true},
		"a table of its own":  {map[string]string{"pyproject.toml": pyproject + "[tool.tox.env.lint]\n"}, true},
		"tox.toml":            {map[string]string{"tox.toml": ""}, true},
		"another tool's name": {map[string]string{"pyproject.toml": pyproject + "[tool.toxic]\n"}, false},
	} {
		if _, ok := c.files["pyproject.toml"]; !ok {
			c.files["pyproject.toml"] = pyproject
		}
		if got := ofPackage(only(t, c.files), "tox"); (got == "tox run --skip-missing-interpreters true") != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	p := only(t, map[string]string{"pyproject.toml": pyproject, "noxfile.py": ""})
	if c := check(t, *p, "nox"); c.Run != "nox --no-error-on-missing-interpreters" || len(c.Tiers) != 1 || c.Tiers[0] != detect.TierFull || c.Network != "registry" || c.Image != "python" {
		t.Errorf("%+v", c)
	}
}

func TestInfectionRunsWhereItIsSetUp(t *testing.T) {
	const both = `{"require-dev":{"phpunit/phpunit":"^12","infection/infection":"^0.31"}}`
	p := only(t, map[string]string{"composer.json": both, "infection.json5": "{}"})
	if c := check(t, *p, "mutation"); !strings.Contains(c.Run, "vendor/bin/infection") || len(c.Tiers) != 1 || c.Tiers[0] != detect.TierFull || p.Image != "pest" {
		t.Errorf("%+v in %s", c, p.Image)
	}
	for name, files := range map[string]map[string]string{
		"no settings":  {"composer.json": both},
		"not required": {"composer.json": `{"require-dev":{"phpunit/phpunit":"^12"}}`, "infection.json5": "{}"},
		"no tests":     {"composer.json": `{"require-dev":{"infection/infection":"^0.31"}}`, "infection.json5": "{}"},
	} {
		if p := only(t, files); ofPackage(p, "mutation") != "" || p.Image != "composer" {
			t.Errorf("%s: %+v", name, p)
		}
	}
}
