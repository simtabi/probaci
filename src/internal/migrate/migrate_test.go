package migrate_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/migrate"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

var project = map[string]string{
	"go.mod": "module x\n\ngo 1.27\n", "x.go": "package x\n", "x_test.go": "package x\n", "Dockerfile": "FROM scratch\n",
	".github/workflows/ci.yml": "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n",
}

func convert(t *testing.T, name, body string) (*config.Config, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, project)
	return apply(t, dir, name, body)
}

func apply(t *testing.T, dir, name, body string) (*config.Config, map[string]string) {
	t.Helper()
	testutil.Write(t, dir, map[string]string{name: body})
	if got := migrate.Find(dir); got != filepath.Join(dir, name) {
		t.Fatalf("found %q", got)
	}
	det, err := app.Detect(app.DetectInput{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := app.Propose(det)
	notes, err := migrate.Apply(filepath.Join(dir, name), det.Result, cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := config.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err = config.Parse(raw, name); err != nil {
		t.Fatalf("the result is not a valid config: %v", err)
	}
	out := map[string]string{}
	for _, n := range notes {
		if n.Reason == "" {
			t.Errorf("%s has no reason", n.Key)
		}
		out[n.Key] = n.Reason
	}
	return cfg, out
}

func jobNamed(cfg *config.Config, name string) *config.Job {
	i := slices.IndexFunc(cfg.Jobs, func(j config.Job) bool { return j.Name == name })
	if i < 0 {
		return nil
	}
	return &cfg.Jobs[i]
}

func TestProbaci(t *testing.T) {
	cfg, notes := convert(t, "probaci.json", `{
  "version": 1, "members": ["a"], "surprise": {"deep": 1},
  "project": {"install_cmd": "make deps", "test_cmd": "make test"},
  "docker": {"enabled": true, "backend": "podman", "pull": "always", "allow_socket_mount": true, "resources": {"memory": "3g", "cpus": "2", "pids_limit": 99}},
  "security": {"verify_images": "strict", "registry_mirror": "mirror.example"},
  "platforms": {"github": {"enabled": false}, "gitlab": {"enabled": true, "base_url": "https://git.example"}},
  "stages": [
    {"name": "lint", "enabled": false}, {"name": "dockerfile-lint", "enabled": false}, {"name": "container-scan", "enabled": false},
    {"name": "clean-clone", "enabled": true}, {"name": "sast", "enabled": true, "options": {"x": 1}}, {"name": "workflow-run", "enabled": false}, {"name": "versions", "enabled": true}
  ],
  "tools": {"eslint": {"image": "x"}}, "secrets_file": "s", "env_file": ".env", "tui": {"theme": "dark"}
}`)
	test := jobNamed(cfg, "test")
	if test == nil || test.Run != "make test" || test.Install != "make deps" || test.Image != "golang" {
		t.Errorf("test: %+v", test)
	}
	for _, j := range cfg.Jobs {
		if j.Name != "test" && j.Kind == "test" || strings.HasPrefix(j.Name, "gha:") || strings.HasPrefix(j.Name, "hadolint") || j.Kind == "image-scan" || j.Name == "golangci-lint" || j.Name == "vet" {
			t.Errorf("a job the old config had off or replaced is there: %s", j.Name)
		}
	}
	if jobNamed(cfg, "versions") == nil || jobNamed(cfg, "secret-scan") == nil || jobNamed(cfg, "guardrails") == nil {
		t.Error("versions, secret-scan and guardrails must stay")
	}
	if r := cfg.Runner; r.PIDs != 99 || r.Mirror != "mirror.example" || r.Unpinned != "refuse" {
		t.Errorf("limits and image rules: %+v", r)
	}
	if jobNamed(cfg, "sast-registry") == nil || !slices.Contains(cfg.Runner.Registry, "semgrep.dev") {
		t.Error("sast was on, so its job must be there and able to fetch the rules")
	}
	if !cfg.Runner.AllowSocket || cfg.Runner.Pull != "always" || cfg.Runner.Runtime != "podman" || cfg.Runner.Memory != "3g" || cfg.Runner.CPUs != "2" {
		t.Errorf("runner: %+v", cfg.Runner)
	}
	want := []string{"docker.allow_socket_mount", "members", "platforms.github.enabled", "platforms.gitlab.base_url", "project.test_cmd", "secrets_file",
		"stages.clean-clone", "stages.sast", "stages.sast.options", "stages.secrets", "surprise.deep", "tools.eslint.image", "tui.theme"}
	var got []string
	for k := range notes {
		got = append(got, k)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("listed   %v\nshould be %v", got, want)
	}
}

func TestLegacyShellTool(t *testing.T) {
	cfg, notes := convert(t, "ci-local.config.json", `{"test_cmd": "go test ./...", "remote_url": "x", "stages": ["actionlint", "secrets", "nope"]}`)
	if jobNamed(cfg, "test") == nil || jobNamed(cfg, "workflow-lint-github") == nil || jobNamed(cfg, "versions") != nil || jobNamed(cfg, "govulncheck") != nil {
		t.Errorf("jobs: %+v", cfg.Jobs)
	}
	if len(notes) != 4 || notes["remote_url"] == "" || notes["test_cmd"] == "" || notes["stages.clean-clone"] == "" || notes["stages.nope"] == "" {
		t.Errorf("listed: %v", notes)
	}
}

func TestFlowForge(t *testing.T) {
	cfg, notes := convert(t, "flowforge.toml", "# comment\nprofile = \"hardened\"\nsandbox = 'runsc' # gVisor\nnetwork = \"bridge\"\nmax_concurrent = 4\ncpu_limit = 2.0\nmemory_limit = \"2g\"\npids_limit = 512\ntimeout_seconds = 1_200\nrunner_image = \"ubuntu:24.04\"\nodd = 1\n")
	if r := cfg.Runner; r.Parallel != 4 || r.Memory != "2g" || r.CPUs != "2.0" || r.Timeout != "1200s" || r.PIDs != 512 || r.OCIRuntime != "runsc" || cfg.Images["base"] != "ubuntu:24.04" {
		t.Errorf("runner %+v, images %v", r, cfg.Images)
	}
	gha := 0
	for _, j := range cfg.Jobs {
		if strings.HasPrefix(j.Name, "gha:") {
			gha++
			if j.Network != "none" {
				t.Errorf("a hardened profile has no network: %s has %s", j.Name, j.Network)
			}
		}
	}
	if gha == 0 {
		t.Error("the workflow's job is missing")
	}
	if len(notes) != 1 || notes["odd"] == "" {
		t.Errorf("listed: %v", notes)
	}
}

func TestAFileThatCannotBeReadIsAnError(t *testing.T) {
	for name, bodies := range map[string][]string{
		"probaci.json":   {"{", `{"stages": [{"enabled": true}]}`},
		"flowforge.toml": {"a = [1, 2]", "nonsense", "max_concurrent = \"x\"", "a = \"unclosed", "[[t]]"},
	} {
		for _, body := range bodies {
			dir := t.TempDir()
			testutil.Write(t, dir, map[string]string{name: body})
			det, err := app.Detect(app.DetectInput{Path: dir})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := migrate.Apply(filepath.Join(dir, name), det.Result, app.Propose(det)); err == nil {
				t.Errorf("%s %q was accepted", name, body)
			}
		}
	}
}
