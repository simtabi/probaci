package migrate_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func hasJob(cfg *config.Config, match func(config.Job) bool) bool {
	for _, j := range cfg.Jobs {
		if match(j) {
			return true
		}
	}
	return false
}

// The generated coverage job reads what the generated test job writes. A command
// of the project's own writes nothing of the kind, so every run failed.
func TestAnOwnTestCommandLeavesNoCoverageJobBehind(t *testing.T) {
	for name, body := range map[string]string{"probaci.json": `{"project": {"test_cmd": "make test"}}`, "ci-local.config.json": `{"test_cmd": "make test"}`} {
		cfg, notes := convert(t, name, body)
		if cfg.Coverage != nil || hasJob(cfg, func(j config.Job) bool { return j.Builtin == "coverage" }) {
			t.Errorf("%s: coverage is still checked: %+v", name, cfg.Coverage)
		}
		found := false
		for k, why := range notes {
			found = found || strings.HasSuffix(k, "test_cmd") && strings.Contains(why, "coverage") && strings.Contains(why, "not counted")
		}
		if !found {
			t.Errorf("%s: not listed: %v", name, notes)
		}
	}
}

func TestMemoryInEveryFormDockerTakes(t *testing.T) {
	t.Parallel()
	for old, want := range map[string]string{
		"3g": "3g", "512M": "512m", "2gb": "2g", "1.5g": "1536m", "536870912": "512m", "2G": "2g", "2GiB": "2g", "1000": "1k", "700k": "700k", "1t": "1024g",
	} {
		for name, body := range map[string]string{"probaci.json": `{"docker": {"resources": {"memory": "` + old + `"}}}`, "flowforge.toml": `memory_limit = "` + old + `"`} {
			cfg, notes := convert(t, name, body)
			if cfg.Runner.Memory != want || len(notes) != 0 {
				t.Errorf("%s %q: %q, %v; want %q", name, old, cfg.Runner.Memory, notes, want)
			}
		}
	}
	for _, old := range []string{"lots", "0", "-1g", "99999999999t"} {
		if cfg, notes := convert(t, "flowforge.toml", `memory_limit = "`+old+`"`); len(cfg.Runner.Memory) > 6 || cfg.Runner.Memory == old || notes["memory_limit"] == "" {
			t.Errorf("%q: %q %v", old, cfg.Runner.Memory, notes)
		}
	}
}

// probaci 0.1's list was the whole pipeline: a stage it left out did not run.
func TestStagesLeftOutOfTheListAreOff(t *testing.T) {
	cfg, notes := convert(t, "probaci.json", `{"stages": [{"name": "lint", "enabled": true}]}`)
	for _, j := range cfg.Jobs {
		if strings.HasPrefix(j.Name, "gha:") || strings.HasPrefix(j.Name, "workflow-lint-") || strings.Contains(j.Name, "hadolint") || j.Kind == "audit" || j.Kind == "image-scan" || j.Name == "versions" {
			t.Errorf("%s runs", j.Name)
		}
	}
	if !hasJob(cfg, func(j config.Job) bool { return j.Kind == "lint" }) {
		t.Error("lint is gone")
	}
	if notes["stages.secrets"] == "" || notes["stages.clean-clone"] == "" {
		t.Errorf("what runs all the same is listed: %v", notes)
	}
	before, _ := convert(t, "probaci.json", `{}`)
	if empty, _ := convert(t, "probaci.json", `{"stages": []}`); len(empty.Jobs) != len(before.Jobs) {
		t.Error("an empty list is the default list")
	}
}

func TestAStageThatIsOnButHasNoJobIsListed(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"README.md": "x\n"})
	stages := []string{"workflow-lint", "versions", "lint", "audit", "sast", "dockerfile-lint", "yaml-lint", "container-scan", "commitlint", "workflow-run"}
	cfg, notes := apply(t, dir, "probaci.json", `{"stages": [{"name": "`+strings.Join(stages, `", "enabled": true}, {"name": "`)+`", "enabled": true}]}`)
	for _, s := range stages {
		if s == "container-scan" {
			if !hasJob(cfg, func(j config.Job) bool { return j.Name == "fs-scan" }) {
				t.Error("container-scan is on and has no job")
			}
			continue
		}
		if notes["stages."+s] == "" {
			t.Errorf("%s is on, has no job and is not listed", s)
		}
	}
}

func TestNoSettingGoesWithoutAWord(t *testing.T) {
	t.Parallel()
	for body, key := range map[string]string{
		`{"docker": {"backend": "lxc"}}`:                                                 "docker.backend",
		`{"docker": {"resources": {"pids_limit": 5}}}`:                                   "docker.resources.pids_limit",
		`{"docker": {"enabled": false}}`:                                                 "docker.enabled",
		`{"version": 9}`:                                                                 "version",
		`{"security": {"registry_mirror": "https://mirror.example"}}`:                    "security.registry_mirror",
		`{"security": {"verify_images": "strict", "cosign_identity": "a@example.test"}}`: "security.cosign_identity",
		`{"platforms": {"nope": {"enabled": true}}}`:                                     "platforms.nope.enabled",
		`{"platforms": {"github": {"enabled": false}}}`:                                  "platforms.github.enabled",
		`{"platforms": {"github": {"token_env": "GITLAB_TOKEN"}}}`:                       "platforms.github.token_env",
		`{"stages": [{"name": "lint", "enabled": true, "image": "x"}]}`:                  "stages.lint.image",
		`{"stages": [{"name": "lint", "enabled": true, "options": "--fast"}]}`:           "stages.lint.options",
		`{"secrets_file": "other"}`:                                                      "secrets_file",
	} {
		if _, notes := convert(t, "probaci.json", body); notes[key] == "" {
			t.Errorf("%s: %s is not listed: %v", body, key, notes)
		}
	}
	for body, key := range map[string]string{
		`profile = "paranoid"`: "profile", `network = "bridge"`: "network", `allow_network = true`: "network", `pids_limit = 5`: "pids_limit",
	} {
		if _, notes := convert(t, "flowforge.toml", body); notes[key] == "" {
			t.Errorf("%s: %s is not listed: %v", body, key, notes)
		}
	}
	cfg, notes := convert(t, "probaci.json", `{"security": {"cosign_identity": "a@example.test", "cosign_issuer": "https://issuer.example"}}`)
	if s := cfg.Runner.Signer; s == nil || !s.Advice || s.Identity != "a@example.test" || len(notes) != 0 {
		t.Errorf("signatures were advice: %+v, %v", s, notes)
	}
	cfg, _ = convert(t, "probaci.json", `{"platforms": {"github": {"enabled": false}}}`)
	if !hasJob(cfg, func(j config.Job) bool { return j.Name == "workflow-lint-github" }) {
		t.Error("probaci 0.1 never read platforms, so the check must stay")
	}
}

func TestAValuesFileThatIsThereIsListed(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, project)
	if _, notes := apply(t, dir, "probaci.json", `{"secrets_file": ".probaci/secrets"}`); notes["secrets_file"] != "" {
		t.Errorf("there is no such file: %v", notes)
	}
	testutil.Write(t, dir, map[string]string{".probaci/secrets": "", ".env": ""})
	if _, notes := apply(t, dir, "probaci.json", `{}`); !strings.Contains(notes["secrets_file"], "mask") || notes["env_file"] == "" {
		t.Errorf("listed: %v", notes)
	}
}

func TestInstallCommandReachesTheTests(t *testing.T) {
	cfg, _ := convert(t, "probaci.json", `{"project": {"install_cmd": "make deps", "lint_cmd": "make lint"}}`)
	if j := jobNamed(cfg, "test"); j == nil || j.Install != "make deps" {
		t.Errorf("test: %+v", j)
	}
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"README.md": "x\n"})
	if _, notes := apply(t, dir, "probaci.json", `{"project": {"install_cmd": "make deps"}}`); notes["project.install_cmd"] == "" {
		t.Errorf("no job took it: %v", notes)
	}
}

func TestOldFilesThatAreNotReadAreListed(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"flowforge.toml": "", "ci-local.config.json": "{}"})
	if _, notes := apply(t, dir, "probaci.json", `{}`); notes["flowforge.toml"] == "" || notes["ci-local.config.json"] == "" || notes["probaci.json"] != "" {
		t.Errorf("listed: %v", notes)
	}
}

func TestFlowForgeWorkflowJobs(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    timeout-minutes: 60\n    steps:\n      - run: mkdir -p \"$FLOWFORGE_ARTIFACTS\" && echo built > \"$FLOWFORGE_ARTIFACTS/x\"\n  b:\n    runs-on: ubuntu-latest\n    timeout-minutes: 1\n    steps:\n      - uses: actions/setup-node@v6\n      - run: node -v\n"})
	cfg, notes := apply(t, dir, "flowforge.toml", "timeout_seconds = 61\nrunner_image = \"acme:1\"\n")
	a, b := jobNamed(cfg, "gha:ci:a"), jobNamed(cfg, "gha:ci:b")
	if a == nil || b == nil {
		t.Fatalf("jobs: %+v", cfg.Jobs)
	}
	if a.Timeout != "61s" || b.Timeout != "1m" {
		t.Errorf("timeout_seconds was the most a job could take: %s, %s", a.Timeout, b.Timeout)
	}
	if notes["runner_image"] == "" {
		t.Errorf("%s does not use the runner image: %v", b.Name, notes)
	}
	out := t.TempDir()
	cmd := exec.Command("sh", "-c", a.Run)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "PROBACI_OUT="+out)
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, log)
	}
	if _, err := os.Stat(filepath.Join(out, "x")); err != nil {
		t.Error(err)
	}
}

// A workflow job that happens to be called hadolint is no Dockerfile stage.
func TestAnImportedJobNamedLikeAStageStays(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: push\njobs:\n  hadolint:\n    strategy: {matrix: {f: [A, B]}}\n    steps: [{run: 'echo ${{ matrix.f }}'}]\n  build:\n    needs: hadolint\n    steps: [{run: echo b}]\n"})
	cfg, _ := apply(t, dir, "probaci.json", `{"stages": [{"name": "dockerfile-lint", "enabled": false}, {"name": "workflow-run", "enabled": true}]}`)
	if j := jobNamed(cfg, "gha:ci:build"); j == nil || len(j.Needs) != 2 || jobNamed(cfg, j.Needs[0]) == nil {
		t.Errorf("%+v", cfg.Jobs)
	}
}
