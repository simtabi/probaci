package detect_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// project writes files and returns the directory and its package of one ecosystem.
func project(t *testing.T, eco string, files map[string]string) (string, detect.Package) {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, files)
	res, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return dir, find(t, res, ".", eco)
}

func check(t *testing.T, p detect.Package, name string) detect.Check {
	t.Helper()
	for _, c := range p.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %s check in %+v", name, p.Checks)
	return detect.Check{}
}

// tools writes fake programs, name to shell script, and returns their directory.
func tools(t *testing.T, scripts map[string]string) string {
	t.Helper()
	bin := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// sh runs a generated command as the runner does: `sh -c`, with a new empty HOME
// every time, because each container job gets one.
func sh(t *testing.T, dir, bin, script string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir(), "PROBACI_OUT=" + t.TempDir()}
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatalf("%s: %v", script, err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

func TestPythonInstallReachesTheChecks(t *testing.T) {
	// Each fake installs where the real tool does: pip into HOME when it cannot
	// write to the system, pipenv into HOME unless told to use the project.
	put := `put() { mkdir -p "$1"; for x in pytest mypy ruff; do printf '#!/bin/sh\necho installed\n' > "$1/$x"; chmod +x "$1/$x"; done; }
`
	bin := tools(t, map[string]string{
		"pip": put + `put "$HOME/.local/bin"`,
		"python3": `[ "$1 $2" = "-m venv" ] || exit 9
mkdir -p "$3/bin"
cat > "$3/bin/pip" <<'PIP'
#!/bin/sh
` + put + `put "$(dirname "$0")"
PIP
chmod +x "$3/bin/pip"
`,
		"pipenv": put + `home="$HOME/.local/share/virtualenvs/app"
case "$1" in
sync) if [ "$PIPENV_VENV_IN_PROJECT" = 1 ]; then put .venv/bin; else put "$home/bin"; fi ;;
run) shift; if [ -d .venv ]; then PATH="$PWD/.venv/bin:$PATH"; else PATH="$home/bin:$PATH"; fi; exec "$@" ;;
esac
`,
	})
	reqs := "pytest\nmypy\nruff\n"
	for name, files := range map[string]map[string]string{
		"pip":    {"requirements.txt": reqs},
		"pipenv": {"requirements.txt": reqs, "Pipfile": "[packages]\n", "Pipfile.lock": "{}"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, p := project(t, "python", files)
			if out, code := sh(t, dir, bin, p.Install); code != 0 {
				t.Fatalf("install %q exited %d: %s", p.Install, code, out)
			}
			for _, job := range []string{"test", "typecheck", "lint", "format"} {
				c := check(t, p, job)
				if out, code := sh(t, dir, bin, c.Run); code != 0 || !strings.Contains(out, "installed") {
					t.Errorf("%s: %q exited %d: %s", job, c.Run, code, out)
				}
			}
			if c := check(t, p, "audit"); !strings.Contains(c.Run, ".venv/lib/") {
				t.Errorf("audit %q does not look at the project's packages", c.Run)
			}
		})
	}
}

func TestPipInstallsOnlyFilesThatExist(t *testing.T) {
	for name, tc := range map[string]struct {
		files []string
		want  string
	}{
		"dev only": {[]string{"requirements-dev.txt"}, " -r requirements-dev.txt"},
		"main":     {[]string{"requirements.txt"}, " -r requirements.txt"},
		"both":     {[]string{"requirements.txt", "requirements-dev.txt"}, " -r requirements.txt -r requirements-dev.txt"},
		"test":     {[]string{"pyproject.toml", "requirements-min.txt", "requirements-test.txt"}, " -r requirements-test.txt"},
		"a folder": {[]string{"pyproject.toml", "requirements/test.txt"}, " -r requirements/test.txt"},
		"latest":   {[]string{"pyproject.toml", "requirements-latest.txt", "requirements-test.txt"}, " -r requirements-test.txt"},
		"enough":   {[]string{"requirements.txt", "requirements-min.txt"}, " -r requirements.txt"},
	} {
		files := map[string]string{}
		for _, f := range tc.files {
			files[f] = "pytest\n"
		}
		_, p := project(t, "python", files)
		if !strings.HasSuffix(p.Install, "pip install"+tc.want) {
			t.Errorf("%s: install is %q, want it to end in %q", name, p.Install, tc.want)
		}
	}
	_, p := project(t, "python", map[string]string{"requirements.txt": "flask\n", "requirements-docs.txt": "pluggy==1 # via pytest\n", "requirements-test.txt": "pytest-cov\n"})
	if !strings.HasSuffix(p.Install, " -r requirements.txt -r requirements-test.txt") {
		t.Errorf("a comment that names pytest: %q", p.Install)
	}
	for pyproject, want := range map[string]string{
		"[project]\nname='x'\n[project.optional-dependencies]\ntest=['pytest>=8']\n": "pip install -e '.[test]'",
		"[project]\nname='x'\n[dependency-groups]\ntest=['pytest-cov']\n":            "pip install -e . --group test",
		"[project]\nname='x'\ndependencies=['pytest>=8']\n":                          "pip install -e .",
		"[project]\nname='x'\nkeywords=['pytest']\n":                                 "pip install -r requirements-min.txt",
	} {
		_, p := project(t, "python", map[string]string{"pyproject.toml": pyproject, "requirements-min.txt": "pytest==7.0\n"})
		if !strings.HasSuffix(p.Install, want) {
			t.Errorf("%q: %q, want it to end in %q", pyproject, p.Install, want)
		}
	}
}

func TestDetectOutputIsTheSameEveryTime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{
		"package.json": `{"name":"root","dependencies":{"next":"1","react":"1","vue":"1","express":"1","svelte":"1",
			"a":"workspace:*","b":"workspace:*","c":"workspace:*","d":"workspace:*"}}`,
		"a/package.json": `{"name":"a"}`, "b/package.json": `{"name":"b"}`,
		"c/package.json": `{"name":"c"}`, "d/package.json": `{"name":"d"}`,
		"turbo.json": "{}", "nx.json": "{}", "lerna.json": "{}", "rush.json": "{}",
		"requirements.txt": "django\nfastapi\nflask\napache-airflow\ndbt-core\n",
		"composer.json":    `{"repositories":{"w":{"type":"path","url":"./w"},"x":{"type":"path","url":"./x"},"y":{"type":"path","url":"./y"},"z":{"type":"path","url":"./z"}}}`,
	})
	first, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(find(t, first, ".", "node").Frameworks); n != 5 {
		t.Fatalf("want 5 node frameworks to order, got %d", n)
	}
	for range 40 {
		again, err := detect.Run(dir, detect.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("two runs differ:\n%+v\n%+v", first, again)
		}
	}
}

func TestFileNamesReachTheLintersWhole(t *testing.T) {
	names := []string{"my script.sh", "a;touch pwned.sh", "it's.sh", "-x.sh", "plain.sh"}
	files := map[string]string{}
	for _, n := range names {
		files[n] = "echo hi\n"
	}
	const odd = "Dockerfile.a $(touch pwned)"
	files[odd] = "FROM scratch\n"
	list := `for a in "$@"; do case $a in --*|-d|tty) ;; *) [ -f "$a" ] && echo "<$a>" ;; esac; done`
	bin := tools(t, map[string]string{"shellcheck": list, "shfmt": list, "hadolint": list})

	dir, shell := project(t, "shell", files)
	for _, job := range []string{"shellcheck", "shfmt"} {
		c := check(t, shell, job)
		out, _ := sh(t, dir, bin, c.Run)
		for _, n := range names {
			if n == "-x.sh" {
				n = "./-x.sh" // a leading dash would be read as an option
			}
			if !strings.Contains(out, "<"+n+">") {
				t.Errorf("%s: %q did not pass %q, got %s", job, c.Run, n, out)
			}
		}
		if !strings.Contains(c.Run, " plain.sh") {
			t.Errorf("%s: an ordinary name needs no quotes: %q", job, c.Run)
		}
	}
	res, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c := check(t, find(t, res, ".", "docker"), "hadolint:Dockerfile.a-touch-pwned-") // a job's name allows no spaces
	if out, _ := sh(t, dir, bin, c.Run); !strings.Contains(out, "<"+odd+">") {
		t.Errorf("%q did not pass the file name whole: %s", c.Run, out)
	}
	for _, f := range []string{"pwned", "pwned.sh"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Error("a file name ran as a command")
		}
	}
}

func TestESLintFindingsAreReadWithoutTheUnixFormatter(t *testing.T) {
	// What ESLint 9 does: only stylish, json and html are left in core.
	const eslint = `for a in "$@"; do [ "$a" = unix ] && { echo "The unix formatter is no longer part of core ESLint." >&2; exit 2; }; done
cat report.txt
exit "$(cat code.txt)"
`
	// npx is the first word of the command; it only passes the call on here.
	bin := tools(t, map[string]string{"npx": "shift 2\n" + eslint})
	dir, p := project(t, "node", map[string]string{
		"package.json":      `{"devDependencies":{"eslint":"^9"}}`,
		"package-lock.json": "{}",
		"code.txt":          "1",
		"report.txt": "\n/work/src/a.js\n   1:10  error    'x' is assigned a value but never used  no-unused-vars\n" +
			"  12:5   warning  Unexpected console statement              no-console\n\n/work/src/b.js\n  3:1  error  Parsing error: Unexpected token\n\n✖ 3 problems (2 errors, 1 warning)\n\n",
	})
	c := check(t, p, "lint")
	out, code := sh(t, dir, bin, c.Run)
	if code != 1 || !strings.Contains(out, "3 problems") {
		t.Fatalf("%q exited %d: %s", c.Run, code, out)
	}
	got := report.Parse("generic", report.ParseInput{Job: "lint", Kind: "lint", Log: out}, true).Failures
	if len(got) != 3 {
		t.Fatalf("want 3 findings, got %+v from %s", got, out)
	}
	if f := got[0]; !strings.HasSuffix(f.File, "src/a.js") || f.Line != 1 || f.Rule != "no-unused-vars" || f.Message != "'x' is assigned a value but never used" {
		t.Errorf("first finding: %+v", f)
	}
	if f := got[2]; !strings.HasSuffix(f.File, "src/b.js") || f.Line != 3 || f.Rule != "" || !strings.Contains(f.Message, "Unexpected token") {
		t.Errorf("a finding without a rule: %+v", f)
	}
	for _, want := range []int{0, 2} {
		testutil.Write(t, dir, map[string]string{"code.txt": string(rune('0' + want)), "report.txt": ""})
		if _, code := sh(t, dir, bin, c.Run); code != want {
			t.Errorf("eslint exited %d, the job exited %d", want, code)
		}
	}
}

func TestDotnetAuditFailsOnAVulnerablePackage(t *testing.T) {
	bin := tools(t, map[string]string{"dotnet": `cat report.txt; exit "$(cat code.txt)"`})
	dir, p := project(t, "dotnet", map[string]string{"app.csproj": "<Project/>"})
	c := check(t, p, "audit")
	for name, tc := range map[string]struct {
		out  string
		code string
		want int
	}{
		"vulnerable": {"Project `app` has the following vulnerable packages\n   [net8.0]: \n   Top-level Package      Requested   Resolved   Severity   Advisory URL\n   > Newtonsoft.Json      12.0.1      12.0.1     High       https://github.com/advisories/GHSA-5crp-9r3c-p9vr\n", "0", 1},
		"clean":      {"The given project `app` has no vulnerable packages given the current sources.\n", "0", 0},
		"broken":     {"error: no assets file was found\n", "3", 3},
	} {
		testutil.Write(t, dir, map[string]string{"report.txt": tc.out, "code.txt": tc.code})
		out, code := sh(t, dir, bin, c.Run)
		if code != tc.want || !strings.Contains(out, strings.TrimSpace(tc.out)) {
			t.Errorf("%s: exit %d, want %d, and the listing in the log: %s", name, code, tc.want, out)
		}
	}
}

func TestRakefileProjectIsTested(t *testing.T) {
	const gem = "source \"https://rubygems.org\"\ngem \"rake\"\n"
	_, p := project(t, "ruby", map[string]string{"Gemfile": gem, "Rakefile": "task default: []\n"})
	if c := check(t, p, "test"); c.Run != "bundle exec rake" || !has(c.Paths, "Rakefile") {
		t.Errorf("a Rakefile alone: %+v", c)
	}
	_, p = project(t, "ruby", map[string]string{"Gemfile": gem, "Rakefile": "", "test/a_test.rb": ""})
	if c := check(t, p, "test"); c.Run != "bundle exec rake test" {
		t.Errorf("a test directory still decides: %+v", c)
	}
	_, p = project(t, "ruby", map[string]string{"Gemfile": gem})
	if hasCheck(p, "test") {
		t.Errorf("nothing to run without a Rakefile: %+v", p.Checks)
	}
}
