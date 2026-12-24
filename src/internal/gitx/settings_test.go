package gitx_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// Settings in the project's own .git folder can make git call an edited file clean.
func TestEditsHiddenByTheProjectsGitSettingsAreFound(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	for name, hide := range map[string]func(t *testing.T, repo, file string){
		"clean filter": func(t *testing.T, repo, file string) {
			testutil.Write(t, repo, map[string]string{".git/info/attributes": "a.go filter=f\n"})
			testutil.Git(t, repo, "config", "filter.f.clean", "git show HEAD:%f")
			testutil.Write(t, repo, map[string]string{"a.go": "package b\n"})
			testutil.Git(t, repo, "add", "a.go")
		},
		"file monitor": func(t *testing.T, repo, file string) {
			testutil.Write(t, repo, map[string]string{".git/monitor": "#!/bin/sh\nprintf 'now\\0'\n"})
			if err := os.Chmod(filepath.Join(repo, ".git", "monitor"), 0o700); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, repo, "config", "core.fsmonitor", ".git/monitor")
			testutil.Git(t, repo, "update-index", "--fsmonitor")
			testutil.Git(t, repo, "status")
			testutil.Write(t, repo, map[string]string{"a.go": "package b\n"})
		},
		"weak file times": func(t *testing.T, repo, file string) {
			testutil.Git(t, repo, "config", "core.checkStat", "minimal")
			testutil.Git(t, repo, "config", "core.trustctime", "false")
			time.Sleep(1100 * time.Millisecond) // git keeps the time of a change in whole seconds
			testutil.Write(t, repo, map[string]string{"a.go": "package b\n"})
			if err := os.Chtimes(file, old, old); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Isolate(t)
			repo := testutil.Repo(t, map[string]string{"a.go": "package a\n"})
			file := filepath.Join(repo, "a.go")
			if err := os.Chtimes(file, old, old); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, repo, "add", "a.go")
			hide(t, repo, file)
			if out := testutil.Git(t, repo, "status", "--porcelain"); out != "" {
				t.Fatalf("the fixture hides nothing: %q", out)
			}
			if !gitx.Dirty(repo) {
				t.Error("a hidden edit reads as clean")
			}
		})
	}
}

// Git LFS and a filter of the person's own settings are not the project's doing.
func TestAFilterThatIsNotTheProjectsIsNoHiddenEdit(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"a.bin": "x\n", ".gitattributes": "*.bin filter=lfs\n"})
	global := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	for _, c := range []struct {
		where []string
		clean string
		want  []string
	}{
		{[]string{"--global"}, "cat", nil},
		{[]string{"--local"}, "git-lfs clean -- %f", nil},
		{[]string{"--local"}, "cat", []string{"a.bin"}},
	} {
		cmd := exec.Command("git", append(append([]string{"-C", repo, "config"}, c.where...), "filter.lfs.clean", c.clean)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		if got, err := gitx.Hidden(repo); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%v %s: %q %v, want %q", c.where, c.clean, got, err, c.want)
		}
	}
}

// A signature counts by the person's own git settings, never by the project's, which
// whoever writes the commit can change.
func TestASignatureIsJudgedByThePersonsOwnSettings(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "human@example.com", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{
		"allowed":   "human@example.com " + string(public),
		"gitconfig": "[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tallowedSignersFile = " + filepath.Join(dir, "allowed") + "\n",
		"fake": `#!/bin/sh
case "$*" in
*--verify*) printf '[GNUPG:] %s\n' NEWSIG 'GOODSIG 0000000000000000 Someone' 'VALIDSIG 0' 'TRUST_ULTIMATE 0 pgp' ;;
*) cat > /dev/null; echo '[GNUPG:] SIG_CREATED ' >&2; printf '%s\n' '-----BEGIN PGP SIGNATURE-----' '' 'eA==' '-----END PGP SIGNATURE-----' ;;
esac
`,
	})
	repo := testutil.Repo(t, map[string]string{"a": "1\n"})
	unsigned := gitx.HEAD(repo)
	testutil.Git(t, repo, "-c", "gpg.format=ssh", "-c", "user.signingkey="+key, "commit", "-q", "--allow-empty", "-S", "-m", "signed")
	signed := gitx.HEAD(repo)

	if gitx.VerifyCommit(repo, signed) {
		t.Error("a key nobody allowed counts")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
	if !gitx.VerifyCommit(repo, signed) || gitx.VerifyCommit(repo, unsigned) {
		t.Error("the person's own key does not count, or no signature does")
	}
	if err := os.Chmod(filepath.Join(dir, "fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, repo, "config", "gpg.program", filepath.Join(dir, "fake"))
	testutil.Git(t, repo, "commit", "-q", "--allow-empty", "-S", "-m", "made up")
	testutil.Git(t, repo, "verify-commit", "HEAD") // git itself is taken in
	if gitx.VerifyCommit(repo, gitx.HEAD(repo)) {
		t.Error("a program named by the project judges the signature")
	}
}

// git writes the signature into the same output as the commit when a person asks for
// signatures in every log.
func TestACommitIsReadWhateverALogShows(t *testing.T) {
	testutil.Isolate(t)
	key := filepath.Join(t.TempDir(), "key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "human@example.com", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	repo := testutil.Repo(t, map[string]string{"a": "1\n"})
	base := gitx.HEAD(repo)
	testutil.Write(t, repo, map[string]string{"a": "2\n"})
	testutil.Git(t, repo, "add", "a")
	testutil.Git(t, repo, "-c", "gpg.format=ssh", "-c", "user.signingkey="+key, "commit", "-q", "-S", "-m", "signed")
	testutil.Git(t, repo, "config", "log.showSignature", "true")
	if sha, _, _ := gitx.LastCommit(repo, "a"); sha != gitx.HEAD(repo) {
		t.Errorf("the last commit is %q", sha)
	}
	if list, err := gitx.Messages(repo, base); err != nil || len(list) != 1 || list[0].SHA != gitx.HEAD(repo) || list[0].Message != "signed" {
		t.Errorf("%+v %v", list, err)
	}
}

func TestThePushGoesToThePushURL(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"a": "1"})
	testutil.Git(t, repo, "remote", "add", "origin", "https://github.com/upstream/proj.git")
	if got := gitx.PushURL(repo); got != "https://github.com/upstream/proj.git" {
		t.Errorf("one URL for both: %q", got)
	}
	testutil.Git(t, repo, "remote", "set-url", "--push", "origin", "https://github.com/me/proj.git")
	if push, fetch := gitx.PushURL(repo), gitx.RemoteURL(repo); push != "https://github.com/me/proj.git" || fetch != "https://github.com/upstream/proj.git" {
		t.Errorf("push %q, fetch %q", push, fetch)
	}
}
