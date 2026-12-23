package incus_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/incus"
)

func TestAuthorizingAKeyKeepsTheLastOne(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the step runs in a Linux guest
	}
	p := incus.Probe{Docker: true, DockerActive: true, Incus: true, IncusInit: true, SSHD: true, SSHActive: true, InDocker: true, InIncusAdmin: true}
	p.User = "ci"
	steps, err := incus.Plan(&p, "ssh-ed25519 NEW ci")
	if err != nil || len(steps) != 1 {
		t.Fatal(steps, err)
	}
	for name, before := range map[string]string{"no file": "", "no newline": "ssh-ed25519 OLD a", "newline": "ssh-ed25519 OLD a\n"} {
		home, bin := t.TempDir(), t.TempDir()
		file := filepath.Join(home, ".ssh", "authorized_keys")
		if before != "" {
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for prog, body := range map[string]string{"getent": "echo ci:x:1:1::" + home + ":/bin/sh", "id": "echo ci", "chown": "true", "install": "for d; do :; done; mkdir -p \"$d\""} {
			if err := os.WriteFile(filepath.Join(bin, prog), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("sh", "-ec", steps[0].Script)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "LOCALCI_USER=ci", "LOCALCI_PUBKEY=ssh-ed25519 NEW ci"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		want := "ssh-ed25519 NEW ci\n"
		if before != "" {
			want = strings.TrimSpace(before) + "\n" + want
		}
		if got, _ := os.ReadFile(file); string(got) != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
