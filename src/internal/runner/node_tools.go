package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/simtabi/local-ci/src/internal/config"
)

// What a project gets when it does not name a version. Node's images have had no
// corepack, and so neither pnpm nor yarn, since Node 25.
const (
	pnpmPackage  = "pnpm@10.28.0"
	yarnPackage  = "@yarnpkg/cli-dist@4.19.0"
	yarn1Package = "yarn@1.22.22"
)

var (
	nodeTool     = regexp.MustCompile(`(?:^|[^\w./@-])(pnpm|yarn)(?:[^\w./@-]|$)`)
	namedManager = regexp.MustCompile(`^(pnpm|yarn)@(\d+\.\d+\.\d+(?:-[\w.]+)?)`)
)

// fetchNodeTools is shell that puts the pnpm or yarn a job uses on PATH where its
// image has none. The install step fetches it into the npm cache, where the jobs
// after it find it without a network.
func fetchNodeTools(root string, j config.Job) string {
	var out strings.Builder
	seen := map[string]bool{}
	for _, m := range nodeTool.FindAllStringSubmatch(j.Install+"\n"+j.Run, -1) {
		if tool := m[1]; !seen[tool] {
			seen[tool] = true
			at := `"$npm_config_cache/local-ci/` + strings.ReplaceAll(nodePackage(root, j.Dir, tool), "/", "+") + `"`
			out.WriteString("if ! command -v " + tool + " >/dev/null 2>&1 && command -v npm >/dev/null 2>&1; then\n" +
				"  tools=" + at + "\n" +
				`  [ -e "$tools/node_modules/.bin/` + tool + `" ] || npm install --loglevel=error --no-audit --no-fund --prefix "$tools" ` + nodePackage(root, j.Dir, tool) + " >&2\n" +
				`  export PATH="$tools/node_modules/.bin:$PATH"` + "\nfi\n")
		}
	}
	return out.String()
}

// nodePackage is the npm package of a package manager, in the version that the
// packageManager field nearest to dir names.
func nodePackage(root, dir, tool string) string {
	for _, d := range []string{filepath.Join(root, dir), root} {
		var pj struct {
			PackageManager string `json:"packageManager"`
		}
		b, err := os.ReadFile(filepath.Join(d, "package.json"))
		if err != nil || json.Unmarshal(b, &pj) != nil {
			continue
		}
		if m := namedManager.FindStringSubmatch(pj.PackageManager); m != nil && m[1] == tool {
			if tool == "yarn" && !strings.HasPrefix(m[2], "1.") {
				return "@yarnpkg/cli-dist@" + m[2] // the npm package yarn ends at 1
			}
			return tool + "@" + m[2]
		}
	}
	if tool == "pnpm" {
		return pnpmPackage
	}
	for _, d := range []string{filepath.Join(root, dir), root} {
		if b, err := os.ReadFile(filepath.Join(d, "yarn.lock")); err == nil && strings.Contains(string(b), "# yarn lockfile v1") {
			return yarn1Package
		}
	}
	return yarnPackage
}
