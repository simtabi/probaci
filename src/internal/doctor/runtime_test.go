package doctor_test

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/doctor"
)

// runtimeCheck runs doctor with the given programs on PATH, of which only those in
// up answer, and returns the container-runtime check and the programs asked.
func runtimeCheck(t *testing.T, r config.Runner, onPath, up []string) (doctor.Check, bool, []string) {
	t.Helper()
	look, probe := doctor.LookPath, doctor.Probe
	t.Cleanup(func() { doctor.LookPath, doctor.Probe = look, probe })
	freeSpace(t, 100)
	in := func(list []string, s string) bool {
		for _, x := range list {
			if x == s {
				return true
			}
		}
		return false
	}
	doctor.LookPath = func(f string) (string, error) {
		if f == "git" || in(onPath, f) {
			return "/bin/" + f, nil
		}
		return "", exec.ErrNotFound
	}
	var asked []string
	doctor.Probe = func(name string, args ...string) (string, error) {
		asked = append(asked, name)
		format := args[len(args)-1]
		if in(up, name) && args[0] == "info" { // on Linux doctor warns about a rootful one
			return map[bool]string{true: "true", false: `["name=rootless"]`}[name == "podman"], nil
		}
		// podman and nerdctl have no Server.Platform, so the template fails there.
		if !in(up, name) || name != "docker" && strings.Contains(format, "Platform") {
			return "cannot connect", errors.New("exit 1")
		}
		return "5.0.0", nil
	}
	rep := doctor.Run(t.TempDir(), &config.Config{Runner: r}, nil)
	for _, c := range rep.Checks {
		if c.Name == "container-runtime" {
			return c, rep.OK, asked
		}
	}
	return doctor.Check{}, rep.OK, asked
}

func TestDoctorChecksTheConfiguredRuntime(t *testing.T) {
	both := []string{"docker", "podman", "nerdctl"}
	for _, name := range []string{"podman", "nerdctl"} {
		c, ok, asked := runtimeCheck(t, config.Runner{Isolation: "container", Runtime: name}, both, []string{name})
		if c.Status != "ok" || !ok || !strings.HasPrefix(c.Detail, name) {
			t.Errorf("runtime: %s is up, docker is stopped: %+v", name, c)
		}
		for _, a := range asked {
			if a != name {
				t.Errorf("runtime: %s, but doctor asked %s", name, a)
			}
		}
	}
	c, ok, _ := runtimeCheck(t, config.Runner{Isolation: "container", Runtime: "podman"}, []string{"docker"}, []string{"docker"})
	if c.Status != "fail" || ok || !strings.Contains(c.Detail, "podman") {
		t.Errorf("the configured runtime is missing: %+v", c)
	}
	c, _, _ = runtimeCheck(t, config.Runner{Isolation: "container", Runtime: "auto"}, both, []string{"docker"})
	if c.Status != "ok" || !strings.HasPrefix(c.Detail, "docker") {
		t.Errorf("auto takes the first on PATH: %+v", c)
	}
}

func TestAStoppedRuntimeOnlyWarnsUnderHostIsolation(t *testing.T) {
	c, ok, _ := runtimeCheck(t, config.Runner{Isolation: "host", Runtime: "auto"}, []string{"docker"}, nil)
	if c.Status != "warn" || c.Fix == "" || !ok {
		t.Errorf("host isolation needs no runtime: %+v, ok %v", c, ok)
	}
	c, ok, _ = runtimeCheck(t, config.Runner{Isolation: "container", Runtime: "auto"}, []string{"docker"}, nil)
	if c.Status != "fail" || ok {
		t.Errorf("container isolation does: %+v, ok %v", c, ok)
	}
}

// freeSpace makes doctor see a disk with that many GiB free, whatever this one has.
func freeSpace(t *testing.T, gib uint64) {
	t.Helper()
	free := doctor.FreeBytes
	t.Cleanup(func() { doctor.FreeBytes = free })
	doctor.FreeBytes = func(string) (uint64, bool) { return gib << 30, true }
}

func TestAFullDiskFails(t *testing.T) {
	for gib, want := range map[uint64]string{4: "fail", 5: "warn", 19: "warn", 20: "ok"} {
		freeSpace(t, gib)
		got := ""
		for _, c := range doctor.Run(t.TempDir(), nil, nil).Checks {
			if c.Name == "disk" {
				got = c.Status
			}
		}
		if got != want {
			t.Errorf("%d GiB free: %q, want %q", gib, got, want)
		}
	}
}
