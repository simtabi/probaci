package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// withSubmodule is a repository with the submodule lib/m, which has the submodule n itself.
func withSubmodule(t *testing.T) string {
	t.Helper()
	add := func(repo, from, at string) {
		testutil.Git(t, repo, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", from, at)
		testutil.Git(t, repo, "commit", "-qm", "submodule")
	}
	inner := testutil.Repo(t, map[string]string{"n.txt": "n\n"})
	module := testutil.Repo(t, map[string]string{"m.txt": "recorded\n", ".gitignore": "*.log\n"})
	add(module, inner, "n")
	repo := testutil.Repo(t, map[string]string{"app/a.txt": "a\n"})
	add(repo, module, "app/lib/m")
	testutil.Git(t, repo, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init", "--recursive")
	return repo
}

func copyOf(t *testing.T, root string, staged, committed bool) (string, error) {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "work")
	if committed {
		_, err := runner.CommittedSnapshot(context.Background(), root, dest)
		return dest, err
	}
	_, err := runner.Snapshot(root, dest, staged)
	return dest, err
}

func read(root, name string) string {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		return "-"
	}
	return string(b)
}

func TestARunHasTheSubmodules(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	for _, project := range []string{"", "app"} {
		lib := "app/lib/m/"
		if project != "" {
			lib = "lib/m/"
		}
		for name, how := range map[string][2]bool{"on disk": {}, "staged": {true, false}, "committed": {false, true}} {
			dest, err := copyOf(t, filepath.Join(repo, project), how[0], how[1])
			if err != nil {
				t.Fatalf("%s, project %q: %v", name, project, err)
			}
			if m, n := read(dest, lib+"m.txt"), read(dest, lib+"n/n.txt"); m != "recorded\n" || n != "n\n" {
				t.Errorf("%s, project %q: %q, %q", name, project, m, n)
			}
			if _, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(lib), ".git")); err == nil {
				t.Errorf("%s, project %q: the submodule's .git is in the copy", name, project)
			}
		}
	}
}

func TestAChangedSubmoduleIsCopiedFromDiskOnlyWhenTheProjectIs(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	testutil.Git(t, repo, "config", "submodule.app/lib/m.ignore", "all") // git status says nothing
	if gitx.SubmodulesChanged(repo) {
		t.Fatal("nothing has changed yet")
	}
	testutil.Write(t, repo, map[string]string{"app/lib/m/m.txt": "edited\n", "app/lib/m/new.txt": "new\n", "app/lib/m/x.log": "ignored\n", "app/lib/m/n/n.txt": "edited\n"})
	if !gitx.SubmodulesChanged(repo) {
		t.Error("the edits in the submodule are not seen")
	}
	for name, how := range map[string][2]bool{"on disk": {}, "staged": {true, false}, "committed": {false, true}} {
		dest, err := copyOf(t, repo, how[0], how[1])
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"recorded\n", "-", "-", "n\n"}
		if name == "on disk" {
			want = []string{"edited\n", "new\n", "-", "edited\n"}
		}
		for i, f := range []string{"m.txt", "new.txt", "x.log", "n/n.txt"} {
			if got := read(dest, "app/lib/m/"+f); got != want[i] {
				t.Errorf("%s: %s is %q, want %q", name, f, got, want[i])
			}
		}
	}
}

// Git can be told to pass over an edit. Such a submodule is taken from its commit.
func TestAHiddenEditInASubmoduleIsNotTested(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	m := filepath.Join(repo, "app", "lib", "m")
	testutil.Git(t, m, "update-index", "--assume-unchanged", "m.txt")
	testutil.Write(t, m, map[string]string{"m.txt": "hidden\n"})
	dest, err := copyOf(t, repo, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(dest, "app/lib/m/m.txt"); got != "recorded\n" {
		t.Errorf("the run has %q", got)
	}
}

func TestASubmoduleAtAnotherCommitIsChanged(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	m := filepath.Join(repo, "app", "lib", "m")
	testutil.Write(t, m, map[string]string{"m.txt": "next\n"})
	testutil.Git(t, m, "commit", "-qam", "next")
	if !gitx.SubmodulesChanged(repo) {
		t.Error("another commit is not seen")
	}
	testutil.Git(t, repo, "add", "app/lib/m") // now the index records it, and HEAD does not
	for want, how := range map[string][2]bool{"next\n": {true, false}, "recorded\n": {false, true}} {
		dest, err := copyOf(t, repo, how[0], how[1])
		if err != nil {
			t.Fatal(err)
		}
		if got := read(dest, "app/lib/m/m.txt"); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestASubmoduleThatIsNotThereIsLeftOut(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	testutil.Git(t, repo, "submodule", "--quiet", "deinit", "--force", "--all")
	dest, err := copyOf(t, repo, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if read(dest, "app/a.txt") != "a\n" || read(dest, "app/lib/m/m.txt") != "-" {
		t.Error("the copy is not the project without its submodule")
	}
}

func TestARecordedCommitThatIsMissingStopsTheRun(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	testutil.Git(t, repo, "update-index", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",app/lib/m")
	if _, err := copyOf(t, repo, true, false); err == nil || !strings.Contains(err.Error(), "app/lib/m") {
		t.Errorf("got %v", err)
	}
}

// Whoever edits the project can write the path of a submodule and its .git file.
func TestASubmoduleCannotNameAnotherRepository(t *testing.T) {
	testutil.Isolate(t)
	other := testutil.Repo(t, map[string]string{"private.txt": "private\n"})
	head := strings.TrimSpace(testutil.Git(t, other, "rev-parse", "HEAD"))
	for name, prepare := range map[string]func(at string) error{
		"a .git file": func(at string) error {
			if err := os.MkdirAll(at, 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(at, ".git"), []byte("gitdir: "+filepath.ToSlash(other)+"/.git\n"), 0o600)
		},
		"a linked .git": func(at string) error {
			if err := os.MkdirAll(at, 0o755); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(other, ".git"), filepath.Join(at, ".git"))
		},
		"a linked folder": func(at string) error { return os.Symlink(other, at) },
	} {
		repo := testutil.Repo(t, map[string]string{"a.txt": "a\n", ".gitmodules": "[submodule \"m\"]\n\tpath = m\n\turl = ./m\n"})
		if err := prepare(filepath.Join(repo, "m")); err != nil {
			t.Fatal(err)
		}
		testutil.Git(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+head+",m")
		if subs, err := gitx.Submodules(repo, ""); err != nil || len(subs) != 1 || subs[0].Dir != "" {
			t.Errorf("%s: %+v, %v", name, subs, err)
		}
		dest, err := copyOf(t, repo, true, false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if read(dest, "a.txt") != "a\n" || read(dest, "m/private.txt") != "-" {
			t.Errorf("%s: the files of another repository are in the run", name)
		}
	}
}

// An index that calls a folder a submodule must not keep the commit's own files in it from
// the scan.
func TestTheIndexHidesNoSecretOfTheCommit(t *testing.T) {
	testutil.Isolate(t)
	repo := testutil.Repo(t, map[string]string{".gitmodules": "[submodule \"m\"]\n\tpath = m\n\turl = ./m\n", "m/key.txt": "ghp_" + testutil.Hex(t, 40) + "\n"})
	head := strings.TrimSpace(testutil.Git(t, repo, "rev-parse", "HEAD"))
	testutil.Git(t, repo, "rm", "-r", "--cached", "--quiet", "m")
	testutil.Git(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+head+",m")
	cfg := &config.Config{Jobs: []config.Job{{Name: "secrets", Kind: "secrets", Builtin: "secret-scan", Tiers: []string{"pre-commit"}}}}
	res, err := runner.Run(context.Background(), runner.Options{Root: repo, Config: cfg, Request: plan.Request{Tier: "pre-commit"}, Committed: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Record.Jobs) == 0 || res.Record.Jobs[0].Status != "fail" {
		t.Errorf("%+v", res.Record.Jobs)
	}
}

// A repository inside the project that .gitmodules does not name is in no clone of it.
func TestARepositoryThatIsNoSubmoduleIsLeftOut(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	testutil.Write(t, repo, map[string]string{".gitmodules": "[submodule \"x\"]\n\tpath = x\n\turl = ./x\n"})
	testutil.Git(t, repo, "add", ".gitmodules")
	if subs, err := gitx.Submodules(repo, ""); err != nil || len(subs) != 0 {
		t.Errorf("another is named: %+v, %v", subs, err)
	}
	testutil.Git(t, repo, "rm", "--cached", "--quiet", ".gitmodules")
	if subs, err := gitx.Submodules(repo, ""); err != nil || len(subs) != 0 {
		t.Errorf("%+v, %v", subs, err)
	}
}

// A secret in a submodule is not in a commit of this repository, so it is not for this
// repository to remove. An uncommitted edit in one makes the run one of no commit.
func TestARunWithAChangedSubmodule(t *testing.T) {
	testutil.Isolate(t)
	repo := withSubmodule(t)
	testutil.Git(t, repo, "config", "submodule.app/lib/m.ignore", "all")
	secret := "ghp_" + testutil.Hex(t, 40) + "\n"
	for file, want := range map[string]struct {
		dirty  bool
		status string
	}{"": {false, "pass"}, "app/lib/m/key.txt": {true, "pass"}, "app/key.txt": {true, "fail"}} {
		if file != "" {
			testutil.Write(t, repo, map[string]string{file: secret})
		}
		cfg := &config.Config{Jobs: []config.Job{{Name: "secrets", Kind: "secrets", Builtin: "secret-scan", Tiers: []string{"pre-commit"}}}}
		res, err := runner.Run(context.Background(), runner.Options{Root: repo, Config: cfg, Request: plan.Request{Tier: "pre-commit"}})
		if err != nil {
			t.Fatal(err)
		}
		if res.Record.Dirty != want.dirty {
			t.Errorf("%q: dirty is %v", file, res.Record.Dirty)
		}
		for _, j := range res.Record.Jobs {
			if j.Name == "secrets" && j.Status != want.status {
				t.Errorf("%q: %+v", file, j)
			}
		}
		if file != "" {
			if err := os.Remove(filepath.Join(repo, filepath.FromSlash(file))); err != nil {
				t.Fatal(err)
			}
		}
	}
}
