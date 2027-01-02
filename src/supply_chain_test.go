package src_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// A release carries its source and a list of what is in each archive.
func TestReleaseHasTheSourceAndSBOMs(t *testing.T) {
	raw, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Source struct {
			Enabled bool   `yaml:"enabled"`
			Name    string `yaml:"name_template"`
			Prefix  string `yaml:"prefix_template"`
		} `yaml:"source"`
		SBOMs []struct {
			Artifacts string `yaml:"artifacts"`
		} `yaml:"sboms"`
		Signs []struct {
			Cmd       string   `yaml:"cmd"`
			Artifacts string   `yaml:"artifacts"`
			Args      []string `yaml:"args"`
		} `yaml:"signs"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.Source.Enabled || strings.Contains(cfg.Source.Name, "Version") || !strings.HasSuffix(cfg.Source.Prefix, "/") {
		t.Errorf("source %+v: want it enabled, with a name that stays the same and a folder of its own", cfg.Source)
	}
	if len(cfg.SBOMs) != 1 || cfg.SBOMs[0].Artifacts != "archive" {
		t.Errorf("sboms %+v: want one for each archive", cfg.SBOMs)
	}
	if len(cfg.Signs) != 1 || cfg.Signs[0].Cmd != "cosign" || cfg.Signs[0].Artifacts != "checksum" || !strings.Contains(strings.Join(cfg.Signs[0].Args, " "), "--bundle=") {
		t.Errorf("signs %+v: want the checksums signed", cfg.Signs)
	}
}

// Someone else's tag can be moved to other code; GitHub's and Docker's own are
// trusted and get their patches by floating on a major version.
func TestActionsArePinned(t *testing.T) {
	files, _ := filepath.Glob("../.github/workflows/*.y*ml")
	uses := regexp.MustCompile(`^\s*(?:- )?uses:\s*([^@\s]+)@(\S+)(.*)$`)
	sha, major := regexp.MustCompile(`^[0-9a-f]{40}$`), regexp.MustCompile(`^v[0-9]+$`)
	named := regexp.MustCompile(`^\s+# v?[0-9]+\.[0-9]+\.[0-9]+$`)
	n := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			m := uses.FindStringSubmatch(line)
			if m == nil {
				if strings.Contains(line, "uses:") && !strings.HasPrefix(strings.TrimSpace(line), "#") {
					t.Errorf("%s:%d is not read: %s", f, i+1, line)
				}
				continue
			}
			n++
			owner, _, _ := strings.Cut(m[1], "/")
			own := owner == "actions" || owner == "github" || owner == "docker"
			if own && !major.MatchString(m[2]) || !own && (!sha.MatchString(m[2]) || !named.MatchString(m[3])) {
				t.Errorf("%s:%d: %s@%s%s", f, i+1, m[1], m[2], m[3])
			}
		}
	}
	if len(files) < 2 || n < 4 {
		t.Fatalf("read %d uses: in %d workflows", n, len(files))
	}
}

// refresh runs a copy of refresh-digests.sh over copies of the files it changes,
// with a docker that gives every image the digest fake, or fails.
func refresh(t *testing.T, fake string, args ...string) (images, dockerfile, out string, code int) {
	t.Helper()
	root, bin := t.TempDir(), t.TempDir()
	at := map[string]string{"scripts/refresh-digests.sh": "src/scripts/refresh-digests.sh", "internal/config/images.go": "src/internal/config/images.go", "../image/Dockerfile": "image/Dockerfile"}
	for from, to := range at {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, to)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, to), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	docker := "#!/bin/sh\n[ \"$1 $2 $3\" = 'buildx imagetools inspect' ] || exit 9\n" + fake + "\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(docker), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{filepath.Join(root, "src/scripts/refresh-digests.sh")}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	b, _ := cmd.CombinedOutput()
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return read("src/internal/config/images.go"), read("image/Dockerfile"), string(b), cmd.ProcessState.ExitCode()
}

func TestRefreshDigests(t *testing.T) {
	t.Parallel()
	wasImages, wasDockerfile, _, _ := refresh(t, "exit 1")
	digest := regexp.MustCompile(`sha256:[0-9a-f]{64}`)
	fresh := "sha256:" + strings.Repeat("ab", 32)
	give := "echo '\"" + fresh + "\"'"

	images, dockerfile, out, code := refresh(t, give)
	if code != 0 || !strings.Contains(out, "node:26-trixie-slim") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	n := 0
	for _, pair := range [][2]string{{wasImages, images}, {wasDockerfile, dockerfile}} {
		found := digest.FindAllString(pair[1], -1)
		n += len(found)
		for _, d := range found {
			if d != fresh {
				t.Errorf("%s was not replaced", d)
			}
		}
		if digest.ReplaceAllString(pair[0], "") != digest.ReplaceAllString(pair[1], "") {
			t.Error("more than the digests changed")
		}
	}
	if n < 25 {
		t.Errorf("only %d digests in both files", n)
	}

	for name, fake := range map[string]string{
		"one image cannot be read":  "case \"$4\" in php:*) echo gone >&2; exit 1;; esac; " + give,
		"an answer is not a digest": "echo null",
	} {
		images, dockerfile, out, code := refresh(t, fake)
		if code != 2 || images != wasImages || dockerfile != wasDockerfile {
			t.Errorf("%s: exit %d, and nothing may change\n%s", name, code, out)
		}
	}
	if images, _, out, code := refresh(t, give, "--check"); code != 1 || images != wasImages {
		t.Errorf("--check with old digests: exit %d\n%s", code, out)
	}
	same := "grep -ohE \"$4@sha256:[0-9a-f]{64}\" '" + filepath.Join(wd(t), "internal/config/images.go") + "' '" + filepath.Join(wd(t), "../image/Dockerfile") + "' | head -1 | sed 's/.*@/\"/; s/$/\"/'"
	if _, _, out, code := refresh(t, same, "--check"); code != 0 {
		t.Errorf("--check with current digests: exit %d\n%s", code, out)
	}
	if _, _, _, code := refresh(t, give, "--chekc"); code != 2 {
		t.Errorf("an unknown option: exit %d", code)
	}
}

func wd(t *testing.T) string {
	t.Helper()
	d, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return d
}
