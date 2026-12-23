package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestNodePackageIsTheVersionTheProjectNames(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		tool  string
		want  string
	}{
		"pnpm by name":         {map[string]string{"package.json": `{"packageManager":"pnpm@9.1.0+sha512.abc"}`}, "pnpm", "pnpm@9.1.0"},
		"named at the root":    {map[string]string{"package.json": `{"packageManager":"pnpm@9.1.0"}`, "app/package.json": "{}"}, "pnpm", "pnpm@9.1.0"},
		"no name":              {map[string]string{"package.json": "{}"}, "pnpm", pnpmPackage},
		"not a version":        {map[string]string{"package.json": `{"packageManager":"pnpm@$(id)"}`}, "pnpm", pnpmPackage},
		"yarn 4 by name":       {map[string]string{"package.json": `{"packageManager":"yarn@4.1.0"}`}, "yarn", "@yarnpkg/cli-dist@4.1.0"},
		"yarn 1 by name":       {map[string]string{"package.json": `{"packageManager":"yarn@1.22.0"}`}, "yarn", "yarn@1.22.0"},
		"yarn 1 by its lock":   {map[string]string{"yarn.lock": "# yarn lockfile v1\n"}, "yarn", yarn1Package},
		"yarn 4 by its lock":   {map[string]string{"yarn.lock": "__metadata:\n"}, "yarn", yarnPackage},
		"another one is named": {map[string]string{"package.json": `{"packageManager":"npm@11.0.0"}`}, "yarn", yarnPackage},
	} {
		dir := t.TempDir()
		testutil.Write(t, dir, c.files)
		if got := nodePackage(dir, "app", c.tool); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// The install fetches it once; a later job, which has no network, finds it.
func TestAPackageManagerTheImageLacksIsFetchedOnce(t *testing.T) {
	bin, cache := t.TempDir(), t.TempDir()
	for _, p := range []string{"mkdir", "chmod", "cat"} {
		at, err := exec.LookPath(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(at, filepath.Join(bin, p)); err != nil {
			t.Fatal(err)
		}
	}
	npm := `#!/bin/sh
echo "npm $*" >> "$npm_config_cache/calls"
at=$6
mkdir -p "$at/node_modules/.bin"
printf '#!/bin/sh\necho "fetched $*"\n' > "$at/node_modules/.bin/pnpm"
chmod +x "$at/node_modules/.bin/pnpm"
`
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0o755); err != nil {
		t.Fatal(err)
	}
	j := config.Job{Install: "pnpm install --frozen-lockfile", Run: "pnpm run test"}
	for _, command := range []string{j.Install, j.Run} {
		cmd := exec.Command("/bin/sh", "-c", fetchNodeTools(t.TempDir(), j)+command)
		cmd.Env = []string{"PATH=" + bin, "npm_config_cache=" + cache}
		out, err := cmd.CombinedOutput()
		if want := "fetched " + strings.TrimPrefix(command, "pnpm ") + "\n"; err != nil || string(out) != want {
			t.Errorf("%v %q, want %q", err, out, want)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(cache, "calls"))
	if strings.Count(string(calls), "\n") != 1 || !strings.Contains(string(calls), " "+pnpmPackage) {
		t.Errorf("npm calls: %q", calls)
	}
	for _, run := range []string{"npm test", "cat pnpm-lock.yaml", "ls node_modules/yarn"} {
		if got := fetchNodeTools(t.TempDir(), config.Job{Run: run}); got != "" {
			t.Errorf("%s: %s", run, got)
		}
	}
}
