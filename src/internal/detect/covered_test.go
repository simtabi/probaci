package detect_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// jobsIn lists the jobs of a folder.
func jobsIn(t *testing.T, files map[string]string, dir string) []string {
	t.Helper()
	_, jobs := generated(t, files)
	var out []string
	for name, j := range jobs {
		if j.Dir == dir && j.Run != "" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func TestTheRootOfABuildCoversItsModules(t *testing.T) {
	t.Parallel()
	parent := "<project><packaging>pom</packaging><modules><module>core</module><module>web/app</module><!-- <module>tool</module> --></modules><profiles><profile><modules><module>it</module></modules></profile></profiles></project>"
	for name, c := range map[string]struct {
		files        map[string]string
		covered      string
		run, reports string
		other        string // a folder that is no module
	}{
		"maven":       {map[string]string{"pom.xml": parent, "mvnw": "", "it/pom.xml": "<project/>", "core/pom.xml": "<project/>", "web/app/pom.xml": "<artifactId>postgresql</artifactId>", "tool/pom.xml": "<project/>"}, "web/app", "./mvnw -B verify", "**/target/surefire-reports/*.xml", "tool"},
		"gradle":      {map[string]string{"settings.gradle.kts": "// include(\"tool\")\n/* include(\":tool\") */\nincludeGroupByRegex(\"com\\\\.android.*\")\ninclude(\":core\", \":web:app\")\nincludeBuild(\"tool\")\n", "gradlew": "", "core/build.gradle.kts": "x", "web/app/build.gradle.kts": "x", "tool/build.gradle.kts": "x"}, "web/app", "./gradlew --no-daemon check", "**/build/test-results/test/*.xml", "tool"},
		"gradle, old": {map[string]string{"settings.gradle": "include 'core',\n  'web:app'\n", "build.gradle": "x", "core/build.gradle": "x", "web/app/build.gradle": "x", "tool/build.gradle": "x"}, "web/app", "gradle --no-daemon check", "**/build/test-results/test/*.xml", "tool"},
		"cargo":       {map[string]string{"Cargo.toml": "[workspace]\nmembers = [\n  \"core\", # one\n  \"web/*\",\n]\nexclude = [\"web/old\"]\n", "core/Cargo.toml": "[package]\nname = \"core\"\n", "web/app/Cargo.toml": "[package]\nname = \"app\"\n", "web/old/Cargo.toml": "[package]\nname = \"old\"\n"}, "web/app", "cargo test --workspace --no-fail-fast", "", "web/old"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, dir := range []string{"core", c.covered} {
				if got := jobsIn(t, c.files, dir); len(got) != 0 {
					t.Errorf("%s is checked twice: %v", dir, got)
				}
			}
			if got := jobsIn(t, c.files, c.other); len(got) == 0 {
				t.Errorf("%s belongs to no build and has no jobs", c.other)
			}
			res, jobs := generated(t, c.files)
			found := false
			for _, j := range jobs {
				if j.Dir == "" && j.Run == c.run {
					found = true
					if j.JUnit != c.reports {
						t.Errorf("reports %q", j.JUnit)
					}
					if name == "maven" && !slices.Contains(j.Services, "postgres") {
						t.Errorf("the database of a module is missing: %v", j.Services)
					}
				}
			}
			if !found {
				t.Errorf("the root does not run %q: %+v", c.run, jobs)
			}
			if !res.Monorepo || len(res.Workspaces) != 1 || len(res.Workspaces[0].Members) != 2+strings.Count(name, "gradle") {
				t.Errorf("%+v", res.Workspaces)
			}
		})
	}
}

func TestPipInstallsTheGroupsThatHoldTheTools(t *testing.T) {
	project := "[project]\nname = \"x\"\ndependencies = [\"requests\"]\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"an extra":       {map[string]string{"pyproject.toml": project + "[project.optional-dependencies]\ndocs = [\"sphinx\"]\ndev = [\n  \"uvicorn[standard]\", # a ] here\n  \"ruff>=0.5\",\n  \"pytest\",\n]\n"}, "python3 -m venv .venv && .venv/bin/pip install -e '.[dev]'"},
		"a group":        {map[string]string{"pyproject.toml": project + "[dependency-groups]\ntest = [\"pytest>=8\"]\nlint = [\"ruff\", {include-group = \"test\"}]\n"}, "python3 -m venv .venv && .venv/bin/pip install 'pip>=25.1' && .venv/bin/pip install -e . --group test --group lint"},
		"a plugin":       {map[string]string{"pyproject.toml": project + "[project.optional-dependencies]\nlint = [\"ruff\"]\ntest = [\"pytest-cov\"]\n"}, "python3 -m venv .venv && .venv/bin/pip install -e '.[lint,test]'"},
		"uv":             {map[string]string{"uv.lock": "", "pyproject.toml": project + "[project.optional-dependencies]\nlint = [\"ruff\"]\n[dependency-groups]\ndev = [\"mypy\"]\ntest = [\"pytest\"]\n"}, "uv sync --frozen --extra lint --group dev --group test"},
		"requirements":   {map[string]string{"requirements.txt": "x\n", "pyproject.toml": project + "[project.optional-dependencies]\ntest = ['pytest']\n"}, "python3 -m venv .venv && .venv/bin/pip install -r requirements.txt -e '.[test]'"},
		"neither":        {map[string]string{"pyproject.toml": project + "[tool.ruff]\nselect = [\"E\"]\n"}, "python3 -m venv .venv && .venv/bin/pip install -e ."},
		"an unsafe name": {map[string]string{"pyproject.toml": project + "[project.optional-dependencies]\n\"a'b\" = [\"ruff\"]\n"}, "python3 -m venv .venv && .venv/bin/pip install -e ."},
	} {
		_, jobs := generated(t, c.files)
		for _, j := range jobs {
			if strings.Contains(j.Run, "ruff") || strings.Contains(j.Run, "pytest") {
				if j.Install != c.want {
					t.Errorf("%s: %q", name, j.Install)
				}
			}
		}
	}
}

func TestTestsWithoutPytestRunWithUnittest(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"unittest":         {map[string]string{"setup.py": "x", "tests/test_a.py": "import unittest\n"}, "python -m unittest discover -s tests"},
		"a package":        {map[string]string{"setup.py": "x", "tests/__init__.py": "", "tests/test_a.py": "import unittest\n"}, "python -m unittest discover -s tests -t ."},
		"pytest in a test": {map[string]string{"setup.py": "x", "tests/test_a.py": "import pytest\n"}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
		"async":            {map[string]string{"setup.py": "x", "tests/test_a.py": "from unittest import IsolatedAsyncioTestCase\n"}, "python -m unittest discover -s tests"},
		"REST framework":   {map[string]string{"setup.py": "x", "tests/test_a.py": "from rest_framework.test import APITestCase\n"}, "python -m unittest discover -s tests"},
		"a folder of them": {map[string]string{"setup.py": "x", "requirements/test.txt": "pytest\n", "tests/test_a.py": "import unittest\n"}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
		"Pipfile":          {map[string]string{"setup.py": "x", "Pipfile": "[dev-packages]\npytest = \"*\"\n", "tests/test_a.py": "import unittest\n"}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
		"setup.cfg":        {map[string]string{"setup.py": "x", "setup.cfg": "[tool:pytest]\n", "tests/test_a.py": "import unittest\n"}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
		"in a folder":      {map[string]string{"setup.py": "x", "tests/test_b.py": "import unittest\n", "tests/unit/test_a.py": "import pytest\n"}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
		"functions only":   {map[string]string{"setup.py": "x", "tests/test_a.py": "def test_a(): pass\n"}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
		"a data class":     {map[string]string{"setup.py": "x", "tests/test_a.py": "class ParseTestCase:\n    pass\ndef test_a(): pass\n"}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
		"a conftest":       {map[string]string{"setup.py": "x", "tests/conftest.py": ""}, `pytest --junitxml="$PROBACI_OUT/junit.xml"`},
	} {
		if _, jobs := generated(t, c.files); !strings.HasSuffix(jobs["test"].Run, c.want) {
			t.Errorf("%s: %q", name, jobs["test"].Run)
		}
	}
}

func TestSmallGapsInDetection(t *testing.T) {
	_, jobs := generated(t, map[string]string{"package.json": `{"devDependencies":{"@biomejs/biome":"2"}}`})
	if j := jobs["lint"]; !strings.HasSuffix(j.Run, "biome lint .") {
		t.Errorf("biome: %q", j.Run)
	}
	if got := jobsIn(t, map[string]string{"setup.py": "x", "requirements/requirements-test.txt": "pytest\n"}, "requirements"); len(got) != 0 {
		t.Errorf("a folder of requirements files is a project: %v", got)
	}
	if got := jobsIn(t, map[string]string{"requirements/test.txt": "pytest\nflask\n", "app/main.py": "", "tests/test_a.py": "def test_a(): pass\n"}, ""); len(got) == 0 {
		t.Error("a project whose Python files are all in folders has no jobs")
	}
	if got := jobsIn(t, map[string]string{"a.slnx": "<Solution/>", "src/a.csproj": "<Project/>"}, "src"); len(got) != 0 {
		t.Errorf("a project under a .slnx: %v", got)
	}
	if got := jobsIn(t, map[string]string{"a.slnx": "<Solution/>"}, ""); len(got) == 0 {
		t.Error("a .slnx has no jobs")
	}
	_, jobs = generated(t, map[string]string{"Dockerfile": "FROM scratch\n", "Dockerfile.dockerignore": "x\n"})
	if _, ok := jobs["hadolint:Dockerfile"]; !ok || len(jobs["hadolint:Dockerfile.dockerignore"].Run) != 0 {
		t.Errorf("%+v", jobs)
	}
}

func TestAnyFolderNameGivesAJobName(t *testing.T) {
	files := map[string]string{}
	for _, d := range []string{"my app", "my-app", "é", "test"} {
		files[d+"/go.mod"] = "module x\n"
	}
	files["go.mod"] = "module y\n"
	_, jobs := generated(t, files) // refuses a name twice, and one the configuration does not allow
	dirs := map[string]bool{}
	for name, j := range jobs {
		if strings.HasSuffix(name, "test") || strings.Contains(name, "test-") {
			dirs[j.Dir] = true
		}
	}
	if len(dirs) != 5 {
		t.Errorf("test jobs in %v", dirs)
	}
}

// Composer's older way to write "or" is a single bar.
func TestAVersionRangeWithASingleBar(t *testing.T) {
	for declared, want := range map[string]int{"^7.3|^8.0": 0, "^7.3 || ^8.0": 0, "^7.3|^7.4": 1} {
		dir := t.TempDir()
		testutil.Write(t, dir, map[string]string{"composer.json": `{"name":"a/b","require":{"php":"` + declared + `"}}`, ".github/workflows/ci.yml": "on: push\njobs:\n  a:\n    steps:\n      - {uses: x, with: {php-version: '8.4'}}\n"})
		res, err := detect.Run(dir, detect.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := detect.VersionMismatches(res); len(got) != want {
			t.Errorf("%s: %q", declared, got)
		}
	}
}

// CI that resolves versions anew tests something nobody chose.
func TestAnInstallKeepsToTheLockFile(t *testing.T) {
	for name, c := range map[string]struct {
		files       map[string]string
		lock        string
		plain, kept string
	}{
		"cargo":   {map[string]string{"Cargo.toml": "[package]\nname = \"x\"\n"}, "Cargo.lock", "cargo fetch", "cargo fetch --locked"},
		"bundler": {map[string]string{"Gemfile": "gem 'rspec'\n"}, "Gemfile.lock", "bundle install", "BUNDLE_FROZEN=true bundle install"},
		"dotnet":  {map[string]string{"a.csproj": "<Project/>"}, "packages.lock.json", "dotnet restore", "dotnet restore --locked-mode"},
		"mix":     {map[string]string{"mix.exs": "x"}, "mix.lock", "mix deps.get", "mix deps.get --check-locked"},
		"dart":    {map[string]string{"pubspec.yaml": "name: x\n"}, "pubspec.lock", "dart pub get", "dart pub get --enforce-lockfile"},
		"poetry":  {map[string]string{"pyproject.toml": "[tool.poetry]\nname = \"x\"\n[tool.ruff]\n"}, "poetry.lock", "", "poetry check --lock && POETRY_VIRTUALENVS_IN_PROJECT=true poetry install --no-interaction"},
	} {
		has := func(want string) bool {
			_, jobs := generated(t, c.files)
			for _, j := range jobs {
				if j.Install == want {
					return true
				}
			}
			return false
		}
		if c.plain != "" && !has(c.plain) {
			t.Errorf("%s without a lock file: no %q", name, c.plain)
		}
		c.files[c.lock] = ""
		if !has(c.kept) {
			t.Errorf("%s: no %q", name, c.kept)
		}
	}
}

func TestInfrastructureOtherThanTerraform(t *testing.T) {
	for file, want := range map[string]string{"Chart.yaml": "helm-lint", "ansible.cfg": "ansible-lint", "playbook.yml": "ansible-lint", "Pulumi.yaml": ""} {
		res, jobs := generated(t, map[string]string{"deploy/" + file: "name: x\n"})
		p := find(t, res, "deploy", "infra")
		if want == "" {
			if len(p.Checks) != 0 || !slices.Contains(p.Frameworks, "pulumi") || !strings.Contains(strings.Join(p.Warnings, " "), "cloud credentials") {
				t.Errorf("%s: %+v", file, p)
			}
			continue
		}
		if j := jobs["deploy:"+want]; j.Dir != "deploy" || !strings.HasPrefix(j.Run, strings.Replace(want, "helm-", "helm ", 1)) {
			t.Errorf("%s: %+v", file, j)
		}
	}
}

// The members of an npm workspace share one node_modules, and npm ci in one of them
// deletes what the others need.
func TestNpmMembersAreInstalledFromTheirRoot(t *testing.T) {
	member := `{"scripts":{"test":"node t.js"}}`
	_, jobs := generated(t, map[string]string{
		"web/package.json": `{"workspaces":["packages/*","tool"]}`, "web/package-lock.json": "{}",
		"web/packages/a/package.json": member, "web/packages/b/package.json": member, "web/tool/package.json": member,
	})
	for dir, up := range map[string]string{"web/packages/a": "../..", "web/packages/b": "../..", "web/tool": ".."} {
		if j := jobs[dir+":test"]; j.Install != "cd "+up+" && npm ci" || j.Dir != dir {
			t.Errorf("%s: %q in %s", dir, j.Install, j.Dir)
		}
	}
}

func TestADotnetSolutionKeepsToTheLockFilesOfItsProjects(t *testing.T) {
	_, jobs := generated(t, map[string]string{"a.sln": "", "src/a/a.csproj": "<Project/>", "src/a/packages.lock.json": "{}", "src/a/obj/packages.lock.json": "{}"})
	if j := jobs["build"]; j.Install != "dotnet restore --locked-mode" {
		t.Errorf("%q", j.Install)
	}
}

func TestBundlerIsFrozenOnlyWhereLinuxIsLocked(t *testing.T) {
	for platforms, frozen := range map[string]bool{
		"  ruby\n": true, "  aarch64-linux\n  arm64-darwin-24\n  x86_64-linux\n": true, "  aarch64-linux-gnu\n  x86_64-linux-gnu\n": true,
		"  arm64-darwin-24\n  x86_64-linux\n": false,
	} {
		_, p := project(t, "ruby", map[string]string{"Gemfile": "gem 'rspec'\n", "Gemfile.lock": "GEM\n  specs:\n\nPLATFORMS\n" + platforms + "\nDEPENDENCIES\n  rspec\n"})
		if got := strings.HasPrefix(p.Install, "BUNDLE_FROZEN=true "); got != frozen || (len(p.Warnings) == 0) != frozen {
			t.Errorf("%q: %q, %q", platforms, p.Install, p.Warnings)
		}
	}
}

func TestGradleFoldersAboveAModuleAndEmptySettings(t *testing.T) {
	if got := jobsIn(t, map[string]string{"settings.gradle": "include ':libs:core'\n", "libs/build.gradle": "x", "libs/core/build.gradle": "x"}, "libs"); len(got) != 0 {
		t.Errorf("libs is a project of the build: %v", got)
	}
	if got := jobsIn(t, map[string]string{"settings.gradle": "includeBuild('a')\n", "a/build.gradle": "x"}, ""); len(got) != 0 {
		t.Errorf("a root that has no project: %v", got)
	}
	_, jobs := generated(t, map[string]string{"build.gradle": "x", "gradlew": ""})
	if j := jobs["check"]; j.Install != "./gradlew --no-daemon testClasses --continue || ./gradlew --no-daemon dependencies" || j.Network != "registry" {
		t.Errorf("%+v", j)
	}
}

func TestAndroidResolvesWithoutATaskItLacks(t *testing.T) {
	_, jobs := generated(t, map[string]string{"build.gradle": "plugins { id 'com.android.application' }\n", "gradlew": ""})
	if j := jobs["check"]; j.Install != "./gradlew --no-daemon dependencies" {
		t.Errorf("%q", j.Install)
	}
}

func TestAGradleRootThatWorksOutItsModulesHasJobs(t *testing.T) {
	_, jobs := generated(t, map[string]string{"settings.gradle.kts": "listOf(\"a\", \"b\").forEach { include(\":$it\") }\n", "gradlew": "", "a/build.gradle.kts": "x"})
	if j := jobs["check"]; !strings.HasPrefix(j.Run, "./gradlew ") {
		t.Errorf("%+v", jobs)
	}
}

func TestAPomInAnotherEncodingKeepsItsModules(t *testing.T) {
	for name, pom := range map[string]string{
		"ISO-8859-1": "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<project><name>Caf\xe9</name><modules><module>core</module></modules></project>",
		"an entity":  "<project><name>&copy; Acme</name><modules><module>core</module></modules></project>",
	} {
		if got := jobsIn(t, map[string]string{"pom.xml": pom, "core/pom.xml": "<project/>"}, "core"); len(got) != 0 {
			t.Errorf("%s: the module has jobs beside its root's: %v", name, got)
		}
	}
}

func TestAModuleOfAProfileUsesTheWrapperAboveIt(t *testing.T) {
	_, jobs := generated(t, map[string]string{"pom.xml": "<project><profiles><profile><modules><module>it/a</module></modules></profile></profiles></project>", "mvnw": "", "it/a/pom.xml": "<project/>"})
	if j := jobs["it/a:verify"]; !strings.HasPrefix(j.Run, "../../mvnw ") || !strings.HasPrefix(j.Install, "../../mvnw ") {
		t.Errorf("%+v", jobs)
	}
}

func TestWhatACargoWorkspaceLeavesOutIsLeftOutWithAllBelow(t *testing.T) {
	files := map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"crates/**\"]\nexclude = [\"crates/old\"]\n", "crates/old/sub/Cargo.toml": "[package]\nname = \"sub\"\n"}
	if got := jobsIn(t, files, "crates/old/sub"); len(got) == 0 {
		t.Error("it has no jobs")
	}
}
