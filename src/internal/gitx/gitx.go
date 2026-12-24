// Package gitx wraps the few git queries probaci needs. It shells out to git so
// it behaves exactly like the user's git (worktrees, config, hooks path).
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// honest are settings under which git compares files with the index itself. The
// project's own configuration, which whoever edits the project can write, could
// otherwise have a program answer that nothing changed, or trust size and time alone.
var honest = []string{"-c", "core.fsmonitor=false", "-c", "core.checkStat=default", "-c", "core.trustctime=true"}

// Run executes git in dir and returns trimmed stdout.
func Run(dir string, args ...string) (string, error) { return run(dir, "", nil, args...) }

func run(dir, stdin string, env []string, args ...string) (string, error) {
	limit := 30 * time.Second
	if env != nil {
		limit = 10 * time.Minute // git reads every file
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append(append([]string{"-C", dir}, honest...), args...)...)
	// git replace can stand another commit in for a base commit and so hide a diff.
	cmd.Env = append(append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1"), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New("git " + strings.Join(args, " ") + ": " + msg)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// IsRepo reports whether dir is inside a git work tree.
func IsRepo(dir string) bool {
	out, err := Run(dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && out == "true"
}

// Broken says why git does not take dir for part of a work tree although there is a
// .git in it or above it, or returns nil: such a project is not one without git.
func Broken(dir string) error {
	out, err := Run(dir, "rev-parse", "--is-inside-work-tree")
	if err == nil && out == "true" {
		return nil
	}
	if err == nil {
		err = errors.New("git says the folder is outside the work tree; look at core.worktree in the repository's configuration and at GIT_WORK_TREE")
	}
	at, absErr := filepath.Abs(dir)
	for absErr == nil {
		if _, statErr := os.Lstat(filepath.Join(at, ".git")); statErr == nil {
			return err
		}
		up := filepath.Dir(at)
		if up == at {
			break
		}
		at = up
	}
	return nil
}

// Toplevel is the work tree root (per worktree).
func Toplevel(dir string) string {
	out, err := Run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return filepath.Clean(out)
}

// HEAD returns the commit SHA, or "" in a repo with no commits.
func HEAD(dir string) string {
	out, _ := Run(dir, "rev-parse", "--verify", "-q", "HEAD")
	return out
}

// Branch returns the current branch name.
func Branch(dir string) string {
	out, _ := Run(dir, "rev-parse", "--abbrev-ref", "HEAD")
	return out
}

// Dirty reports uncommitted changes. Only a tree proven clean is not dirty.
func Dirty(dir string) bool { return Clean(dir) != nil }

// Clean says what keeps the work tree from being what HEAD holds, tracked or untracked,
// or returns nil. probaci's own run state is not part of the project and does not count;
// edits hidden from git status do, and so does a git that fails.
func Clean(dir string) error {
	out, err := Run(dir, "status", "--porcelain", "--untracked-files=all", "-z")
	if err != nil {
		return err
	}
	entries := nulList(out)
	for i := 0; i < len(entries); i++ {
		l := entries[i]
		if len(l) < 4 {
			continue
		}
		if l[0] == 'R' || l[0] == 'C' {
			i++ // the next entry is the name it came from
		}
		if !runState.MatchString(l[3:]) {
			return errors.New("there are uncommitted changes")
		}
	}
	hidden, err := Hidden(dir)
	if err != nil {
		return err
	}
	if len(hidden) > 0 {
		return fmt.Errorf("%s (%d in all) is not what the commit holds, and %s", hidden[0], len(hidden), HiddenHelp)
	}
	return nil
}

// runState matches what probaci writes in a project, which may be a subfolder.
var runState = regexp.MustCompile(`(?:^|/)\.probaci/(?:runs/|passing/|locks/|last$|hook-state$)`)

// HiddenHelp says why git does not show an edit that Hidden lists, and the way out.
const HiddenHelp = "git does not say so: the file is marked in the index (git update-index --no-assume-unchanged --no-skip-worktree FILE), its recorded times are wrong (git add --renormalize FILE), or a filter of this repository's own configuration rewrites it (git config --local --get-regexp ^filter). If you need that filter, for git-crypt or nbstripout for example, set it with git config --global, where the project cannot change it"

// Hidden lists tracked files whose content differs from the index although git diff
// does not say so, and those the index marks so that it would not. A filter of the
// project's own configuration, or file times recorded while one was set, can hide an
// edit too. A run copies what is on disk, so such an edit would be tested without being
// in any commit. A sparse checkout marks the files it leaves out, which are not listed.
//
// git therefore compares again, with an index that holds no marks and no file times,
// which makes it read every file, and without the project's filters.
func Hidden(dir string) ([]string, error) {
	filters, err := projectFilters(dir)
	if err != nil {
		return nil, err
	}
	entries, err := Run(dir, "ls-files", "--stage", "--full-name", "-z")
	if err != nil || entries == "" {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "probaci-index-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	fresh := []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index"), "PROBACI_EMPTY=", "PROBACI_FALSE=false"}
	if _, err := run(dir, entries, fresh, "update-index", "-z", "--index-info"); err != nil {
		return nil, err
	}
	var args []string
	for _, name := range filters {
		// Not -c, which would take a name with = in it for something else.
		args = append(args, "--config-env=filter."+name+".clean=PROBACI_EMPTY", "--config-env=filter."+name+".process=PROBACI_EMPTY", "--config-env=filter."+name+".required=PROBACI_FALSE")
	}
	list := []string{"diff", "--no-ext-diff", "--no-renames", "--relative", "--name-only", "-z"}
	differs, err := run(dir, "", fresh, append(args, list...)...)
	if err != nil {
		return nil, err
	}
	// Asked second, so that an edit made in between is not taken for a hidden one.
	shown, err := Run(dir, list...)
	if err != nil {
		return nil, err
	}
	tags, err := Run(dir, "ls-files", "-v", "-z")
	if err != nil {
		return nil, err
	}
	skipped := map[string]bool{} // skip-worktree, as a sparse checkout sets it
	var hidden []string
	for _, l := range nulList(tags) {
		if len(l) < 3 {
			continue
		}
		tag, f := l[0], l[2:]
		skipped[f] = tag == 'S' || tag == 's'
		if skipped[f] || tag >= 'a' && tag <= 'z' {
			hidden = append(hidden, f) // marked, so the next edit is hidden too
		}
	}
	known := nulList(shown)
	for _, f := range nulList(differs) {
		if !slices.Contains(known, f) && !slices.Contains(hidden, f) {
			hidden = append(hidden, f)
		}
	}
	if sparse, _ := Run(dir, "config", "--bool", "core.sparseCheckout"); sparse == "true" {
		hidden = slices.DeleteFunc(hidden, func(f string) bool {
			_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(f)))
			return skipped[f] && os.IsNotExist(err)
		})
	}
	return hidden, nil
}

// A setting of git and where it is set: system, global, local, worktree or command.
type setting struct{ scope, key, value string }

// projects reports whether whoever edits the project can have set it.
func (s setting) projects() bool { return s.scope != "system" && s.scope != "global" }

// settings lists every setting git would use in dir, with included files read.
func settings(dir string) ([]setting, error) {
	out, err := Run(dir, "config", "--list", "--show-scope", "-z")
	if err != nil {
		return nil, err
	}
	var list []setting
	f := strings.Split(out, "\x00") // a scope, then a key with its value on the next line
	for i := 0; i+1 < len(f); i += 2 {
		key, value, _ := strings.Cut(f[i+1], "\n")
		list = append(list, setting{f[i], key, value})
	}
	return list, nil
}

// projectFilters names the filters the project's own configuration sets a program for.
// The programs that "git lfs install --local" writes are known to compare honestly.
func projectFilters(dir string) ([]string, error) {
	all, err := settings(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, s := range all {
		rest, ok := strings.CutPrefix(s.key, "filter.")
		dot := strings.LastIndex(rest, ".")
		if !ok || dot < 1 || !s.projects() {
			continue
		}
		name, what := rest[:dot], rest[dot+1:]
		lfs := name == "lfs" && (s.value == "git-lfs clean -- %f" || s.value == "git-lfs filter-process")
		if (what == "clean" || what == "process") && !lfs && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// nulList splits the output of a git command run with -z. Without -z git quotes
// names outside ASCII, and a quoted name matches no file.
func nulList(out string) []string {
	var l []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			l = append(l, f)
		}
	}
	return l
}

// refCommit resolves a full ref name to its commit, or "".
func refCommit(dir, ref string) string {
	out, _ := Run(dir, "rev-parse", "--verify", "-q", ref+"^{commit}")
	return out
}

// ForkPoint is the commit a change to branch starts from: the merge base of HEAD
// with origin/<branch>, else with the local branch. On the branch itself with no
// origin copy it is HEAD, so only uncommitted edits are a change. It is "" when
// there is no such branch or no shared history (a shallow clone, for example).
func ForkPoint(dir, branch string) string {
	branch = strings.TrimPrefix(branch, "origin/")
	for _, ref := range []string{"refs/remotes/origin/" + branch, "refs/heads/" + branch} {
		if refCommit(dir, ref) != "" {
			out, _ := Run(dir, "merge-base", "HEAD", ref)
			return out
		}
	}
	return ""
}

// DefaultRef is the ref of the repository's default branch: what origin calls its
// default, else main or master at origin, else a local main or master, else "".
func DefaultRef(dir string) string {
	for _, ref := range []string{"refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master", "refs/heads/main", "refs/heads/master"} {
		if refCommit(dir, ref) != "" {
			return ref
		}
	}
	return ""
}

// DefaultBranch names the branch changes are merged into: the default branch, else
// the current one, else main.
func DefaultBranch(dir string) string {
	ref := DefaultRef(dir)
	if ref == "refs/remotes/origin/HEAD" {
		ref, _ = Run(dir, "symbolic-ref", "-q", ref)
	}
	if ref == "" {
		ref, _ = Run(dir, "symbolic-ref", "-q", "HEAD") // also answers before the first commit
	}
	name := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/origin/"), "refs/heads/")
	if name == "" {
		return "main"
	}
	return name
}

// Changed lists files changed relative to base (committed, staged, unstaged and
// untracked). With base == "" it lists working-tree changes against HEAD. Paths
// are relative to dir, and changes outside dir are left out.
func Changed(dir, base string) ([]string, error) {
	set := map[string]bool{}
	if base == "" && HEAD(dir) != "" {
		base = "HEAD"
	}
	if base != "" {
		out, err := Run(dir, "diff", "--relative", "--name-only", "--no-renames", "-z", base)
		if err != nil {
			return nil, err
		}
		for _, f := range nulList(out) {
			set[f] = true
		}
	}
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
	if base == "" { // no commit yet: what is staged is new too
		args = append(args, "--cached")
	}
	out, err := Run(dir, args...)
	if err != nil {
		return nil, err
	}
	for _, f := range nulList(out) {
		set[f] = true
	}
	files := make([]string, 0, len(set))
	for f := range set {
		files = append(files, f)
	}
	return files, nil
}

// Staged lists staged paths, deleted ones too, relative to dir. A rename is both its paths.
func Staged(dir string) ([]string, error) {
	out, err := Run(dir, "diff", "--relative", "--cached", "--name-only", "--no-renames", "-z")
	if err != nil {
		return nil, err
	}
	return nulList(out), nil
}

// Committed lists the paths that differ between base and HEAD, relative to dir.
func Committed(dir, base string) ([]string, error) {
	out, err := Run(dir, "diff", "--relative", "--name-only", "--no-renames", "-z", base, "HEAD")
	if err != nil {
		return nil, err
	}
	return nulList(out), nil
}

// Files lists the files a run snapshot should contain: tracked plus untracked
// files that are not ignored. Deleted tracked files are omitted.
func Files(dir string) ([]string, error) {
	out, err := Run(dir, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	return nulList(out), nil
}

// Show returns the content at rev of a file named relative to dir, or "" if it did
// not exist there.
func Show(dir, rev, path string) (string, bool) {
	out, err := Run(dir, "show", rev+":./"+path)
	if err != nil {
		return "", false
	}
	return out, true
}

// NameStatus maps each path changed relative to base, including working-tree
// edits, to its status letter. Paths are relative to dir.
func NameStatus(dir, base string) (map[string]string, error) {
	res, err := nameStatus(dir, base)
	if err != nil {
		return nil, err
	}
	out, err := Run(dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	for _, f := range nulList(out) {
		res[f] = "A"
	}
	return res, nil
}

// StagedStatus is NameStatus for what a commit would contain.
func StagedStatus(dir, base string) (map[string]string, error) {
	return nameStatus(dir, base, "--cached")
}

// CommittedStatus is NameStatus for what HEAD holds.
func CommittedStatus(dir, base string) (map[string]string, error) {
	if base == "" {
		return map[string]string{}, nil
	}
	return nameStatus(dir, base+"..HEAD")
}

func nameStatus(dir, base string, opts ...string) (map[string]string, error) {
	res := map[string]string{}
	if base != "" {
		out, err := Run(dir, append(append([]string{"diff"}, opts...), "--relative", "--name-status", "--no-renames", "-z", base)...)
		if err != nil {
			return nil, err
		}
		// With -z the letter and the path are separate entries.
		f := nulList(out)
		for i := 0; i+1 < len(f); i += 2 {
			res[f[i+1]] = f[i][:1]
		}
	}
	return res, nil
}

// LastCommit describes the last commit touching path: who wrote it and who made
// the commit, each as "name <email>". git lets a committer name any author.
func LastCommit(dir, path string) (sha, author, committer string) {
	out, err := Run(dir, "--literal-pathspecs", "log", "-1", "--no-show-signature", "--format=%H%x00%an <%ae>%x00%cn <%ce>", "--", path)
	if err != nil {
		return "", "", ""
	}
	f := strings.Split(out, "\x00")
	if len(f) != 3 {
		return "", "", ""
	}
	return f[0], f[1], f[2]
}

// Commit is a commit's ID and full message.
type Commit struct{ SHA, Message string }

// Messages lists the commits since base, newest first, merges left out.
func Messages(dir, base string) ([]Commit, error) {
	out, err := Run(dir, "log", "--no-show-signature", "--no-merges", "-z", "--format=%H%n%B", base+"..HEAD")
	if err != nil {
		return nil, err
	}
	var list []Commit
	for _, c := range nulList(out) {
		sha, msg, _ := strings.Cut(c, "\n")
		list = append(list, Commit{sha, strings.TrimSpace(msg)})
	}
	return list, nil
}

// VerifyCommit reports whether sha is signed with a key the person trusts. The project's
// own configuration names no part of that: with any gpg setting there, no signature counts.
func VerifyCommit(dir, sha string) bool {
	all, err := settings(dir)
	if err != nil {
		return false
	}
	args := []string{"verify-commit", sha}
	trust := []string{"-c", "gpg.minTrustLevel=fully"}
	for _, s := range all {
		if strings.HasPrefix(s.key, "gpg.") {
			if s.projects() {
				return false
			}
			if s.key == "gpg.mintrustlevel" {
				trust = nil // the person chose another
			}
		}
	}
	_, err = Run(dir, append(trust, args...)...)
	return err == nil
}

// PushURL is where a push to origin goes, which can be another repository than the
// one it fetches from.
func PushURL(dir string) string {
	out, _ := Run(dir, "remote", "get-url", "--push", "origin")
	return out
}

// RemoteURL returns the fetch URL of origin.
func RemoteURL(dir string) string {
	out, _ := Run(dir, "remote", "get-url", "origin")
	return out
}

// HooksPath returns the effective hooks directory.
func HooksPath(dir string) string {
	if out, err := Run(dir, "rev-parse", "--git-path", "hooks"); err == nil {
		if !filepath.IsAbs(out) {
			out = filepath.Join(dir, out)
		}
		return out
	}
	return filepath.Join(dir, ".git", "hooks")
}

// OwnsPath reports whether p is in the repository's work tree or git directory.
func OwnsPath(dir, p string) bool {
	common, _ := Run(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	for _, root := range []string{Toplevel(dir), common} {
		if rel, err := filepath.Rel(resolve(root), resolve(p)); root != "" && err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// resolve follows links in the part of p that exists.
func resolve(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	if parent := filepath.Dir(p); parent != p {
		return filepath.Join(resolve(parent), filepath.Base(p))
	}
	return p
}

// GitDir returns the per-worktree git directory, used to key locks and run state.
//
// Deprecated: nothing calls it; a run locks in its own folder (internal/store).
func GitDir(dir string) string {
	out, err := Run(dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return ""
	}
	return out
}
