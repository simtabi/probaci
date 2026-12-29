package doctor_test

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/doctor"
)

func TestDoctorOnWindowsLooksForAShellAndNamesNoHomebrew(t *testing.T) {
	look, shell, goos := doctor.LookPath, doctor.Shell, doctor.GOOS
	t.Cleanup(func() { doctor.LookPath, doctor.Shell, doctor.GOOS = look, shell, goos })
	doctor.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	missing := func() (string, error) { return "", errors.New("no sh found") }
	found := func() (string, error) { return "sh", nil }
	for _, c := range []struct {
		goos, isolation string
		shell           func() (string, error)
		want            string
	}{
		{"windows", "container", missing, "warn"},
		{"windows", "host", missing, "fail"},
		{"windows", "host", found, "ok"},
		{"linux", "host", missing, ""},
	} {
		doctor.GOOS, doctor.Shell = c.goos, c.shell
		got, brew := "", 0
		for _, check := range doctor.Run(t.TempDir(), &config.Config{Runner: config.Runner{Isolation: c.isolation}}, nil).Checks {
			if check.Name == "shell" {
				got = check.Status
			}
			if strings.Contains(check.Fix, "brew ") {
				brew++
			}
		}
		if got != c.want {
			t.Errorf("%s, %s: %q, want %q", c.goos, c.isolation, got, c.want)
		}
		if (brew > 0) == (c.goos == "windows") {
			t.Errorf("%s: %d fixes name Homebrew", c.goos, brew)
		}
	}
}

func TestDoctorSaysWhatPowerShellCanDoWithoutSh(t *testing.T) {
	look, shell, goos := doctor.LookPath, doctor.Shell, doctor.GOOS
	t.Cleanup(func() { doctor.LookPath, doctor.Shell, doctor.GOOS = look, shell, goos })
	doctor.GOOS = "windows"
	doctor.Shell = func() (string, error) { return "", errors.New("no sh found") }
	doctor.LookPath = func(name string) (string, error) {
		if name == "powershell" {
			return name, nil
		}
		return "", exec.ErrNotFound
	}
	for _, check := range doctor.Run(t.TempDir(), &config.Config{Runner: config.Runner{Isolation: "host"}}, nil).Checks {
		if check.Name == "shell" && (check.Status != "warn" || !strings.Contains(check.Detail, "PowerShell")) {
			t.Errorf("%+v", check)
		}
	}
}
