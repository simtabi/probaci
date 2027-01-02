package detect_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestTestmonKeepsItsMapUntilAnotherKindOfFileChanges(t *testing.T) {
	dir, p := project(t, "python", map[string]string{"pyproject.toml": "[project]\nname = \"shop\"\ndependencies = [\"pytest\", \"pytest-testmon\", \"pytest-cov\"]\n", "a.py": "1"})
	bin := tools(t, map[string]string{"pytest": `[ -z "$TESTMON_DATAFILE" ] || { [ -e "$TESTMON_DATAFILE" ] && echo kept; touch "$TESTMON_DATAFILE"; }
echo "$@"; exit 3`})
	kept := t.TempDir()
	c := check(t, p, "test")
	run := func() string {
		out, code := sh(t, dir, bin, "export PROBACI_TIA='"+kept+"'\n"+c.TIA)
		if code != 3 || !strings.Contains(out, "--testmon --no-cov") {
			t.Fatalf("exit %d: %s", code, out)
		}
		return out
	}
	if out := run(); strings.Contains(out, "kept") {
		t.Errorf("the first run found a map: %s", out)
	}
	for file, want := range map[string]bool{"a.py": true, "README.md": true} {
		testutil.Write(t, dir, map[string]string{file: "2"})
		if out := run(); strings.Contains(out, "kept") != want {
			t.Errorf("%s changed: %s", file, out)
		}
	}
	testutil.Write(t, dir, map[string]string{"prices.json": "2"})
	if out := run(); strings.Contains(out, "kept") {
		t.Errorf("a data file changed and the map was used: %s", out)
	}
	if _, err := os.Stat(filepath.Join(kept, "python-shop")); err != nil {
		t.Error(err)
	}
	if out, code := sh(t, dir, bin, c.TIA); code != 3 || strings.Contains(out, "--testmon") || !strings.Contains(out, "every test runs") {
		t.Errorf("outside a container: exit %d: %s", code, out)
	}
	if _, p := project(t, "python", map[string]string{"requirements.txt": "pytest\n"}); check(t, p, "test").TIA != "" {
		t.Error("a project without testmon has a tia command")
	}
}

func TestMixSeesWhichFilesChangedSinceTheTestsPassed(t *testing.T) {
	kept := t.TempDir()
	// Prints the project's files that are newer than the build, as mix looks at dates.
	mix := `[ "$1 $2" = "test --stale" ] || exit 9
[ -d _build/test ] && find . -name '*.ex*' -newer _build/test/built | sed 's/^/stale: /' || echo everything
mkdir -p _build/test/lib/a deps/a/priv && ln -sfn ../../../../deps/a/priv _build/test/lib/a/priv && touch _build/test/built
exit "$(cat code)"`
	bin := tools(t, map[string]string{"mix": mix})
	run := func(files map[string]string, want int) string {
		t.Helper()
		all := map[string]string{"mix.exs": "app: :shop,", "lib/a.ex": "1", "lib/b.ex": "1", "test/a_test.exs": "1", "code": "0"}
		for name, text := range files {
			all[name] = text
		}
		dir, p := project(t, "elixir", all) // new files each time, as a run has
		out, code := sh(t, dir, bin, "export PROBACI_TIA='"+kept+"'\n"+strings.ReplaceAll(check(t, p, "test").TIA, "! -name '*.md'", "! -name '*.md' ! -name code"))
		if code != want {
			t.Fatalf("exit %d: %s", code, out)
		}
		return out
	}
	if out := run(nil, 0); !strings.Contains(out, "everything") {
		t.Errorf("first: %s", out)
	}
	if out := run(nil, 0); strings.Contains(out, "stale") || strings.Contains(out, "everything") {
		t.Errorf("nothing changed: %s", out)
	}
	for range 2 { // a failure is chosen again until it passes
		if out := run(map[string]string{"lib/a.ex": "2", "code": "2"}, 2); !strings.Contains(out, "stale: ./lib/a.ex") || strings.Contains(out, "b.ex") {
			t.Errorf("a change: %s", out)
		}
	}
	if out := run(map[string]string{"priv/data.json": "1"}, 0); !strings.Contains(out, "everything") {
		t.Errorf("a data file: %s", out)
	}
}

func TestMixWithoutAChosenTestStillLeavesAReport(t *testing.T) {
	dir, p := project(t, "elixir", map[string]string{"mix.exs": "app: :shop, {:junit_formatter, \"~> 3.4\"}"})
	bin := tools(t, map[string]string{"mix": "mkdir -p _build/test/lib/shop"})
	out, code := sh(t, dir, bin, check(t, p, "test").TIA+"\ncat _build/test/lib/*/test-junit-report.xml")
	if code != 0 || !strings.Contains(out, "<testsuites>") {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestNextestRunsThePackagesOfAChange(t *testing.T) {
	member := func(name string) string { return "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\n" }
	files := map[string]string{
		"Cargo.toml": "[workspace]\nmembers = [\"core\", \"web\"]\n", ".config/nextest.toml": "",
		"core/Cargo.toml": member("shop-core"), "web/Cargo.toml": member("shop-web"), "left-out/Cargo.toml": member("shop-other"),
	}
	dir, p := project(t, "rust", files)
	bin := tools(t, map[string]string{"cargo": `case "$1" in
metadata) echo '{"packages":[{"name":"shop-core","version":"0.1.0"},{"name":"shop-web","version":"0.1.0"}]}' ;;
nextest) echo "runs $5" ;;
esac`})
	for changed, want := range map[string]string{
		`./core/src/a b.rs`: "rdeps(=shop-core)", `./web/src/lib.rs\0./core/src/lib.rs`: "rdeps(=shop-core)+rdeps(=shop-web)",
		`./left-out/src/lib.rs`: "all()", `./build.rs`: "all()",
	} {
		out, _ := sh(t, dir, bin, `printf '`+changed+`' > "$PROBACI_OUT/changed.txt"`+"\n"+check(t, p, "test").TIA)
		if !strings.Contains(out, "runs "+want+"\n") {
			t.Errorf("%s: want %s in %s", changed, want, out)
		}
	}
	delete(files, "Cargo.toml")
	files["Cargo.toml"] = member("one")
	if _, p := project(t, "rust", files); check(t, p, "test").TIA != "" {
		t.Error("a single package has nothing to choose from")
	}
}

func TestPreCommitGetsAHistoryOfItsOwn(t *testing.T) {
	t.Parallel()
	dir, p := project(t, "repo", map[string]string{".pre-commit-config.yaml": "repos: []\n", "a.txt": "1"})
	c := check(t, p, "pre-commit")
	bin := tools(t, map[string]string{"pre-commit": `echo "$@"; git branch --show-current; git ls-files; exit 1`})
	out, code := sh(t, dir, bin, c.Run)
	if code != 1 || !strings.Contains(out, "run --all-files") || !strings.Contains(out, "probaci\n") || !strings.Contains(out, "a.txt") {
		t.Errorf("exit %d: %s", code, out)
	}
	if c.Network != "registry" || c.Tool != "pre-commit" {
		t.Errorf("%+v", c)
	}
}
