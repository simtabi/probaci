package detect_test

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func generated(t *testing.T, files map[string]string) (*detect.Result, map[string]config.Job) {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, files)
	res, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := config.Marshal(config.Generate(res))
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw, "generated")
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	jobs := map[string]config.Job{}
	for _, j := range c.Jobs {
		jobs[j.Name] = j
	}
	return res, jobs
}

func TestTwoEcosystemsInOneFolderHaveTheirOwnJobs(t *testing.T) {
	files := map[string]string{
		"composer.json": `{"name":"a/b"}`, "composer.lock": "{}",
		"package.json": `{"scripts":{"test":"x"}}`, "package-lock.json": "{}",
		"test/package.json": `{"scripts":{"test":"y"}}`, "test/package-lock.json": "{}",
	}
	_, jobs := generated(t, files)
	for name, run := range map[string]string{"php-audit": "composer audit", "node-audit": "npm audit", "test": "npm run test", "test:test": "npm run test", "test:audit": "npm audit"} {
		if j, ok := jobs[name]; !ok || !strings.Contains(j.Run, run) {
			t.Errorf("%s: %+v", name, j)
		}
	}
	if _, ok := jobs["audit"]; ok {
		t.Error("one of the two keeps the shared name")
	}
}

func TestAWorkspaceMemberUsesTheManagerOfItsWorkspace(t *testing.T) {
	const scripts = `"scripts":{"lint":"x"},"devDependencies":{"prettier":"3"}`
	for name, c := range map[string]struct {
		root               map[string]string
		install, lint, fmt string
	}{
		"pnpm": {map[string]string{"package.json": `{"name":"r"}`, "pnpm-lock.yaml": "", "pnpm-workspace.yaml": "packages:\n  - 'packages/**'\n  - '!packages/old'\n"},
			"pnpm install --frozen-lockfile", "pnpm run lint", "pnpm exec prettier"},
		"yarn": {map[string]string{"package.json": `{"workspaces":["packages/*"]}`, "yarn.lock": "# yarn lockfile v1\n"},
			"yarn install --frozen-lockfile", "yarn run lint", "yarn prettier"},
		"bun": {map[string]string{"package.json": `{"workspaces":{"packages":["./packages/*/"]}}`, "bun.lock": ""},
			"bun install --frozen-lockfile", "bun run lint", "bunx prettier"},
		"npm": {map[string]string{"package.json": `{"workspaces":["packages/*"]}`, "package-lock.json": "{}"},
			"cd ../.. && npm ci", "npm run lint", "npx --no-install prettier"},
		"named only": {map[string]string{"package.json": `{"packageManager":"pnpm@10.1.0"}`, "pnpm-workspace.yaml": "packages: [packages/*]\n"},
			"pnpm install", "pnpm run lint", "pnpm exec prettier"},
	} {
		t.Run(name, func(t *testing.T) {
			c.root["packages/ui/package.json"] = "{" + scripts + "}"
			c.root["elsewhere/package.json"] = "{" + scripts + "}"
			res, jobs := generated(t, c.root)
			if j := jobs["packages/ui:lint"]; j.Install != c.install || j.Run != c.lint {
				t.Errorf("lint: %q, %q", j.Install, j.Run)
			}
			if j := jobs["packages/ui:format"]; !strings.HasPrefix(j.Run, c.fmt) {
				t.Errorf("format: %q", j.Run)
			}
			if _, ok := jobs["packages/ui:audit"]; ok {
				t.Error("the workspace's lock file is audited once more")
			}
			if j := jobs["elsewhere:lint"]; j.Install != "npm install" {
				t.Errorf("a folder outside the workspace: %q", j.Install)
			}
			ui := find(t, res, "packages/ui", "node")
			if name != "named only" {
				if len(ui.Warnings) != 0 {
					t.Errorf("%q", ui.Warnings)
				}
				// A change of the shared lock file is a change of every member.
				lock := find(t, res, ".", "node").Lockfiles[0]
				if got := jobs["packages/ui:lint"].AffectedBy; !has(got, lock) {
					t.Errorf("affected by %q, not by %s", got, lock)
				}
			}
		})
	}
	_, jobs := generated(t, map[string]string{"package.json": "{}", "pnpm-lock.yaml": "", "pnpm-workspace.yaml": "packages:\n  - 'packages/*'\n  - '!packages/old'\n", "packages/old/package.json": "{" + scripts + "}"})
	if j := jobs["packages/old:lint"]; j.Install != "npm install" {
		t.Errorf("a folder the workspace leaves out: %q", j.Install)
	}
}

// mix does not know which files to look at without that file, and fails.
func TestElixirIsFormattedOnlyWithItsSettings(t *testing.T) {
	_, jobs := generated(t, map[string]string{"mix.exs": "x", "mix.lock": ""})
	if j, ok := jobs["format"]; ok || jobs["test"].Run == "" {
		t.Errorf("%+v", j)
	}
}

// R leaves a folder for packages that is not there out of its search path.
func TestRMakesItsFolderForPackages(t *testing.T) {
	_, jobs := generated(t, map[string]string{"DESCRIPTION": "Package: shop\n", "NAMESPACE": ""})
	if j := jobs["check"]; !strings.Contains(j.Install, `dir.create(l, FALSE, TRUE)`) || !strings.Contains(j.Install, `Sys.getenv("R_LIBS_USER")`) {
		t.Errorf("%s", j.Install)
	}
}

// sbt fetches the bridge to the compiler only when it compiles, and tests have no network.
func TestScalaFetchesItsCompilerBeforeTheTests(t *testing.T) {
	_, jobs := generated(t, map[string]string{"build.sbt": "scalaVersion := \"3.7.3\"\n", "project/build.properties": "sbt.version=1.11.7\n"})
	if j := jobs["test"]; !strings.Contains(j.Install, "scalaCompilerBridgeBinaryJar") {
		t.Errorf("%s", j.Install)
	}
}

// Every formatter that is one of the project's packages needs them installed.
func TestAFormatJobInstallsWhatItRuns(t *testing.T) {
	for name, c := range map[string]struct {
		files   map[string]string
		job     string
		install string
	}{
		"pip":    {map[string]string{"requirements.txt": "ruff\n"}, "format", "python3 -m venv"},
		"uv":     {map[string]string{"pyproject.toml": "[project]\nname='x'\n# ruff\n", "uv.lock": ""}, "format", "uv sync"},
		"poetry": {map[string]string{"pyproject.toml": "[tool.black]\n", "poetry.lock": ""}, "format", "poetry check --lock && POETRY_"},
		"dotnet": {map[string]string{"a.csproj": "<Project/>"}, "format", "dotnet restore"},
		"elixir": {map[string]string{"mix.exs": "x", "mix.lock": "", ".formatter.exs": "[]"}, "format", "mix deps.get --check-locked"},
		"node":   {map[string]string{"package.json": `{"devDependencies":{"prettier":"3"}}`, "package-lock.json": "{}"}, "format", "npm ci"},
		"go":     {map[string]string{"go.mod": "module x\n"}, "gofmt", ""},
		"rust":   {map[string]string{"Cargo.toml": "[package]\nname='x'\n", "Cargo.lock": ""}, "fmt", "cargo fetch --locked"}, // and rustfmt itself, which the image lacks
	} {
		_, jobs := generated(t, c.files)
		if j, ok := jobs[c.job]; !ok || !strings.HasPrefix(j.Install, c.install) || c.install == "" && j.Install != "" {
			t.Errorf("%s: %+v", name, j)
		}
	}
}
