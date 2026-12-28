package src_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The script runs against stand-ins for curl and gh that serve a release from a folder.
func TestTheInstallScriptInstallsOnlyWhatTheChecksumsName(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // install.ps1 is for Windows
	}
	const program = "#!/bin/sh\ncase $1 in\ninstall) mkdir -p \"$3\" && cp \"$0\" \"$3/probaci\" ;;\n*) echo \"$@\" ;;\nesac\n"
	sum := sha256.Sum256([]byte(program))
	good := hex.EncodeToString(sum[:]) + "  probaci_linux_arm64\n"
	other := sha256.Sum256([]byte("other"))
	const curlLocal = `case "$*" in *releases/latest*) echo "https://github.com/simtabi/probaci/releases/tag/v9.8.7" ;; *)
for a; do last=$a; done; while [ "$1" != -o ]; do shift; done
case "$last" in */v9.8.7/*) cp "$REL/${last##*/}" "$2" ;; *) exit 22 ;; esac ;; esac`
	const ghLocal = `case "$1 $2" in "auth status") ;; "release view") echo v9.8.7 ;; "release download")
while [ "$1" != --dir ]; do shift; done; cp "$REL"/probaci* "$REL/checksums.txt" "$2" ;; esac`
	// There is no release, and no Go: the stand-in for go.dev has one that "builds" program.
	const source = `for a; do last=$a; done
case "$*" in *releases/latest*) echo "https://github.com/simtabi/probaci/releases"; exit ;;
*mode=json*) printf '[{"version":"go1.99","files":[{"filename":"go1.99.src.tar.gz","sha256":"x"},{"filename":"go1.99.linux-arm64.tar.gz","os":"linux","sha256":"%s"}]}]' "$SUM"; exit ;; esac
while [ "$1" != -o ]; do shift; done
case "$last" in *codeload*) cp "$REL/src.tar.gz" "$2" ;; *go1.99.linux-arm64*) cp "$REL/go.tar.gz" "$2" ;; *) exit 22 ;; esac`
	for name, c := range map[string]struct{ sums, curl, gh, arg, fails string }{
		"latest":            {sums: good, curl: curlLocal},
		"named":             {sums: good, curl: curlLocal, arg: "9.8.7"},
		"private":           {sums: good, curl: "exit 22", gh: ghLocal},
		"private signedout": {sums: good, curl: "exit 22", gh: "exit 1", fails: "gh auth login"},
		"no release yet":    {curl: source},
		"source asked for":  {curl: source, arg: "--source"},
		"source changed go": {curl: strings.Replace(source, "$SUM", strings.Repeat("0", 64), 1), fails: "nothing was installed"},
		"changed":           {sums: hex.EncodeToString(other[:]) + "  probaci_linux_arm64\n", curl: curlLocal, fails: "nothing was installed"},
		"not named":         {sums: strings.Replace(good, "arm64", "arm64.deb", 1), curl: curlLocal, fails: "nothing was installed"},
		"no such version":   {sums: good, curl: curlLocal, arg: "v1.0.0", gh: "exit 1", fails: "could not download v1.0.0"},
		"odd version":       {sums: good, curl: curlLocal, arg: "v1/../x", fails: "not a version"},
	} {
		t.Run(name, func(t *testing.T) {
			bin, rel, home := t.TempDir(), t.TempDir(), t.TempDir()
			write := func(p, text string) {
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(rel, "probaci_linux_arm64"), program)
			write(filepath.Join(rel, "checksums.txt"), c.sums)
			write(filepath.Join(rel, "p/src/x"), "")
			write(filepath.Join(rel, "go/bin/go"), "#!/bin/sh\ncase $1 in env) echo go1.99; exit ;; esac\nwhile [ \"$1\" != -o ]; do shift; done; cp \"$REL/probaci_linux_arm64\" \"$2\"\n")
			for _, dir := range []string{"p", "go"} {
				name := map[string]string{"p": "src.tar.gz", "go": "go.tar.gz"}[dir]
				if out, err := exec.Command("tar", "-czf", filepath.Join(rel, name), "-C", rel, dir).CombinedOutput(); err != nil {
					t.Fatalf("%v %s", err, out)
				}
			}
			goSum, err := os.ReadFile(filepath.Join(rel, "go.tar.gz"))
			if err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(bin, "uname"), "#!/bin/sh\nif [ \"$1\" = -s ]; then echo Linux; else echo aarch64; fi\n")
			write(filepath.Join(bin, "curl"), "#!/bin/sh\n"+c.curl+"\n")
			gh := c.gh
			if gh == "" {
				gh = "exit 1"
			}
			write(filepath.Join(bin, "gh"), "#!/bin/sh\n"+gh+"\n")
			args := []string{"scripts/install.sh"}
			if c.arg != "" {
				args = append(args, c.arg)
			}
			cmd := exec.Command("bash", args...)
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin:/usr/sbin:/sbin", "HOME=" + home, "REL=" + rel, "SHELL=/bin/bash", "TMPDIR=" + t.TempDir(), fmt.Sprintf("SUM=%x", sha256.Sum256(goSum))}
			out, err := cmd.CombinedOutput()
			_, there := os.Stat(filepath.Join(home, ".local/bin/probaci"))
			_, completion := os.Stat(filepath.Join(home, ".local/share/bash-completion/completions/probaci"))
			if c.fails == "" && (err != nil || there != nil || completion != nil) {
				t.Errorf("%v, program %v, completion %v\n%s", err, there, completion, out)
			}
			if c.fails != "" && (err == nil || there == nil || !strings.Contains(string(out), c.fails)) {
				t.Errorf("want %q and nothing installed: %v\n%s", c.fails, err, out)
			}
		})
	}
}

// Nothing here can run PowerShell, so this only holds install.ps1 to the same rules.
func TestTheWindowsScriptChecksBeforeItInstalls(t *testing.T) {
	raw, err := os.ReadFile("scripts/install.ps1")
	if err != nil {
		t.Fatal(err)
	}
	at := -1
	for _, want := range []string{"checksums.txt", "if (-not $want) { throw", "if ($got -ne $want) { throw", "& $exe install --dir"} {
		i := strings.Index(string(raw), want)
		if i <= at {
			t.Fatalf("%q is missing or too early", want)
		}
		at = i
	}
}
