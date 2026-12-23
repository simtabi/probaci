package src_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The launcher runs against a stand-in runtime that logs its arguments, under each
// bash there is: macOS ships 3.2, which treats an empty array as unset.
func TestSandboxLauncherStartsAndCleansUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // a bash script for macOS and Linux
	}
	script, err := filepath.Abs("../bin/probaci-sandbox")
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, bash := range []string{"/bin/bash", "/usr/bin/bash", "/opt/homebrew/bin/bash"} {
		if _, err := os.Stat(bash); err != nil {
			continue
		}
		ran++
		for name, env := range map[string][]string{
			"defaults":      nil,
			"extra host":    {"PROBACI_ALLOW=api.example.test"},
			"session fails": {"SESSION_EXIT=7"},
		} {
			dir := t.TempDir()
			rt, log := filepath.Join(dir, "rt"), filepath.Join(dir, "log")
			fake := "#!/bin/sh\necho \"$*\" >> '" + log + "'\ncase \"$*\" in *'--user 10001'*) exit \"${SESSION_EXIT:-0}\";; esac\nexit 0\n"
			if err := os.WriteFile(rt, []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bash, script, dir, "--", "agent", "--flag")
			cmd.Env = append(append(os.Environ(), "PROBACI_RUNTIME="+rt, "PROBACI_ALLOW=", "PROBACI_DOCKER_SOCKET=0"), env...)
			out, err := cmd.CombinedOutput()
			code := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			want := 0
			if name == "session fails" {
				want = 7
			}
			b, _ := os.ReadFile(log)
			got := string(b)
			if code != want {
				t.Errorf("%s, %s: exit %d, want %d\n%s%s", bash, name, code, want, out, got)
			}
			for _, w := range []string{"network create --internal probaci-sbx-", "egress-proxy --listen", "--read-only", "agent --flag", "rm -f probaci-sbx-", "network rm probaci-sbx-"} {
				if !strings.Contains(got, w) {
					t.Errorf("%s, %s: no %q in\n%s%s", bash, name, w, out, got)
				}
			}
			if name == "extra host" && !strings.Contains(got, "--allow api.example.test") {
				t.Errorf("%s: the extra host was dropped\n%s", bash, got)
			}
			if strings.Contains(got, "docker.sock") {
				t.Errorf("%s: the host socket was mounted unasked", bash)
			}
		}
	}
	if ran == 0 {
		t.Fatal("no bash found, so nothing was checked")
	}
}
