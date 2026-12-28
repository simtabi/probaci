package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
)

// The official Rust images have neither clippy nor rustfmt. The install fetches them into
// the cache, and a later job, which has no network, finds them there.
func TestTheRustToolsTheImageLacksAreFetchedOnce(t *testing.T) {
	for name, c := range map[string]struct {
		rustc string // what the image's rustc says; nothing when the project names another version
		calls string
	}{
		"the image's version": {"rustc 1.99.1 (58cf8f9c3 2026-10-13)", "toolchain install 1.99.1 --profile minimal --no-self-update -c clippy -c rustfmt\n"},
		"the project's own":   {"", "toolchain install --no-self-update\ncomponent add clippy rustfmt\n"},
	} {
		t.Run(name, func(t *testing.T) {
			bin, cache := t.TempDir(), t.TempDir()
			for file, text := range map[string]string{
				"rustc":  "[ -n '" + c.rustc + "' ] && echo '" + c.rustc + "'",
				"rustup": `echo "$*" >> "$CARGO_HOME/calls"; mkdir -p "$RUSTUP_HOME"; : > "$RUSTUP_HOME/ready"`,
				// cargo itself works; its tools do so only once they are in the cache.
				"cargo": `[ "$1" = --version ] || [ -n "$RUSTUP_HOME" ] && [ -e "$RUSTUP_HOME/ready" ] && echo "ran $*"`,
			} {
				if err := os.WriteFile(filepath.Join(bin, file), []byte("#!/bin/sh\n"+text+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			j := config.Job{Install: "cargo fetch --locked", Run: "cargo clippy --workspace"}
			for _, command := range []string{j.Install, j.Run} {
				cmd := exec.Command("/bin/sh", "-c", fetchRustTools(j)+command)
				cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "CARGO_HOME=" + cache}
				out, err := cmd.CombinedOutput()
				if want := "ran " + strings.TrimPrefix(command, "cargo ") + "\n"; err != nil || string(out) != want {
					t.Errorf("%v %q, want %q", err, out, want)
				}
			}
			if calls, _ := os.ReadFile(filepath.Join(cache, "calls")); string(calls) != c.calls {
				t.Errorf("rustup calls: %q", calls)
			}
		})
	}
	if got := fetchRustTools(config.Job{Install: "npm ci", Run: "npm test"}); got != "" {
		t.Errorf("a job without cargo: %s", got)
	}
}
