package doctor_test

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/doctor"
)

func TestDoctor(t *testing.T) {
	present := map[string]bool{"git": true, "docker": true}
	doctor.LookPath = func(f string) (string, error) {
		if present[f] {
			return "/bin/" + f, nil
		}
		return "", exec.ErrNotFound
	}
	doctor.Probe = func(name string, args ...string) (string, error) {
		if args[0] == "version" {
			return "29.4.0 Docker Desktop 4.50.0", nil
		}
		return "", errors.New("no")
	}
	cfg := &config.Config{Runner: config.Runner{Isolation: "container"}, VMs: map[string]config.VM{"mac": {Provider: "parallels", Name: "m", Snapshot: "c", OS: "macos"}}, Images: map[string]string{"x": "node:24"}}
	rep := doctor.Run(t.TempDir(), cfg, nil)
	got := map[string]string{}
	for _, c := range rep.Checks {
		got[c.Name] = c.Status
		if c.Status != "ok" && c.Fix == "" && c.Name != "signing-key" {
			t.Errorf("%s has no fix", c.Name)
		}
	}
	for name, want := range map[string]string{"container-runtime": "ok", "docker-desktop-licence": "warn", "vm:mac": "fail", "vm:mac:licence": "warn", "image:x": "warn", "gitleaks": "warn"} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q (%v)", name, got[name], want, got)
		}
	}
	if rep.OK {
		t.Fatal("a missing VM tool must make doctor fail")
	}
	doctor.Probe = func(string, ...string) (string, error) {
		return "Cannot connect to the Docker daemon", errors.New("exit 1")
	}
	rep = doctor.Run(t.TempDir(), nil, nil)
	for _, c := range rep.Checks {
		if c.Name == "container-runtime" && c.Status != "fail" {
			t.Fatal("unreachable daemon must fail")
		}
	}
}
