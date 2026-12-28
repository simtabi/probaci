package runner

import (
	"regexp"
	"strings"

	"github.com/simtabi/probaci/src/internal/config"
)

var pythonTool = regexp.MustCompile(`(?:^|[\s;&|(])(poetry|pipenv|uv|tox|nox|pre-commit) `)

// pythonPackages are the versions a project gets, which read its lock file or its settings.
var pythonPackages = map[string]string{"poetry": "poetry>=2,<3", "pipenv": "pipenv>=2025", "uv": "uv>=0.9,<1", "tox": "tox>=4,<5", "nox": "nox>=2025", "pre-commit": "pre-commit>=4,<5"}

// fetchPythonTools is shell that puts the package manager, tox, Nox or pre-commit a job uses
// on PATH where its image has none, as Python's own images do. The install step fetches it into pip's cache,
// where the jobs after it find it without a network.
func fetchPythonTools(j config.Job) string {
	var out strings.Builder
	seen := map[string]bool{}
	for _, m := range pythonTool.FindAllStringSubmatch(j.Install+"\n"+j.Run, -1) {
		tool := m[1]
		if seen[tool] {
			continue
		}
		seen[tool] = true
		out.WriteString("if ! command -v " + tool + " >/dev/null 2>&1 && command -v python3 >/dev/null 2>&1; then\n" +
			`  tools="$PIP_CACHE_DIR/probaci/` + tool + `-$(python3 -c 'import sys; print("%d.%d" % sys.version_info[:2])')"` + "\n" +
			`  [ -x "$tools/bin/` + tool + `" ] || { python3 -m venv "$tools" && "$tools/bin/pip" install --quiet --disable-pip-version-check '` + pythonPackages[tool] + "' >&2; }\n" +
			`  export PATH="$PATH:$tools/bin"` + "\nfi\n") // last, so python is still the image's
	}
	return out.String()
}
