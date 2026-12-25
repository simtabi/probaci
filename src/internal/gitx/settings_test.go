package gitx_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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
		"clean filter used once": func(t *testing.T, repo, file string) {
			testutil.Write(t, repo, map[string]string{".git/info/attributes": "a.go filter=f\n", "a.go": "package b\n"})
			time.Sleep(1100 * time.Millisecond) // or git reads the file again, as one just written
			testutil.Git(t, repo, "-c", "filter.f.clean=git show HEAD:%f", "add", "a.go")
			testutil.Write(t, repo, map[string]string{".git/info/attributes": ""})
		},
		"clean filter without a name": func(t *testing.T, repo, file string) {
			testutil.Write(t, repo, map[string]string{".git/info/attributes": "a.go filter=\n"})
			testutil.Git(t, repo, "config", "filter..clean", "git show HEAD:%f")
			testutil.Write(t, repo, map[string]string{"a.go": "package b\n"})
			testutil.Git(t, repo, "add", "a.go")
		},
		"ignored marks": func(t *testing.T, repo, file string) {
			testutil.Write(t, repo, map[string]string{".git/info/attributes": "a.go filter=f\n", "a.go": "package b\n"})
			time.Sleep(1100 * time.Millisecond)
			testutil.Git(t, repo, "-c", "filter.f.clean=git show HEAD:%f", "add", "a.go")
			testutil.Write(t, repo, map[string]string{".git/info/attributes": ""})
			testutil.Git(t, repo, "config", "core.ignoreStat", "true")
		},
		"an encoding": func(t *testing.T, repo, file string) {
			testutil.Write(t, repo, map[string]string{".git/info/attributes": "a.go working-tree-encoding=UTF-16LE\n", "a.go": "p\x00a\x00c\x00k\x00a\x00g\x00e\x00 \x00a\x00\n\x00"})
			testutil.Git(t, repo, "add", "a.go")
		},
		"the executable bit": func(t *testing.T, repo, file string) {
			testutil.Git(t, repo, "config", "core.fileMode", "false")
			if err := os.Chmod(file, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"a link": func(t *testing.T, repo, file string) {
			if err := errors.Join(os.Remove(file), os.Symlink("b.go", file)); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, repo, "add", "a.go")
			testutil.Git(t, repo, "commit", "-qm", "link")
			testutil.Git(t, repo, "config", "core.symlinks", "false")
			if err := errors.Join(os.Remove(file), os.WriteFile(file, []byte("b.go"), 0o644)); err != nil {
				t.Fatal(err)
			}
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
	bin := t.TempDir()
	testutil.Write(t, bin, map[string]string{"git-lfs": "#!/bin/sh\ncat\n"})
	if err := os.Chmod(filepath.Join(bin, "git-lfs"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	const same = "git show HEAD:%f"
	testutil.Write(t, repo, map[string]string{"a.bin": "y\n"})
	time.Sleep(1100 * time.Millisecond)
	testutil.Git(t, repo, "-c", "filter.lfs.clean="+same, "add", "a.bin")
	global := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	for _, c := range []struct {
		where []string
		clean string
		want  []string
	}{
		{[]string{"--global"}, same, nil},
		{[]string{"--local"}, same, []string{"a.bin"}},
		{[]string{"--local"}, "git-lfs clean -- %f", []string{"a.bin"}}, // it says what the file is

	} {
		if err := os.RemoveAll(global); err != nil { // one of the person's own would be used instead
			t.Fatal(err)
		}
		cmd := exec.Command("git", append(append([]string{"-C", repo, "config"}, c.where...), "filter.lfs.clean", c.clean)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		if got, err := gitx.Hidden(repo); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%v %s: %q %v, want %q", c.where, c.clean, got, err, c.want)
		}
	}
}

// A filter that changes nothing hides nothing, and one that does is named.
func TestAnUneditedFileUnderAFilterIsClean(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"a.ipynb": "x\n", "b.go": "package b\n", ".gitattributes": "*.ipynb filter=nb=strip\n"})
	testutil.Git(t, repo, "config", "filter.nb=strip.clean", "sed s/y/x/")
	if err := gitx.Clean(repo); err != nil {
		t.Errorf("nothing was edited: %v", err)
	}
	testutil.Write(t, repo, map[string]string{"a.ipynb": "y\n"})
	if err := gitx.Clean(repo); err == nil || !strings.Contains(err.Error(), "a.ipynb") || !strings.Contains(err.Error(), "--global") {
		t.Errorf("the edit the filter takes out: %v", err)
	}
}

// Git calls anything between $Id: and the next $ its own text.
func TestAnEditInsideAnIdentIsFound(t *testing.T) {
	testutil.Isolate(t)
	for _, where := range []string{".gitattributes", ".git/info/attributes"} {
		repo := testutil.Repo(t, map[string]string{"a.sh": "x=\"$Id$\"; exit 1\n", ".gitattributes": ""})
		testutil.Write(t, repo, map[string]string{where: "*.sh ident\n"})
		testutil.Git(t, repo, "add", ".")
		testutil.Git(t, repo, "commit", "-q", "--allow-empty", "-m", "ident")
		if where == ".gitattributes" {
			testutil.Write(t, repo, map[string]string{"a.sh": "x=\"$Id: " + strings.Repeat("0a", 20) + " $\"; exit 1\n"})
			testutil.Git(t, repo, "add", ".")
			if err := gitx.Clean(repo); err != nil {
				t.Errorf("what git writes itself: %v", err)
			}
		}
		testutil.Write(t, repo, map[string]string{"a.sh": "x=\"$Id: \"; exit 0; y=\"$\"; exit 1\n"})
		testutil.Git(t, repo, "add", ".")
		if got, err := gitx.Hidden(repo); err != nil || !slices.Equal(got, []string{"a.sh"}) {
			t.Errorf("%s: %q %v", where, got, err)
		}
	}
}

// Files that git would write in another way today, but that are the commit's own bytes.
func TestAFileThatIsTheCommitsBytesIsNoHiddenEdit(t *testing.T) {
	testutil.Isolate(t)
	global := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	if err := os.WriteFile(global, []byte("[filter \"big\"]\n\tclean = sed s/x/pointer/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := testutil.Repo(t, map[string]string{"a.sln": "x\r\ny\r\n", "a.bin": "x\n", "b.sln": "z\n"})
	old := time.Now().Add(-time.Hour) // or git reads them again, as files just written
	for _, f := range []string{"a.sln", "a.bin", "b.sln"} {
		if err := os.Chtimes(filepath.Join(repo, f), old, old); err != nil {
			t.Fatal(err)
		}
	}
	testutil.Git(t, repo, "add", ".")
	testutil.Write(t, repo, map[string]string{".gitattributes": "*.sln text eol=crlf\n*.bin filter=big\n"})
	testutil.Git(t, repo, "add", ".gitattributes")
	testutil.Git(t, repo, "commit", "-qm", "attributes")
	if out := testutil.Git(t, repo, "status", "--porcelain"); out != "" {
		t.Fatalf("the fixture is not clean: %q", out)
	}
	if got, err := gitx.Hidden(repo); err != nil || len(got) != 0 {
		t.Errorf("nothing was edited: %q %v", got, err)
	}
	testutil.Write(t, repo, map[string]string{"b.sln": "edited\n"})
	if err := gitx.Clean(repo); err == nil {
		t.Error("an edit reads as clean")
	}
}

// It is used as it is, whatever characters are in it, and sees the repository.
func TestAFilterOfThePersonsOwnIsUsed(t *testing.T) {
	testutil.Isolate(t)
	global := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	const clean = `git rev-parse --verify -q HEAD >/dev/null && printf '%%s' "a\b" %f && sed 's/key/***/'`
	repo := testutil.Repo(t, map[string]string{".gitattributes": "*.txt filter=a=b.\"c\n"})
	for _, args := range [][]string{{"config", "--global", `filter.a=b."c.clean`, clean}, {"add", "."}, {"-c", "user.name=Test Human", "-c", "user.email=human@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "filtered"}} {
		testutil.Write(t, repo, map[string]string{"it's 5%.txt": "key\n"})
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if got := testutil.Git(t, repo, "show", "HEAD:it's 5%.txt"); got != `a\bit's 5%.txt***` {
		t.Fatalf("the fixture holds %q", got)
	}
	if err := gitx.Clean(repo); err != nil {
		t.Error(err)
	}
	testutil.Write(t, repo, map[string]string{"it's 5%.txt": "new\n"})
	if err := gitx.Clean(repo); err == nil {
		t.Error("an edit reads as clean")
	}
}

func TestAnyRefreshSettingIsAnswered(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"a.go": "package a\n", "sub/b.go": "package b\n"})
	testutil.Git(t, repo, "config", "diff.autoRefreshIndex", "false")
	for _, dir := range []string{repo, filepath.Join(repo, "sub")} {
		if err := gitx.Clean(dir); err != nil {
			t.Errorf("nothing was edited: %v", err)
		}
	}
}

// A run copies everything but the run state of its own project, so a file with such a
// name elsewhere is a change like any other.
func TestOnlyTheProjectsOwnRunStateIsNoChange(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, repo string){
		"tracked": func(t *testing.T, repo string) {
			testutil.Write(t, repo, map[string]string{"t/.probaci/runs/lib.sh": "exit 0\n"})
		},
		"new": func(t *testing.T, repo string) {
			testutil.Write(t, repo, map[string]string{"t/.probaci/last": "x"})
		},
		"moved away": func(t *testing.T, repo string) {
			testutil.Write(t, repo, map[string]string{".probaci/runs/x": "x"})
			testutil.Git(t, repo, "mv", "new_test.sh", ".probaci/runs/new_test.sh")
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Isolate(t)
			repo := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\n", "t/.probaci/runs/lib.sh": "exit 1\n", "new_test.sh": "exit 1\n"})
			if err := gitx.Clean(repo); err != nil {
				t.Fatal(err)
			}
			change(t, repo)
			if gitx.Clean(repo) == nil || gitx.CleanForPush(repo) == nil {
				t.Errorf("the change is not seen: %v, for a push %v", gitx.Clean(repo), gitx.CleanForPush(repo))
			}
		})
	}
}

func TestARepositoryThatPointsElsewhereIsBroken(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{"a/b.go": "package b\n"})
	if err := gitx.Broken(filepath.Join(repo, "a")); err != nil {
		t.Errorf("a good one: %v", err)
	}
	if err := gitx.Broken(t.TempDir()); err != nil {
		t.Errorf("none at all: %v", err)
	}
	testutil.Git(t, repo, "config", "core.worktree", t.TempDir())
	for _, dir := range []string{repo, filepath.Join(repo, "a")} {
		if err := gitx.Broken(dir); err == nil {
			t.Errorf("%s passes for a project without git", dir)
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
