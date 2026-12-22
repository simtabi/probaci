package cli_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "local-ci-cli")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "local-ci")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/local-ci").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func lci(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("") // never wait on input
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &bytes.Buffer{}
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), 0
}

func oneJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	if dec.More() {
		t.Fatalf("more than one JSON document on stdout:\n%s", s)
	}
	return v
}

func TestJSONAndExitCodes(t *testing.T) {
	testutil.Isolate(t)
	empty := t.TempDir()
	out, code := lci(t, empty, "run", "--json")
	if code != 3 || oneJSON(t, out)["exit_name"] != "config_invalid" {
		t.Fatalf("no config: %d %s", code, out)
	}
	if _, code := lci(t, empty, "run", "--bogus-flag"); code != 2 {
		t.Fatalf("bad flag must exit 2, got %d", code)
	}
	if _, code := lci(t, empty, "explain", "nope"); code != 2 {
		t.Fatalf("unknown topic must exit 2, got %d", code)
	}
	out, code = lci(t, empty, "explain", "exit-codes", "--json")
	if code != 0 || oneJSON(t, out)["found"] != true {
		t.Fatalf("explain: %d %s", code, out)
	}
	out, _ = lci(t, empty, "schema", "config")
	oneJSON(t, out)
	out, _ = lci(t, empty, "remote", "cost", "--json")
	oneJSON(t, out)

	dir := testutil.CopyFixture(t, "go-app")
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "f")
	out, code = lci(t, dir, "detect", "--json")
	if code != 0 || oneJSON(t, out)["root"] == nil {
		t.Fatalf("detect: %d", code)
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	out, code = lci(t, dir, "run", "--tier", "pre-push", "--json")
	rep := oneJSON(t, out)
	if code != 1 || rep["exit_code"].(float64) != 1 {
		t.Fatalf("failing run: exit %d %s", code, out)
	}
	out, code = lci(t, dir, "failures", "--json")
	if code != 1 || oneJSON(t, out)["run_id"] != rep["run_id"] {
		t.Fatalf("failures: %d %s", code, out)
	}
	// Plain output when stdout is not a terminal: no ANSI escapes.
	out, _ = lci(t, dir, "failures")
	if strings.Contains(out, "\x1b[") || !strings.Contains(out, "calc_test.go:7") {
		t.Fatalf("plain failures output: %q", out)
	}
	out, code = lci(t, dir, "status", "post", "--dry-run", "--json")
	if code != 1 || !strings.Contains(oneJSON(t, out)["error"].(string), "did not pass") {
		t.Fatalf("a failing run must not be postable: %d %s", code, out)
	}
	rec := filepath.Join(dir, ".local-ci", "runs", rep["run_id"].(string), "record.json")
	if out, code = lci(t, dir, "verify", rec, "--json"); code != 0 || oneJSON(t, out)["valid"] != true {
		t.Fatalf("verify: %d %s", code, out)
	}
}

func TestInitWritesEverythingOnce(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.CopyFixture(t, "laravel")
	testutil.Write(t, dir, map[string]string{"AGENTS.md": "# Mine\n"})
	out, code := lci(t, dir, "init", "--agent-hooks", "--remote-workflow", "--json")
	if code != 0 {
		t.Fatalf("init: %d %s", code, out)
	}
	written := oneJSON(t, out)["written"].([]any)
	joined := ""
	for _, w := range written {
		joined += w.(string) + " "
	}
	for _, want := range []string{".local-ci.yml", ".devcontainer/devcontainer.json", ".local-ci/Dockerfile", "AGENTS.md", "CLAUDE.md", ".claude/settings.json", ".github/workflows/local-ci-verify.yml", ".gitignore"} {
		if !strings.Contains(joined, want) {
			t.Errorf("init did not write %s: %s", want, joined)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if !strings.HasPrefix(string(b), "# Mine\n") {
		t.Fatal("init overwrote content outside the marked section")
	}
	out, _ = lci(t, dir, "init", "--json")
	if skipped := oneJSON(t, out)["skipped"]; skipped == nil || len(skipped.([]any)) < 3 {
		t.Fatalf("a second init must keep existing files: %s", out)
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, ".local-ci.yml"))
	for _, want := range []string{"vendor/bin/pest", "migrate:fresh", "postgres", "ai:", "builtin: guardrails"} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("laravel config lacks %q", want)
		}
	}
}

// The Dockerfile init writes copies local-ci from the tools image built on
// this machine, and never names a registry for it (owner, 2026-11-13).
func TestInitDockerfileUsesTheLocalToolsImage(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.CopyFixture(t, "laravel")
	if out, code := lci(t, dir, "init", "--json"); code != 0 {
		t.Fatalf("init: %d %s", code, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".local-ci", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\nFROM localhost/local-ci:tools AS localci\n") || !strings.Contains(string(b), "make -C ~/src/local-ci tools-image") {
		t.Fatalf("the generated Dockerfile must build from localhost/local-ci:tools and say how to build it:\n%s", b)
	}
	if strings.Contains(string(b), "ghcr.io") {
		t.Fatalf("the generated Dockerfile names ghcr.io:\n%s", b)
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, ".local-ci.yml"))
	if strings.Contains(string(cfg), "ghcr.io/simtabi/local-ci") {
		t.Fatalf("the generated config names the registry tools image:\n%s", cfg)
	}
}

// A misspelt subcommand printed help and exited 0, which a script reads as a pass.
func TestAMisspeltSubcommandIsAnError(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"nope"}, {"config", "nope"}, {"vm", "nope"}, {"vm", "incus", "nope"}, {"remote", "nope"}, {"hooks", "nope"}, {"status", "nope", "nope"}} {
		if out, code := lci(t, dir, append(args, "--json")...); code != 2 || oneJSON(t, out)["exit_name"] != "usage" {
			t.Errorf("%v: exit %d %s", args, code, out)
		}
	}
	if out, code := lci(t, dir, "config"); code != 0 || !strings.Contains(out, "validate") {
		t.Errorf("a group alone shows its help: exit %d %s", code, out)
	}
}
