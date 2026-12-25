// Package hooks installs git hooks that run probaci: plain hooks by default, or
// a lefthook.yml when the project already uses lefthook.
package hooks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/store"
)

// Marker identifies a hook file probaci wrote.
const Marker = "# probaci:managed"

// Scripts are the plain git hooks of a project at the top of its repository. A previous hook is kept as <name>.pre-probaci
// and still runs first, so installing never removes someone else's hook.
var Scripts = map[string]string{
	"pre-commit": "#!/bin/sh\n" + Marker + "\n" +
		"prev=\"$(dirname \"$0\")/pre-commit.pre-probaci\"\n" +
		"[ -x \"$prev\" ] && { \"$prev\" \"$@\" || exit $?; }\n" +
		"exec probaci run . --tier pre-commit --staged --reviewed-only\n",
	"pre-push": "#!/bin/sh\n" + Marker + "\n" +
		"prev=\"$(dirname \"$0\")/pre-push.pre-probaci\"\n" +
		"# git lists the pushed refs on stdin; the earlier hook may want them too.\n" +
		"refs=\n" +
		"[ -t 0 ] || refs=$(cat)\n" +
		"[ -x \"$prev\" ] && { printf '%s\\n' \"$refs\" | \"$prev\" \"$@\" || exit $?; }\n" +
		"# The tier tests what is checked out, so only that may be pushed.\n" +
		"printf '%s\\n' \"$refs\" | probaci hook git pre-push || exit 1\n" +
		"# A failing pre-push run blocks the push. `git push --no-verify` skips this,\n" +
		"# and the missing probaci/pre-push commit status then shows the bypass.\n" +
		"probaci run . --tier pre-push --reviewed-only || exit 1\n" +
		"probaci status post --if-configured || true\n",
}

// projectLine names the project in a hook for one that is not at the top.
const projectLine = "# probaci:project "

// script is the hook name for the project at rel, a path below the top of the work
// tree, where git runs hooks. "." is the top itself.
func script(name, rel string) string {
	if rel == "." {
		return Scripts[name]
	}
	s := forProject(Scripts[name], rel)
	return strings.Replace(s, Marker+"\n", Marker+"\n"+projectLine+rel+"\n", 1)
}

// forProject points the probaci commands in text at the project in rel.
func forProject(text, rel string) string {
	if rel == "." {
		return text
	}
	q := "'" + strings.ReplaceAll("./"+rel, "'", `'\''`) + "'"
	return strings.NewReplacer("probaci run .", "probaci run "+q, "probaci status post", "probaci status post "+q).Replace(text)
}

// projectOf reads which project a hook that probaci wrote is for.
func projectOf(hook string) string {
	if _, rest, ok := strings.Cut(hook, "\n"+projectLine); ok {
		rel, _, _ := strings.Cut(rest, "\n")
		return rel
	}
	return "."
}

// place finds the top of the work tree and the project's path below it. A folder
// without a configuration of its own belongs to the project above it.
func place(root string) (top, rel string) {
	top = gitx.Toplevel(root)
	if _, project, err := config.Find(root); err == nil {
		root = project
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		real = root
	}
	realTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		realTop = top
	}
	r, err := filepath.Rel(realTop, real)
	if err != nil || !filepath.IsLocal(r) {
		return top, "." // the configuration is above the repository
	}
	return top, filepath.ToSlash(r)
}

// lefthookFor is Lefthook for the project at rel, which the quotes of a shell word
// make a block of text in YAML.
func lefthookFor(rel string) string {
	if rel == "." {
		return Lefthook
	}
	return strings.ReplaceAll(forProject(Lefthook, rel), "run: ", "run: |\n        ")
}

// SangeCommand binds probaci's check in a repository that sange guards.
const SangeCommand = "sange hooks add probaci"

// sangeRuns reports whether sange guards root and has a gate that runs probaci. Hooks
// of our own would then run every check twice.
func sangeRuns(root string) bool {
	if _, err := gitx.Run(root, "config", "--get", "hook.sange-pre-push.command"); err != nil {
		return false
	}
	if on, err := gitx.Run(root, "config", "--type=bool", "--get", "hook.sange-pre-push.enabled"); err == nil && on == "false" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "sange", "hooks", "add", "probaci", "--dry-run", "-C", root).Run() == nil
}

// Lefthook is the lefthook.yml written when lefthook is the chosen manager.
const Lefthook = `# probaci:managed
pre-commit:
  jobs:
    - name: probaci
      run: probaci run . --tier pre-commit --staged --reviewed-only
pre-push:
  jobs:
    - name: probaci
      use_stdin: true
      run: probaci hook git pre-push && probaci run . --tier pre-push --reviewed-only
`

// Result describes what changed.
type Result struct {
	Manager string   `json:"manager"`
	Written []string `json:"written"`
	Kept    []string `json:"kept,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// Install writes hooks. manager is "git", "lefthook" or "auto", which writes none where
// sange already runs probaci.
func Install(root, manager string) (*Result, error) {
	if !gitx.IsRepo(root) {
		return nil, errors.New("not a git repository")
	}
	top, rel := place(root)
	if strings.ContainsFunc(rel, unicode.IsControl) {
		return nil, fmt.Errorf("the project's path %q holds a control character, which a hook cannot name", rel)
	}
	if manager == "auto" {
		if sangeRuns(top) {
			return &Result{Manager: "sange", Written: []string{}, Notes: []string{"sange guards this repository, so no hook was written; bind the check there with `" + SangeCommand + "`"}}, nil
		}
		manager = "git"
		if _, err := os.Stat(filepath.Join(top, "lefthook.yml")); err == nil {
			manager = "lefthook"
		}
	}
	res := &Result{Manager: manager}
	if manager == "lefthook" {
		p, body := filepath.Join(top, "lefthook.yml"), lefthookFor(rel)
		if b, err := os.ReadFile(p); err == nil && !strings.Contains(string(b), Marker) {
			if strings.Contains(string(b), "probaci run") {
				res.Kept = append(res.Kept, p)
				return res, nil
			}
			return nil, fmt.Errorf("lefthook.yml exists without probaci; add these jobs to it by hand:\n%s", body)
		}
		if err := store.WriteIn(top, p, []byte(body), 0o644); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, p)
		if _, err := exec.LookPath("lefthook"); err != nil {
			res.Notes = append(res.Notes, "lefthook is not on PATH; install it, then run `lefthook install`")
		} else if out, err := lefthookInstall(top); err != nil {
			res.Notes = append(res.Notes, "lefthook install: "+strings.TrimSpace(string(out)))
		}
		return res, nil
	}
	dir := gitx.HooksPath(root)
	if !gitx.OwnsPath(root, dir) {
		return nil, fmt.Errorf("git runs hooks from %s (core.hooksPath), which other repositories may share; set core.hooksPath for this repository, or add `probaci run --tier pre-push` to that hook by hand", dir)
	}
	// husky's own scripts find the project's by the name they are run under, so moving
	// one aside would silently stop the hook it stands for.
	if parent := filepath.Dir(dir); filepath.Base(dir) == "_" && filepath.Base(parent) == ".husky" {
		return nil, fmt.Errorf("husky runs this repository's hooks. Add this line to .husky/pre-commit:\n  %s\nand this one to .husky/pre-push:\n  %s",
			forProject("probaci run . --tier pre-commit --staged --reviewed-only", rel), forProject("probaci hook git pre-push && probaci run . --tier pre-push --reviewed-only", rel))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// Checked for both before either is written, so a refusal changes nothing.
	for name := range Scripts {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if strings.Contains(string(b), Marker) {
			if other := projectOf(string(b)); other != rel {
				return nil, fmt.Errorf("%s already checks the project in %q, and a hook checks one project; run `probaci hooks uninstall` first, or call both from a hook of your own", p, other)
			}
			continue
		}
		if _, err := os.Stat(p + ".pre-probaci"); err == nil {
			return nil, fmt.Errorf("%s was replaced after probaci saved the earlier hook as %s.pre-probaci; merge the two by hand, then install again", p, name)
		}
	}
	for name := range Scripts {
		p, body := filepath.Join(dir, name), script(name, rel)
		if b, err := os.ReadFile(p); err == nil && !strings.Contains(string(b), Marker) {
			if err := os.Rename(p, p+".pre-probaci"); err != nil {
				return nil, err
			}
			res.Kept = append(res.Kept, p+".pre-probaci")
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, p)
	}
	return res, nil
}

// Outdated names the hooks an earlier probaci installed, which may let through what
// today's refuse.
func Outdated(root string) []string {
	var out []string
	dir := gitx.HooksPath(root)
	for name := range Scripts {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil && strings.Contains(string(b), Marker) && string(b) != script(name, projectOf(string(b))) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Uninstall removes only hooks probaci wrote, restoring any hook it moved aside.
func Uninstall(root string) (*Result, error) {
	res := &Result{Manager: "git"}
	dir := gitx.HooksPath(root)
	for name := range Scripts {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), Marker) {
			continue
		}
		if err := os.Remove(p); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, p+" (removed)")
		if _, err := os.Stat(p + ".pre-probaci"); err == nil {
			if err := os.Rename(p+".pre-probaci", p); err != nil {
				return nil, err
			}
			res.Kept = append(res.Kept, p+" (restored)")
		}
	}
	lf := filepath.Join(gitx.Toplevel(root), "lefthook.yml")
	if b, err := os.ReadFile(lf); err == nil && strings.HasPrefix(string(b), Marker) {
		if err := os.Remove(lf); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, lf+" (removed)")
		res.Notes = append(res.Notes, "run `lefthook uninstall` to remove lefthook's own hook shims")
	}
	return res, nil
}

// CheckPush reads the refs git gives a pre-push hook, one per line as
// "<local ref> <local sha> <remote ref> <remote sha>", and refuses a push of
// anything but the checked-out commit in a clean tree: that is all the pre-push
// tier tests. Deleting a remote branch pushes no code and is allowed.
func CheckPush(root string, refs io.Reader) error {
	b, err := io.ReadAll(io.LimitReader(refs, 1<<20))
	if err != nil {
		return err
	}
	pushed := false
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Fields(l)
		if len(f) != 4 {
			return fmt.Errorf("cannot read the pushed refs from git: %q", l)
		}
		if strings.Trim(f[1], "0") == "" {
			continue // a deletion
		}
		pushed = true
		commit, err := gitx.Run(root, "rev-parse", "--verify", "-q", f[1]+"^{commit}") // a tag object names a commit
		if err != nil {
			return fmt.Errorf("%s does not point at a commit", f[0])
		}
		if head := gitx.HEAD(root); commit != head {
			return fmt.Errorf("%s is %.12s but %.12s is checked out, and only the checked-out commit is tested; check it out and push again", f[0], commit, head)
		}
	}
	if pushed {
		if err := gitx.CleanForPush(root); err != nil {
			return fmt.Errorf("the tests would not run on what is pushed: %w; commit or stash what is not committed and push again", err)
		}
	}
	return nil
}

// lefthookInstall runs `lefthook install`, bounded so a hung lefthook cannot
// hang probaci.
func lefthookInstall(root string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, "lefthook", "-C", root, "install").CombinedOutput()
}
