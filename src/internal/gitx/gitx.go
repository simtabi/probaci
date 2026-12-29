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

// Shell is the program that runs shell commands on this machine: sh, and on Windows the
// one that comes with Git, whose installer leaves it off the PATH. The bash of a PATH
// there can be the one that starts a Linux system beside Windows, so it is not used.
func Shell() (string, error) {
	if runtime.GOOS != "windows" {
		return exec.LookPath("sh")
	}
	programs, _ := exec.Command("git", "--exec-path").Output()
	if sh := shellOfGit(strings.TrimSpace(string(programs))); sh != "" {
		return sh, nil
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		return sh, nil
	}
	return "", errors.New("no sh found; install Git for Windows, which brings one")
}

// shellOfGit finds the shell of the Git for Windows whose own programs are in the folder
// programs, such as C:/Program Files/Git/mingw64/libexec/git-core.
func shellOfGit(programs string) string {
	if programs == "" {
		return ""
	}
	sh := filepath.Join(filepath.FromSlash(programs), "..", "..", "..", "bin", "sh.exe")
	if fi, err := os.Stat(sh); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return sh
}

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
// index differs from HEAD, although git diff does not say so, and those the index marks so
// that it would not. The repository's own git folder, which whoever edits the project can write, can hide an edit in many ways: a
// filter, attributes, file times recorded while one was set. A run copies what is on disk,
// so such an edit would be tested without being in any commit. A sparse checkout marks the
// files it leaves out, which are not listed: a run takes them from the index.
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

// afresh are the options of the same comparisons in compareAfresh. A run takes
// a submodule from its recorded commit unless it is changed, which SubmodulesChanged says.
var afresh = []string{"--ignore-submodules=all", "--no-renames", "--relative", "--name-only", "-z"}

// freshFolder is a git folder of our own beside the project's: it holds nothing but the
// project's index, without marks and file times, and the settings that keptSettings names.
type freshFolder struct {
	dir, path, entries string
	prefix             string          // of the project in the repository, with a slash at its end
	unmerged           map[string]bool // files in conflict, by their path in the repository
	env                []string
}

// newFreshFolder makes one with the given entries of an index, or else with those of the
// project's. git is what asks the project itself.
func newFreshFolder(dir, entries string, git func(string, ...string) (string, error)) (g *freshFolder, err error) {
	out, err := git(dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--show-prefix", "--absolute-git-dir", "--git-path", "objects", "--git-common-dir", "--show-object-format")
	if err != nil {
		return nil, err
	}
	at := strings.Split(out, "\n")
	if len(at) != 6 {
		return nil, errors.New("the path of the repository has a line break in it, which probaci cannot read")
	}
	top, prefix, gitDir, objects, lfs, format := at[0], at[1], at[2], at[3], filepath.Join(at[4], "lfs"), at[5]
	if entries == "" {
		if entries, err = git(dir, "ls-files", "--stage", "--full-name", "-z", "--", ":/"); err != nil {
			return nil, err
		}
	}
	tmp, err := os.MkdirTemp("", "probaci-git-")
	if err != nil {
		return nil, err
	}
	g = &freshFolder{dir: dir, path: tmp, entries: entries, prefix: prefix, unmerged: map[string]bool{}}
	for _, e := range nulList(entries) { // 100644 id 0<tab>path
		if info, f, _ := strings.Cut(e, "\t"); !strings.HasSuffix(info, " 0") {
			g.unmerged[f] = true
		}
	}
	g.env = []string{"GIT_DIR=" + tmp, "GIT_WORK_TREE=" + top}
	defer func() {
		if err != nil {
			g.remove()
		}
	}()
	if _, err := run(tmp, "", []string{}, "init", "-q", "--bare", "--template=", "--object-format="+format, tmp); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(tmp, "objects", "info"), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "objects", "info", "alternates"), []byte(objects+"\n"), 0o600); err != nil {
		return nil, err
	}
	keep, err := keptSettings(dir, gitDir, lfs, git)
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
	return g, g.load()
}

func (g *freshFolder) remove() { _ = os.RemoveAll(g.path) }

// load fills the index, without file times.
func (g *freshFolder) load() error {
	_, err := g.git(g.entries, "", "update-index", "-z", "--index-info")
	return err
}

// attributes is the tree that attributes are read from. There is none in the middle of a
// merge, when the project is not clean anyway.
func (g *freshFolder) attributes() string {
	tree, _ := g.git("", "", "write-tree", "--missing-ok")
	return tree
}

// git runs git in the folder of the project.
func (g *freshFolder) git(stdin, attributes string, args ...string) (string, error) {
	env := g.env
	if attributes != "" {
		env = append(slices.Clone(env), "GIT_ATTR_SOURCE="+attributes)
	}
	return run(g.dir, stdin, env, args...)
}

// WriteLeftOut writes the files of the project in dir that a sparse checkout leaves out
// into to, a copy of that project, as the index has them, and says how many. A file that
// to has already stays as it is. In a partial clone git fetches what is missing.
func WriteLeftOut(dir, to string) (int, error) {
	out, err := Run(dir, "ls-files", "-v", "--stage", "-z")
	if err != nil {
		return 0, err
	}
	copied, err := os.OpenRoot(to) // refuses a path that a link takes out of the copy
	if err != nil {
		return 0, err
	}
	defer func() { _ = copied.Close() }()
	var files, ids []string
	for _, l := range nulList(out) { // S 100644 id 0<tab>path
		info, f, _ := strings.Cut(l, "\t")
		at := strings.Fields(info)
		if len(at) != 4 || !strings.EqualFold(at[0], "S") || at[1] == "160000" {
			continue
		}
		if _, err := copied.Lstat(filepath.FromSlash(f)); err == nil {
			continue
		}
		files, ids = append(files, f), append(ids, at[2])
	}
	if len(files) == 0 {
		return 0, nil
	}
	failed := func(err error) (int, error) {
		return 0, fmt.Errorf("%s (%d in all) is left out by the sparse checkout, and a run needs it: %w; \"git sparse-checkout disable\" brings such files back", files[0], len(files), err)
	}
	if _, err := run(dir, strings.Join(ids, "\n")+"\n", []string{}, "cat-file", "--batch-check"); err != nil {
		return failed(err)
	}
	tmp, err := os.MkdirTemp(filepath.Dir(to), "left-out-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	g, err := newFreshFolder(dir, "", Run)
	if err != nil {
		return 0, err
	}
	defer g.remove()
	if err := g.write(g.attributes(), files, tmp); err != nil {
		return failed(err)
	}
	for _, f := range files {
		p := filepath.Join(to, filepath.FromSlash(f))
		if err := copied.MkdirAll(filepath.Dir(filepath.FromSlash(f)), 0o755); err != nil {
			return failed(err)
		}
		if err := os.Rename(filepath.Join(tmp, filepath.FromSlash(g.prefix+f)), p); err != nil {
			return failed(err)
		}
	}
	return len(files), nil
}

// compareAfresh lists the files below dir that differ from the index, or in it from HEAD,
// by a git folder that holds nothing but that index. Attributes come from the index too.
func compareAfresh(dir string) ([]string, error) {
	g, err := newFreshFolder(dir, "", Run)
	if err != nil {
		return nil, err
	}
	defer g.remove()
	fresh, attributes := g.git, g.attributes()
	// Compares by the id of what is on disk, which "git diff" does not in every case.
	compare := func(attributes string, set ...string) (string, error) {
		if _, err := fresh("", attributes, append(slices.Clone(set), "update-index", "-q", "--unmerged", "--refresh")...); err != nil {
			return "", err
		}
		return fresh("", attributes, slices.Concat(set, []string{"diff-files"}, afresh, []string{"--", "."})...)
	}
	out, err := compare(attributes)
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
	unlike, err := g.unlikeGit(attributes)
	if err != nil {
		return nil, err
	}
	for _, f := range unlike {
		differs[f] = true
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
	g.env = append(g.env, "GIT_ATTR_NOSYSTEM=1")
	if err := g.load(); err != nil {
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

// unlikeGit lists the files that git calls unchanged although they are not what it would
// write: lines that end in CRLF where neither the commit nor git has that, or only some of
// them, which a shell reads as another program, and other bytes for the same text, which
// encodings such as UTF-7 have. A file with a filter is left to that filter.
func (g *freshFolder) unlikeGit(attributes string) ([]string, error) {
	out, err := g.git("", attributes, "ls-files", "--eol", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	ends, names := map[string][]string{}, []string{}
	for _, l := range nulList(out) {
		info, f, _ := strings.Cut(l, "\t")
		at := strings.Fields(info) // i/lf w/crlf attr/text=auto eol=crlf
		if fi, err := os.Lstat(filepath.Join(g.dir, filepath.FromSlash(f))); err != nil || !fi.Mode().IsRegular() || len(at) < 3 || g.unmerged[g.prefix+f] {
			continue
		}
		ends[f], names = at, append(names, f)
	}
	filter, encoding, err := g.conversions(attributes, names)
	if err != nil {
		return nil, err
	}
	var list, look []string
	sameWay := map[string][]string{} // files with CRLF, by what decides how git ends their lines
	for _, f := range names {
		at := ends[f]
		switch {
		case filter[f] != "":
		case encoding[f] != "", at[2] == "attr/text" && (at[0] == "i/-text" || at[1] == "w/-text"):
			look = append(look, f)
		case at[0] != "i/lf" || at[2] == "attr/-text":
		case at[1] == "w/mixed":
			list = append(list, f)
		case at[1] == "w/crlf":
			way := strings.Join(at[2:], " ")
			if sameWay[way] == nil {
				look = append(look, f)
			}
			sameWay[way] = append(sameWay[way], f)
		}
	}
	if len(look) == 0 {
		return list, nil
	}
	tmp, err := os.MkdirTemp(g.path, "written-")
	if err != nil {
		return nil, err
	}
	if err := g.write(attributes, look, tmp); err != nil {
		return nil, err
	}
	for _, f := range look {
		disk, err := os.ReadFile(filepath.Join(g.dir, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		written, err := os.ReadFile(filepath.Join(tmp, filepath.FromSlash(g.prefix+f)))
		if err != nil {
			return nil, err
		}
		width := 1
		if m := wideEncoding.FindStringSubmatch(encoding[f]); m != nil {
			width = map[string]int{"8": 1, "16": 2, "32": 4}[m[1]]
		} else if encoding[f] != "" && plain(string(disk)) != plain(string(written)) {
			list = append(list, f)
			continue
		}
		if n := crlfs(disk, width); n == 0 || n == crlfs(written, width) {
			continue
		}
		if same := sameWay[strings.Join(ends[f][2:], " ")]; len(same) > 0 && same[0] == f {
			list = append(list, same...)
		} else {
			list = append(list, f)
		}
	}
	return list, nil
}

// conversions gives the filter and the working-tree-encoding of each file that has one.
func (g *freshFolder) conversions(attributes string, files []string) (filter, encoding map[string]string, err error) {
	filter, encoding = map[string]string{}, map[string]string{}
	if len(files) == 0 {
		return filter, encoding, nil
	}
	out, err := g.git(strings.Join(files, "\x00")+"\x00", attributes, "check-attr", "-z", "--stdin", "filter", "working-tree-encoding")
	if err != nil {
		return nil, nil, err
	}
	at := strings.Split(out, "\x00") // path, attribute, value
	for i := 0; i+2 < len(at); i += 3 {
		if v := at[i+2]; v == "unspecified" || v == "unset" || v == "set" {
			continue
		}
		if at[i+1] == "filter" {
			filter[at[i]] = at[i+2]
		} else {
			encoding[at[i]] = at[i+2]
		}
	}
	return filter, encoding, nil
}

// write writes files as git would check them out into to, below the project's own path in
// the repository. A filter that fails is an error: git would write the file as stored.
func (g *freshFolder) write(attributes string, files []string, to string) error {
	filters, _ := g.git("", "", "config", "-z", "--name-only", "--get-regexp", `^filter\.`)
	var args []string
	for _, key := range nulList(filters) {
		args = append(args, "-c", key[:strings.LastIndex(key, ".")]+".required=true")
	}
	args = append(args, "checkout-index", "--force", "-z", "--stdin", "--prefix="+filepath.ToSlash(to)+"/")
	_, err := g.git(strings.Join(files, "\x00")+"\x00", attributes, args...)
	return err
}

// crlfs counts the lines that end in CRLF in text whose characters are width bytes wide.
func crlfs(b []byte, width int) int {
	n := 0
	for i := 0; i+2*width <= len(b); i += width {
		if string(bytes.Trim(b[i:i+width], "\x00")) == "\r" && string(bytes.Trim(b[i+width:i+2*width], "\x00")) == "\n" {
			n++
		}
	}
	return n
}

var wideEncoding = regexp.MustCompile(`(?i)^UTF-?(8|16|32)(?:[LB]E)?(?:-BOM)?$`)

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
func keptSettings(dir, gitDir, lfs string, git func(string, ...string) (string, error)) ([]setting, error) {
	all, err := settings(dir, git)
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
		filter := strings.HasPrefix(s.key, "filter.") && (strings.HasSuffix(s.key, ".clean") || strings.HasSuffix(s.key, ".smudge") || strings.HasSuffix(s.key, ".process"))
		switch {
		case slices.Contains([]string{"core.autocrlf", "core.eol", "core.attributesfile"}, s.key) && !s.projects(), s.key == "core.ignorecase", s.key == "core.precomposeunicode":
			keep = append(keep, s)
		case s.key == "filter.lfs.clean" && s.value == "git-lfs clean -- %f", s.key == "filter.lfs.smudge" && s.value == "git-lfs smudge -- %f", s.key == "filter.lfs.process" && s.value == "git-lfs filter-process":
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
func settings(dir string, git func(string, ...string) (string, error)) ([]setting, error) {
	out, err := git(dir, "config", "--list", "--show-scope", "-z")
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
	all, err := settings(dir, Run)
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
