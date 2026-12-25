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
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// honest are settings under which git compares files with the index itself. The
// project's own configuration, which whoever edits the project can write, could
// otherwise have a program answer that nothing changed, or trust size and time alone.
var honest = []string{"-c", "core.fsmonitor=false", "-c", "core.checkStat=default", "-c", "core.trustctime=true",
	"-c", "core.ignoreStat=false", "-c", "diff.autoRefreshIndex=true", "-c", "core.untrackedCache=false"}

// personal names what the environment tells git about the person and the computer. The
// other GIT_ variables, which git sets for a hook, are about one repository.
var personal = []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "GIT_ATTR_NOSYSTEM", "GIT_EXEC_PATH", "GIT_ALTERNATE_OBJECT_DIRECTORIES"}

// Run executes git in dir and returns trimmed stdout.
func Run(dir string, args ...string) (string, error) { return run(dir, "", nil, args...) }

func run(dir, stdin string, env []string, args ...string) (string, error) {
	limit, all := 30*time.Second, os.Environ()
	if env != nil { // for a git folder of our own
		limit = 10 * time.Minute // git reads every file
		all = slices.DeleteFunc(all, func(v string) bool {
			name, _, _ := strings.Cut(v, "=")
			return strings.HasPrefix(name, "GIT_") && !slices.Contains(personal, name)
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append(append([]string{"-C", dir}, honest...), args...)...)
	// git replace can stand another commit in for a base commit and so hide a diff.
	cmd.Env = append(append(all, "GIT_NO_REPLACE_OBJECTS=1"), env...)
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
// or returns nil. The run state of the project in dir does not count, as no run copies it,
// nor does that of a project beside it; edits hidden from git status do, and so does a
// git that fails.
func Clean(dir string) error { return clean(dir, false) }

// CleanForPush is Clean for a hook, which starts at the top of the repository whatever
// project it is for: the run state of every project below dir is left out.
func CleanForPush(dir string) error { return clean(dir, true) }

func clean(dir string, below bool) error {
	prefix, err := Run(dir, "rev-parse", "--show-prefix")
	if err != nil {
		return err
	}
	// Without renames, a file moved into the run state still shows as deleted.
	out, err := Run(dir, "status", "--porcelain", "--untracked-files=all", "--no-renames", "-z")
	if err != nil {
		return err
	}
	configs, err := Run(dir, "ls-files", "-z", "--full-name", "--", ":(top,glob)**/.probaci.yml")
	if err != nil {
		return err
	}
	projects := nulList(configs)
	for _, l := range nulList(out) {
		if len(l) < 4 {
			continue
		}
		m := runState.FindStringSubmatch(l[3:])
		if m == nil {
			return errors.New("there are uncommitted changes")
		}
		other := l[0] == '?' && slices.Contains(projects, m[1]+".probaci.yml") && (below || !strings.HasPrefix(m[1], prefix))
		if m[1] != prefix && !other {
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

// runState matches what probaci writes in the project whose folder is the first group.
var runState = regexp.MustCompile(`^((?:.*/)?)\.probaci/(?:runs/|passing/|locks/|last$|hook-state$)`)

// HiddenHelp says why git does not show an edit that Hidden lists, and the way out.
const HiddenHelp = "git does not say so: the file is marked in the index (git update-index --no-assume-unchanged --no-skip-worktree FILE), its recorded times are wrong (git add --renormalize FILE), or this repository's own git folder changes how it is read, by a filter (git config --local --get-regexp ^filter), by .git/info/attributes, by core.fileMode or by core.autocrlf, or the file has other line endings, or other bytes for the same text, than git would write (keep a copy, delete it, then git checkout -- FILE). If you need that filter, for git-crypt or nbstripout for example, or that way of ending lines, set it with git config --global, where the project cannot change it, and name the files in a committed .gitattributes"

// Hidden lists tracked files whose content differs from the index, or whose place in the
// index differs from HEAD, although git diff does not say so, and those the index marks so that it would not. The repository's own
// git folder, which whoever edits the project can write, can hide an edit in many ways: a
// filter, attributes, file times recorded while one was set. A run copies what is on disk,
// so such an edit would be tested without being in any commit. A sparse checkout marks the
// files it leaves out, which are not listed.
//
// git therefore compares again from an empty git folder, which has none of those settings
// and an index without marks and file times, so that it reads every file.
func Hidden(dir string) ([]string, error) {
	tags, err := Run(dir, "ls-files", "-v", "-z")
	if err != nil || tags == "" {
		return nil, err
	}
	differs, err := compareAfresh(dir)
	if err != nil {
		return nil, err
	}
	// Asked second, so that an edit made in between is not taken for a hidden one.
	known := map[string]bool{}
	for _, args := range [][]string{diffNames, stagedNames} {
		shown, err := Run(dir, args...)
		if err != nil {
			return nil, err
		}
		for _, f := range nulList(shown) {
			known[f] = true
		}
	}
	sparse, _ := Run(dir, "config", "--bool", "core.sparseCheckout")
	var hidden []string
	for _, l := range nulList(tags) {
		if len(l) < 3 || l[0] != 'S' && (l[0] < 'a' || l[0] > 'z') {
			continue
		}
		f := l[2:]
		known[f] = true
		if skipped := l[0] == 'S' || l[0] == 's'; skipped && sparse == "true" {
			if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(f))); os.IsNotExist(err) {
				continue // the sparse checkout leaves it out
			}
		}
		hidden = append(hidden, f) // marked, so the next edit is hidden too
	}
	for _, f := range differs {
		if !known[f] {
			hidden = append(hidden, f)
		}
	}
	return hidden, nil
}

var diffNames = []string{"diff", "--no-ext-diff", "--no-renames", "--relative", "--name-only", "-z", "--", "."}

var stagedNames = []string{"diff", "--cached", "--no-ext-diff", "--no-renames", "--relative", "--name-only", "-z", "--", "."}

// afresh are the options of the same comparisons in compareAfresh. No run copies a
// submodule, so what git says of one is of no account.
var afresh = []string{"--ignore-submodules=all", "--no-renames", "--relative", "--name-only", "-z"}

// compareAfresh lists the files below dir that differ from the index, or in it from HEAD,
// by a git folder that holds nothing but that index. Attributes come from the index too.
func compareAfresh(dir string) ([]string, error) {
	out, err := Run(dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--absolute-git-dir", "--git-path", "objects", "--git-common-dir", "--show-object-format")
	if err != nil {
		return nil, err
	}
	at := strings.Split(out, "\n")
	if len(at) != 5 {
		return nil, errors.New("the path of the repository has a line break in it, which probaci cannot read")
	}
	top, gitDir, objects, lfs, format := at[0], at[1], at[2], filepath.Join(at[3], "lfs"), at[4]
	entries, err := Run(dir, "ls-files", "--stage", "--full-name", "-z", "--", ":/")
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "probaci-git-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	env := []string{"GIT_DIR=" + tmp, "GIT_WORK_TREE=" + top}
	if _, err := run(tmp, "", []string{}, "init", "-q", "--bare", "--template=", "--object-format="+format, tmp); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(tmp, "objects", "info"), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "objects", "info", "alternates"), []byte(objects+"\n"), 0o600); err != nil {
		return nil, err
	}
	keep, err := keptSettings(dir, gitDir, lfs)
	if err != nil {
		return nil, err
	}
	own, err := os.ReadFile(filepath.Join(tmp, "config"))
	if err != nil {
		return nil, err
	}
	for _, s := range keep {
		own = append(own, s.String()...)
	}
	if err := os.WriteFile(filepath.Join(tmp, "config"), own, 0o600); err != nil {
		return nil, err
	}
	fresh := func(stdin string, attributes string, args ...string) (string, error) {
		e := env
		if attributes != "" {
			e = append(slices.Clone(env), "GIT_ATTR_SOURCE="+attributes)
		}
		return run(dir, stdin, e, args...)
	}
	load := func() error { // without file times
		_, err := fresh(entries, "", "update-index", "-z", "--index-info")
		return err
	}
	if err := load(); err != nil {
		return nil, err
	}
	// Fails in the middle of a merge, when the tree is not clean anyway.
	attributes, _ := fresh("", "", "write-tree", "--missing-ok")
	// Compares by the id of what is on disk, which "git diff" does not in every case.
	compare := func(attributes string, set ...string) (string, error) {
		if _, err := fresh("", attributes, append(slices.Clone(set), "update-index", "-q", "--unmerged", "--refresh")...); err != nil {
			return "", err
		}
		return fresh("", attributes, slices.Concat(set, []string{"diff-files"}, afresh, []string{"--", "."})...)
	}
	out, err = compare(attributes)
	if err != nil {
		if strings.Contains(err.Error(), "filter '") {
			err = fmt.Errorf("%w; the program of that filter has to be on the PATH of probaci", err)
		}
		return nil, err
	}
	ident, err := fresh("", attributes, "ls-files", "-z", "--", ":(attr:ident)")
	if err != nil {
		return nil, err
	}
	differs := map[string]bool{}
	for _, f := range nulList(out) {
		differs[f] = true
	}
	for _, f := range nulList(ident) {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue // git lists it, and reading a pipe would block
		}
		b, err := os.ReadFile(p)
		if err == nil && bytes.Contains(gitIdent.ReplaceAll(b, nil), []byte("$Id:")) {
			differs[f] = true // git takes anything up to the next $ for its own text
		}
	}
	for _, look := range []func(string, string, gitRun) ([]string, error){reencoded, otherEndings} {
		found, err := look(dir, attributes, fresh)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			differs[f] = true
		}
	}
	var list []string
	if head := HEAD(dir); head != "" && attributes != "" {
		staged, err := fresh("", "", slices.Concat([]string{"diff-tree", "-r"}, afresh, []string{head, attributes, "--", "."})...)
		if err != nil {
			return nil, err
		}
		list = nulList(staged)
	}
	if len(differs) == 0 {
		return list, nil
	}
	// A file that is the commit's byte for byte is no edit, although git would write it
	// in another way today, as after a line was added to .gitattributes.
	none, err := fresh("", "", "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return nil, err
	}
	env = append(env, "GIT_ATTR_NOSYSTEM=1")
	if err := load(); err != nil {
		return nil, err
	}
	out, err = compare(none, "-c", "core.autocrlf=false", "-c", "core.attributesFile="+os.DevNull)
	if err != nil {
		return nil, err
	}
	for _, f := range nulList(out) {
		if differs[f] && !slices.Contains(list, f) {
			list = append(list, f)
		}
	}
	return list, nil
}

// gitRun runs git in the git folder of compareAfresh.
type gitRun func(stdin, attributes string, args ...string) (string, error)

// otherEndings lists the files that git calls unchanged although their lines end in CRLF
// where the commit has LF and git would not write CRLF, or only some of them do. A shell
// reads such a script as another program. Files with a filter are left to that filter.
func otherEndings(dir, attributes string, git gitRun) ([]string, error) {
	out, err := git("", attributes, "ls-files", "--eol", "-z", "--", ".", ":(exclude,attr:filter)")
	if err != nil {
		return nil, err
	}
	var list []string
	writes := map[string]bool{} // whether git writes CRLF, by the attributes of a file
	for _, l := range nulList(out) {
		info, f, _ := strings.Cut(l, "\t")
		at := strings.Fields(info) // i/lf w/crlf attr/text=auto eol=crlf
		if len(at) < 3 || at[0] != "i/lf" || at[2] == "attr/-text" {
			continue
		}
		switch at[1] {
		case "w/mixed":
			list = append(list, f)
		case "w/crlf":
			attr := strings.Join(at[2:], " ")
			crlf, known := writes[attr]
			if !known {
				written, err := git("", attributes, "cat-file", "--filters", ":./"+f)
				if err != nil {
					return nil, err
				}
				crlf = strings.Contains(written+"\n", "\r\n")
				writes[attr] = crlf
			}
			if !crlf {
				list = append(list, f)
			}
		}
	}
	return list, nil
}

// reencoded lists the files with a working-tree-encoding that are not what git would
// write. git compares their text, and in some encodings, such as UTF-7, other bytes are the
// same text. UTF-16 and UTF-32 have one form for each text, but for the order of the bytes.
// How lines end, and whether $Id$ is written out, is looked at elsewhere.
func reencoded(dir, attributes string, git gitRun) ([]string, error) {
	files, err := git("", "", "ls-files", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	out, err := git(files, attributes, "check-attr", "-z", "--stdin", "working-tree-encoding")
	if err != nil {
		return nil, err
	}
	var list []string
	f := strings.Split(out, "\x00") // a file, the attribute and its value
	for i := 0; i+2 < len(f); i += 3 {
		if slices.Contains([]string{"unspecified", "unset", "set", ""}, f[i+2]) || wideEncoding.MatchString(f[i+2]) {
			continue
		}
		p := filepath.Join(dir, filepath.FromSlash(f[i]))
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		written, err := git("", attributes, "cat-file", "--filters", ":./"+f[i])
		if err != nil && attributes == "" { // no such file at stage 0, in the middle of a merge
			continue
		}
		if err != nil {
			return nil, err
		}
		if plain(string(b)) != plain(written) {
			list = append(list, f[i])
		}
	}
	return list, nil
}

var wideEncoding = regexp.MustCompile(`(?i)^UTF-?(?:8|16|32)(?:[LB]E)?(?:-BOM)?$`)

// plain is s with $Id$ and the ends of its lines as in a commit, and none at its own end.
func plain(s string) string {
	s = strings.ReplaceAll(gitIdent.ReplaceAllLiteralString(s, "$Id$"), "\r\n", "\n")
	return strings.TrimRight(s, "\r\n")
}

// gitIdent is what git itself writes for $Id$.
var gitIdent = regexp.MustCompile(`\$Id: (?:[0-9a-f]{40}|[0-9a-f]{64}) \$`)

// keptSettings are the settings that compareAfresh goes by, beside those of the person:
// what the file system can do, and the programs that "git lfs install
// --local" writes, which are known to compare honestly. A filter of the person's own, such
// as git-crypt, may read the repository, so it is run with the real git folder.
func keptSettings(dir, gitDir, lfs string) ([]setting, error) {
	all, err := settings(dir)
	if err != nil {
		return nil, err
	}
	modes, links := keepsModesAndLinks(gitDir)
	keep := []setting{
		{key: "lfs.storage", value: lfs},
		{key: "core.fileMode", value: strconv.FormatBool(modes)},
		{key: "core.symlinks", value: strconv.FormatBool(links)},
	}
	// In a shell command git puts a file's name for %f, and % for %%.
	real := "unset GIT_ATTR_SOURCE GIT_CONFIG_PARAMETERS; export GIT_DIR='" + strings.NewReplacer("'", `'\''`, "%", "%%").Replace(gitDir) + "'; "
	for _, s := range all { // the last one of a key counts, here as in git
		filter := strings.HasPrefix(s.key, "filter.") && (strings.HasSuffix(s.key, ".clean") || strings.HasSuffix(s.key, ".process"))
		switch {
		case slices.Contains([]string{"core.autocrlf", "core.eol"}, s.key) && !s.projects(), s.key == "core.ignorecase", s.key == "core.precomposeunicode":
			keep = append(keep, s)
		case s.key == "filter.lfs.clean" && s.value == "git-lfs clean -- %f", s.key == "filter.lfs.process" && s.value == "git-lfs filter-process":
			keep = append(keep, s)
		case filter && !s.projects() && s.value != "":
			keep = append(keep, setting{key: s.key, value: real + s.value})
		}
	}
	return keep, nil
}

// keepsModesAndLinks tries what "git init" tries: whether the file system keeps the
// executable bit and symbolic links. The settings of that name can be changed later.
func keepsModesAndLinks(gitDir string) (modes, links bool) {
	tmp, err := os.MkdirTemp(gitDir, "probaci-try-")
	if err != nil {
		return runtime.GOOS != "windows", runtime.GOOS != "windows"
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "file")
	executable := func(mode os.FileMode) bool {
		_ = os.Chmod(file, mode)
		fi, err := os.Lstat(file)
		return err == nil && fi.Mode()&0o100 != 0
	}
	if err := os.WriteFile(file, nil, 0o600); err == nil {
		modes = executable(0o700) && !executable(0o600)
	}
	return modes, os.Symlink("file", filepath.Join(tmp, "link")) == nil
}

// A setting of git and where it is set: system, global, local, worktree or command.
type setting struct{ scope, key, value string }

// String is s as git's configuration files have it.
func (s setting) String() string {
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace
	section, key, _ := strings.Cut(s.key, ".")
	if dot := strings.LastIndex(key, "."); dot >= 0 { // git allows no line break in the name
		section, key = section+` "`+quote(key[:dot])+`"`, key[dot+1:]
	}
	return "[" + section + "]\n\t" + key + ` = "` + quote(s.value) + "\"\n"
}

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
