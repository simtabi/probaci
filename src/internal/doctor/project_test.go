package doctor_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func byName(r doctor.Report) map[string]doctor.Check {
	out := map[string]doctor.Check{}
	for _, c := range r.Checks {
		out[c.Name] = c
	}
	return out
}

func TestDoctorDescribesTheProject(t *testing.T) {
	dir := testutil.Repo(t, map[string]string{
		"package.json": `{"name":"a"}`, "api/go.mod": "module x\n", "api/x.go": "package x\n",
		".github/workflows/ci.yml": "on: push\n", ".gitlab-ci.yml": "a: 1\n",
	})
	got := byName(doctor.Run(dir, nil, nil))
	for name, want := range map[string]string{"languages": "go, javascript", "version-control": "git", "ci-platforms": "github, gitlab"} {
		if c := got[name]; c.Status != "ok" || c.Detail != want {
			t.Errorf("%s: %+v", name, c)
		}
	}
	for name, tool := range map[string]string{"linter:.": "eslint", "linter:api": "golangci-lint"} {
		if c := got[name]; c.Status != "warn" || !strings.Contains(c.Detail, tool) || c.Fix == "" {
			t.Errorf("%s: %+v", name, c)
		}
	}
	if _, ok := got["runs"]; ok {
		t.Error("there are no runs to report")
	}
	testutil.Write(t, dir, map[string]string{"package.json": `{"name":"a","devDependencies":{"oxlint":"1"}}`, "api/.golangci.yml": "version: 2\n"})
	got = byName(doctor.Run(dir, nil, nil))
	for _, name := range []string{"linter:.", "linter:api"} {
		if c, ok := got[name]; ok {
			t.Errorf("%s has a linter: %+v", name, c)
		}
	}
}

func TestDoctorNoticesPiledUpRuns(t *testing.T) {
	dir := t.TempDir()
	add := func(from, to int) {
		for i := from; i < to; i++ {
			if err := os.MkdirAll(filepath.Join(dir, ".probaci", "runs", "20260101T0000"+string(rune('0'+i/10))+string(rune('0'+i%10))+"Z-abcdef"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(0, 50)
	if c, ok := byName(doctor.Run(dir, nil, nil))["runs"]; ok {
		t.Errorf("50 runs are fine: %+v", c)
	}
	add(50, 51)
	if c := byName(doctor.Run(dir, nil, nil))["runs"]; c.Status != "warn" || !strings.Contains(c.Detail, "51 runs") || !strings.Contains(c.Fix, "probaci clean") {
		t.Errorf("%+v", c)
	}
}

func TestDoctorSaysWhoseRightsTheRuntimeHas(t *testing.T) {
	look, probe := doctor.LookPath, doctor.Probe
	t.Cleanup(func() { doctor.LookPath, doctor.Probe = look, probe })
	system := doctor.GOOS
	t.Cleanup(func() { doctor.GOOS = system })
	doctor.LookPath = func(f string) (string, error) { return "/bin/" + f, nil }
	for _, doctor.GOOS = range []string{"darwin", "linux"} {
		for _, c := range []struct{ bin, answer, want string }{
			{"docker", `["name=seccomp,profile=builtin","name=rootless"]`, "rootless"},
			{"docker", `["name=seccomp,profile=builtin"]`, "rootful"},
			{"podman", "true", "rootless"},
			{"podman", "false", "rootful"},
			{"podman", "time=\"now\" level=warning msg=\"x\"\ntrue", "rootless"},
			{"nerdctl", `["name=rootless"]`, "rootless"},
			{"docker", "", ""}, // no answer: nothing is claimed
		} {
			doctor.Probe = func(_ string, args ...string) (string, error) {
				if f := args[len(args)-1]; strings.Contains(f, "SecurityOptions") || strings.Contains(f, "Rootless") {
					if c.answer == "" {
						return "no such field", errors.New("exit 1")
					}
					return c.answer, nil
				}
				return "5.0.0", nil
			}
			got := byName(doctor.Run(t.TempDir(), &config.Config{Runner: config.Runner{Isolation: "container", Runtime: c.bin}}, nil))["container-runtime"]
			if doctor.GOOS == "linux" {
				if warned := got.Status == "warn"; warned != (c.want == "rootful") || warned && !strings.Contains(got.Fix, "rootless") {
					t.Errorf("%s answering %q on Linux: %+v", c.bin, c.answer, got)
				}
				continue
			}
			if got.Status != "ok" || c.want != "" && !strings.Contains(got.Detail, c.want) || c.want == "" && strings.Contains(got.Detail, "root") {
				t.Errorf("%s answering %q: %+v", c.bin, c.answer, got)
			}
		}
	}
}

func TestDoctorSaysThatMatrixHasNoEffect(t *testing.T) {
	cfg := &config.Config{Matrix: []config.MatrixEntry{{Name: "arm"}}}
	if c := byName(doctor.Run(t.TempDir(), cfg, nil))["matrix"]; c.Status != "warn" || !strings.Contains(c.Detail, "no effect") {
		t.Errorf("%+v", c)
	}
	if c, ok := byName(doctor.Run(t.TempDir(), &config.Config{}, nil))["matrix"]; ok {
		t.Errorf("nothing to warn about: %+v", c)
	}
}

func TestDoctorSeesALintJobInTheConfiguration(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"go.mod": "module x\n\ngo 1.27\n", "x.go": "package x\n"})
	for _, tc := range []struct {
		job  config.Job
		warn bool
	}{{config.Job{Run: "go vet ./..."}, true}, {config.Job{Run: "golangci-lint run"}, false}, {config.Job{Kind: "lint", Run: "revive ./..."}, false}, {config.Job{Kind: "lint", Dir: "web", Run: "x"}, true}} {
		_, warned := byName(doctor.Run(dir, &config.Config{Jobs: []config.Job{tc.job}}, nil))["linter:."]
		if warned != tc.warn {
			t.Errorf("%+v: warned %v", tc.job, warned)
		}
	}
}

func TestDoctorLooksForCosignWhenImagesMustBeSigned(t *testing.T) {
	look := doctor.LookPath
	t.Cleanup(func() { doctor.LookPath = look })
	signed := &config.Config{Runner: config.Runner{Signer: &config.ImageSigner{Identity: "ci@example.test", Issuer: "x"}}}
	for _, there := range []bool{true, false} {
		doctor.LookPath = func(f string) (string, error) {
			if !there {
				return "", errors.New("not found")
			}
			return "/bin/" + f, nil
		}
		want := map[bool]string{true: "ok", false: "fail"}[there]
		if c := byName(doctor.Run(t.TempDir(), signed, nil))["cosign"]; c.Status != want {
			t.Errorf("cosign there %v: %+v", there, c)
		}
	}
	if c, ok := byName(doctor.Run(t.TempDir(), &config.Config{}, nil))["cosign"]; ok {
		t.Errorf("no signer is asked for: %+v", c)
	}
}

func TestDoctorSaysWhatHasNoEffectAndWhatIsNotVerified(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".probaci/approvals.yml": "approvals: []\n"})
	cfg := &config.Config{}
	cfg.Guardrails.ApprovalsFile = ".probaci/approvals.yml"
	if c := byName(doctor.Run(dir, cfg, nil))["approvals"]; c.Status != "warn" || !strings.Contains(c.Detail, "name") || !strings.Contains(c.Fix, "require_signed_approvals") {
		t.Errorf("%+v", c)
	}
	cfg.Guardrails.RequireSignedApprovals = true
	if c := byName(doctor.Run(dir, cfg, nil))["approvals"]; c.Status != "ok" {
		t.Errorf("%+v", c)
	}
	if c, there := byName(doctor.Run(t.TempDir(), cfg, nil))["approvals"]; there {
		t.Errorf("there are no approvals: %+v", c)
	}
}

func TestDoctorSaysThatAServicesPortHasNoEffect(t *testing.T) {
	cfg := &config.Config{Services: map[string]config.Service{"db": {Image: "postgres:17", Port: 5433}, "cache": {Image: "redis:8"}}}
	got := byName(doctor.Run(t.TempDir(), cfg, nil))
	if c := got["service-port:db"]; c.Status != "warn" || !strings.Contains(c.Detail, "no effect") {
		t.Errorf("%+v", c)
	}
	if c, ok := got["service-port:cache"]; ok {
		t.Errorf("nothing to warn about: %+v", c)
	}
}
