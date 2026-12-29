package gitx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Submodule is another repository in a folder of this one, at the commit that this one
// records. Only what is on this computer is read of it: nothing is ever fetched.
type Submodule struct {
	Path   string // from the folder it was asked for
	Commit string // the recorded one
	Dir    string // where it is checked out, "" when it is not
}

// alone runs git in a submodule. What a hook tells git about the repository it runs for
// does not count there.
func alone(dir string, args ...string) (string, error) {
	return run(dir, "", []string{"GIT_NO_LAZY_FETCH=1"}, args...)
}

// Submodules lists the submodules below dir that .gitmodules names, as the commit rev
// records them, or as the index does when rev is "". A repository that somebody added
// without that file is not among them: a clone would not have its files either.
func Submodules(dir, rev string) ([]Submodule, error) { return submodules(Run, dir, rev) }

// Submodules lists those of the submodule itself.
func (s Submodule) Submodules(rev string) ([]Submodule, error) { return submodules(alone, s.Dir, rev) }

func submodules(git func(string, ...string) (string, error), dir, rev string) ([]Submodule, error) {
	named, err := git(dir, "config", "--blob", rev+":.gitmodules", "-z", "--get-regexp", `^submodule\..*\.path$`)
	if err != nil || named == "" {
		return nil, nil // there is no such file, or it names none
	}
	at, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-prefix")
	if err != nil {
		return nil, err
	}
	common, prefix, _ := strings.Cut(at, "\n")
	paths := map[string]bool{}
	for _, e := range nulList(named) { // submodule.name.path<line break>path
		_, path, _ := strings.Cut(e, "\n")
		paths[path] = true
	}
	list := []string{"ls-files", "--stage", "-z"}
	if rev != "" {
		list = []string{"ls-tree", "-r", "-z", rev}
	}
	entries, err := git(dir, list...)
	if err != nil {
		return nil, err
	}
	var out []Submodule
	for _, e := range nulList(entries) { // 160000 id 0<tab>path, or 160000 commit id<tab>path
		info, path, _ := strings.Cut(e, "\t")
		f := strings.Fields(info)
		if len(f) != 3 || f[0] != "160000" || !paths[prefix+path] || rev == "" && f[2] != "0" {
			continue
		}
		s := Submodule{Path: path, Commit: f[1]}
		if rev != "" {
			s.Commit = f[2]
		}
		s.Dir = checkedOut(dir, path, common)
		out = append(out, s)
	}
	return out, nil
}

// checkedOut is the folder of a submodule, or "" when it has none. The path must lead there
// without a link, and its git folder must be its own or one that this repository keeps for
// it: both are files that whoever edits the project can write, and could name a repository
// that has nothing to do with it.
func checkedOut(dir, path, common string) string {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil || !filepath.IsLocal(filepath.FromSlash(path)) {
		return ""
	}
	want := filepath.Join(root, filepath.FromSlash(path))
	if real, err := filepath.EvalSymlinks(want); err != nil || real != want {
		return ""
	}
	if fi, err := os.Lstat(filepath.Join(want, ".git")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	out, err := alone(want, "rev-parse", "--path-format=absolute", "--show-toplevel", "--absolute-git-dir", "--git-common-dir")
	at := strings.Split(out, "\n")
	if err != nil || len(at) != 3 {
		return ""
	}
	top, err := os.Stat(at[0])
	if err != nil {
		return ""
	}
	if fi, err := os.Stat(want); err != nil || !os.SameFile(top, fi) {
		return ""
	}
	for _, git := range at[1:] {
		own := slices.ContainsFunc([]string{filepath.Join(want, ".git"), filepath.Join(common, "modules"), filepath.Join(common, "worktrees")}, func(in string) bool {
			rel, err := filepath.Rel(resolve(in), resolve(git))
			return err == nil && filepath.IsLocal(rel)
		})
		if !own {
			return ""
		}
	}
	return want
}

// Changed reports whether the files on disk are not what the recorded commit holds, as far
// as git says. An edit that is hidden from git is no matter: a run takes a submodule that
// is not changed from the commit, not from the disk.
func (s Submodule) Changed() bool {
	head, err := alone(s.Dir, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil || head != s.Commit {
		return true
	}
	out, err := alone(s.Dir, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none", "-z")
	return err != nil || out != ""
}

// SubmodulesChanged reports whether a run of the project in dir would copy files of a
// submodule that are in no recorded commit.
func SubmodulesChanged(dir string) bool {
	subs, err := Submodules(dir, "")
	return err != nil || slices.ContainsFunc(subs, func(s Submodule) bool { return s.Dir != "" && s.Changed() })
}

// Files is Files for the submodule.
func (s Submodule) Files() ([]string, error) {
	out, err := alone(s.Dir, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	return nulList(out), err
}

// Write writes the recorded commit into to and says how many files it has. It is written
// from a git folder of our own, so that no setting of the submodule's has a say in it.
func (s Submodule) Write(to string) (int, error) {
	entries, err := alone(s.Dir, "ls-tree", "-r", "-z", "--full-tree", s.Commit)
	if err != nil {
		return 0, fmt.Errorf("the submodule %s does not have the commit %.12s that is recorded for it: %w; \"git submodule update --init\" fetches it", s.Path, s.Commit, err)
	}
	var files []string
	for _, e := range nulList(entries) {
		if info, f, _ := strings.Cut(e, "\t"); !strings.HasPrefix(info, "160000 ") {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return 0, nil
	}
	g, err := newFreshFolder(s.Dir, entries, alone)
	if err != nil {
		return 0, err
	}
	defer g.remove()
	attributes := g.attributes()
	if attributes == "" {
		return 0, errors.New("the files of the submodule " + s.Path + " cannot be read")
	}
	if err := g.write(attributes, files, to); err != nil {
		return 0, fmt.Errorf("the submodule %s: %w", s.Path, err)
	}
	return len(files), nil
}
