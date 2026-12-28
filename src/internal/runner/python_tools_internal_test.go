package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
)

// Python's images have pip and no other package manager. The install fetches it into the
// cache, and a later job, which has no network, finds it there.
func TestThePackageManagerPythonsImageLacksIsFetchedOnce(t *testing.T) {
	bin, cache := t.TempDir(), t.TempDir()
	// python3 -m venv DIR makes a pip that makes the tool; -c prints the version.
	python := `#!/bin/sh
[ "$1" = -c ] && { echo 3.15; exit; }
mkdir -p "$3/bin"
printf '#!/bin/sh\necho "$*" >> "%s/calls"\nprintf "#!/bin/sh\\necho ran \\$*\\n" > "%s/bin/poetry"\nchmod +x "%s/bin/poetry"\n' "$PIP_CACHE_DIR" "$3" "$3" > "$3/bin/pip"
chmod +x "$3/bin/pip"
`
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte(python), 0o755); err != nil {
		t.Fatal(err)
	}
	j := config.Job{Install: "poetry check --lock && poetry install", Run: "poetry run pytest"}
	for _, command := range []string{"poetry install", "poetry run pytest"} {
		cmd := exec.Command("/bin/sh", "-c", fetchPythonTools(j)+command)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "PIP_CACHE_DIR=" + cache}
		out, err := cmd.CombinedOutput()
		if want := "ran " + command[len("poetry "):] + "\n"; err != nil || string(out) != want {
			t.Errorf("%v %q, want %q", err, out, want)
		}
	}
	if calls, _ := os.ReadFile(filepath.Join(cache, "calls")); string(calls) != "install --quiet --disable-pip-version-check poetry>=2,<3\n" {
		t.Errorf("pip calls: %q", calls)
	}
	for _, run := range []string{"tox run", "nox --list", "git add --all\npre-commit run"} {
		words := strings.Fields(run)
		if got := fetchPythonTools(config.Job{Run: run}); !strings.Contains(got, "'"+pythonPackages[words[len(words)-2]]+"'") {
			t.Errorf("%q fetches %q", run, got)
		}
	}
	for _, run := range []string{"cat tox.ini", "npm test", ".venv/bin/pytest", "cat poetry.lock"} {
		if got := fetchPythonTools(config.Job{Run: run}); got != "" {
			t.Errorf("%q fetches %s", run, got)
		}
	}
}
