package settings

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func project(t *testing.T, runner string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte("version: 1\nrunner: {"+runner+"}\njobs:\n  - {name: a, kind: custom, tiers: [full], network: registry, run: 'true'}\n"), "x")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	testutil.Write(t, dir, map[string]string{name: text})
}

// system points the system's folder at an empty one and returns it.
func system(t *testing.T) string {
	t.Helper()
	testutil.Isolate(t)
	dir, old := t.TempDir(), systemDir
	systemDir = func() string { return dir }
	t.Cleanup(func() { systemDir = old })
	return dir
}

func TestLaterLayersWin(t *testing.T) {
	sys, root := system(t), t.TempDir()
	write(t, sys, File, "cpus: '1'\nmemory: 1g\nparallel: 3\nruntime: podman\n")
	write(t, os.Getenv("LOCAL_CI_CONFIG_DIR"), File, "# mine\nmemory: 2g\nparallel: 5\npull: always\n")
	c := project(t, "parallel: 7")
	before := c.Hash()
	relaxed, err := Apply(c, root, Overrides{})
	r := c.Runner
	if err != nil || len(relaxed) != 0 || r.CPUs != "1" || r.Memory != "2g" || r.Parallel != 7 || r.Runtime != "podman" || r.Pull != "always" {
		t.Errorf("%+v, relaxed %v, %v", r, relaxed, err)
	}
	if c.Hash() != before {
		t.Error("this machine's settings changed the hash of the reviewed configuration")
	}
	write(t, root, ".env", "APP_KEY=x\nLOCAL_CI_CPUS=\"6\"\nLOCAL_CI_MEMORY=6g\nLOCAL_CI_STATE_DIR=/elsewhere\n")
	t.Setenv("LOCAL_CI_MEMORY", "7g")
	c = project(t, "cpus: '2', memory: 3g")
	if relaxed, err := Apply(c, root, Overrides{Pull: "never"}); err != nil || len(relaxed) != 0 || c.Runner.CPUs != "6" || c.Runner.Memory != "7g" || c.Runner.Pull != "never" {
		t.Errorf("%+v, relaxed %v, %v", c.Runner, relaxed, err)
	}
	if mine, err := Load(); err != nil || StateDir(mine) != "" {
		t.Errorf("the project's .env chose where runs are written: %q %v", StateDir(mine), err)
	}
}

func TestWhatRelaxesTheReviewedRulesIsSaid(t *testing.T) {
	system(t)
	signed := "image_signer: {identity: a, issuer: b}, unpinned_images: refuse"
	pinned := func(t *testing.T) *config.Config {
		c, err := config.Parse([]byte("version: 1\nrunner: {"+signed+"}\nimages: {base: 'x@sha256:"+strings.Repeat("a", 64)+"'}\njobs:\n  - {name: a, kind: custom, tiers: [full], run: 'true'}\n"), "x")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for name, tt := range map[string]struct {
		env   map[string]string
		flags Overrides
		c     func(*testing.T) *config.Config
		says  string
		check func(*config.Config) bool
	}{
		"no container": {env: map[string]string{"LOCAL_CI_NO_CONTAINER": "1"}, says: "without a container", check: func(c *config.Config) bool { return c.Runner.Isolation == "host" }},
		"network":      {env: map[string]string{"LOCAL_CI_NETWORK": "open"}, says: "network open", check: func(c *config.Config) bool { return c.JobNetwork(c.Jobs[0]) == "open" }},
		"hardened":     {flags: Overrides{Profile: "hardened"}, says: "profile hardened", check: func(c *config.Config) bool { return c.JobNetwork(c.Jobs[0]) == "none" }},
		"hardened with network": {flags: Overrides{Profile: "hardened", AllowNetwork: true}, says: "allow_network", check: func(c *config.Config) bool {
			return c.JobNetwork(c.Jobs[0]) == "registry"
		}},
		"timeout":       {env: map[string]string{"LOCAL_CI_TIMEOUT": "90m"}, says: "timeout 90m", check: func(c *config.Config) bool { return c.JobTimeout(c.Jobs[0]).Minutes() == 90 }},
		"verify images": {env: map[string]string{"LOCAL_CI_VERIFY_IMAGES": "off"}, c: pinned, says: "not verified", check: func(c *config.Config) bool { return c.Runner.Signer == nil }},
		"another pull": {env: map[string]string{"LOCAL_CI_PULL": "never"}, c: func(t *testing.T) *config.Config { return project(t, "pull: always") }, says: "pull never instead of always",
			check: func(c *config.Config) bool { return c.Runner.Pull == "never" }},
		"another oci runtime": {env: map[string]string{"LOCAL_CI_OCI_RUNTIME": "runc"}, c: func(t *testing.T) *config.Config { return project(t, "oci_runtime: runsc") }, says: "runc instead of runsc",
			check: func(c *config.Config) bool { return c.Runner.OCIRuntime == "runc" }},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			c := project(t, "")
			if tt.c != nil {
				c = tt.c(t)
			}
			relaxed, err := Apply(c, t.TempDir(), tt.flags)
			if err != nil || !slices.ContainsFunc(relaxed, func(s string) bool { return strings.Contains(s, tt.says) }) || !tt.check(c) {
				t.Errorf("relaxed %v, %+v, %v", relaxed, c.Runner, err)
			}
		})
	}
	c := project(t, "")
	if relaxed, err := Apply(c, t.TempDir(), Overrides{OCIRuntime: "runsc"}); err != nil || len(relaxed) != 0 || c.Runner.OCIRuntime != "runsc" {
		t.Errorf("a stricter runtime: relaxed %v, %v", relaxed, err)
	}
}

func TestVerifyingImagesNeedsASigner(t *testing.T) {
	system(t)
	t.Setenv("LOCAL_CI_VERIFY_IMAGES", "on")
	if _, err := Apply(project(t, ""), t.TempDir(), Overrides{}); exitcode.Of(err) != exitcode.ConfigError {
		t.Error(err)
	}
	c := project(t, "image_signer: {identity: a, issuer: b, advice: true}")
	if relaxed, err := Apply(c, t.TempDir(), Overrides{}); err != nil || len(relaxed) != 0 || c.Runner.Signer.Advice {
		t.Errorf("relaxed %v, %+v, %v", relaxed, c.Runner.Signer, err)
	}
}

func TestAWrongSettingIsRefusedByName(t *testing.T) {
	system(t)
	for text, want := range map[string]string{
		"pull: sometimes": "pull", "colour: red": "colour", "memory: lots": "memory", "parallel: 99": "parallel", "tui: {refresh_hz: 90}": "refresh_hz",
		"state_dir: runs": "state_dir", "oci_runtime: --privileged": "oci_runtime", "tui: {theme: neon}": "tui.theme", "vcs: rcs": "vcs", "cpus: many": "cpus",
	} {
		if err := Check([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	for k, v := range map[string]string{"LOCAL_CI_NETWORK": "wide", "LOCAL_CI_PARALLEL": "x", "LOCAL_CI_NO_CONTAINER": "maybe", "LOCAL_CI_TIMEOUT": "-1m", "LOCAL_CI_OCI_RUNTIME": "--privileged"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := Apply(project(t, ""), t.TempDir(), Overrides{}); exitcode.Of(err) != exitcode.Usage {
				t.Error(err)
			}
		})
	}
	write(t, os.Getenv("LOCAL_CI_CONFIG_DIR"), File, "pull: sometimes\n")
	if _, err := Load(); exitcode.Of(err) != exitcode.ConfigError || !strings.Contains(err.Error(), filepath.Join(os.Getenv("LOCAL_CI_CONFIG_DIR"), File)) {
		t.Error(err)
	}
}
