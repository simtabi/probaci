// Package gitx wraps the few git queries local-ci needs. It shells out to git so
// it behaves exactly like the user's git (worktrees, config, hooks path).
package gitx

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Run executes git in dir and returns trimmed stdout.
func Run(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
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

// Dirty reports uncommitted changes (tracked or untracked), ignoring local-ci's
// own run state, which is not part of the project.
func Dirty(dir string) bool {
	out, err := Run(dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return false
	}
	for _, l := range strings.Split(out, "\n") {
		if len(l) < 4 {
			continue
		}
		p := strings.Trim(l[3:], "\"")
		if p == ".local-ci/" || strings.HasPrefix(p, ".local-ci/runs/") || strings.HasPrefix(p, ".local-ci/passing/") || strings.HasPrefix(p, ".local-ci/locks/") || p == ".local-ci/last" || p == ".local-ci/hook-state" {
			continue
		}
		return true
	}
	return false
}

// MergeBase finds the fork point with base, trying origin/<base> then <base>.
func MergeBase(dir, base string) string {
	for _, ref := range []string{"origin/" + base, base} {
		if out, err := Run(dir, "merge-base", "HEAD", ref); err == nil && out != "" {
			return out
		}
	}
	return ""
}

// Changed lists files changed relative to base (committed, staged, unstaged and
// untracked). With base == "" it lists working-tree changes against HEAD.
func Changed(dir, base string) ([]string, error) {
	set := map[string]bool{}
	add := func(out string) {
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				set[l] = true
			}
		}
	}
	if base != "" {
		out, err := Run(dir, "diff", "--name-only", base)
		if err != nil {
			return nil, err
		}
		add(out)
	} else if HEAD(dir) != "" {
		out, _ := Run(dir, "diff", "--name-only", "HEAD")
		add(out)
	}
	out, _ := Run(dir, "ls-files", "--others", "--exclude-standard")
	add(out)
	files := make([]string, 0, len(set))
	for f := range set {
		files = append(files, f)
	}
	return files, nil
}

// Staged lists staged paths (added, copied, modified, renamed).
func Staged(dir string) ([]string, error) {
	out, err := Run(dir, "diff", "--cached", "--name-only", "--diff-filter=ACMR")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// Files lists the files a run snapshot should contain: tracked plus untracked
// files that are not ignored. Deleted tracked files are omitted.
func Files(dir string) ([]string, error) {
	out, err := Run(dir, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// Show returns a file's content at rev, or "" if it did not exist there.
func Show(dir, rev, path string) (string, bool) {
	out, err := Run(dir, "show", rev+":"+path)
	if err != nil {
		return "", false
	}
	return out, true
}

// DiffNumstatStatus returns "status\tpath" lines for changes relative to base,
// including working-tree edits.
func NameStatus(dir, base string) (map[string]string, error) {
	res := map[string]string{}
	if base != "" {
		out, err := Run(dir, "diff", "--name-status", "--no-renames", base)
		if err != nil {
			return nil, err
		}
		for _, l := range strings.Split(out, "\n") {
			if f := strings.SplitN(l, "\t", 2); len(f) == 2 {
				res[f[1]] = f[0][:1]
			}
		}
	}
	out, _ := Run(dir, "ls-files", "--others", "--exclude-standard")
	for _, l := range strings.Split(out, "\n") {
		if l != "" {
			res[l] = "A"
		}
	}
	return res, nil
}

// LastCommitAuthor returns "name <email>" of the last commit touching path.
func LastCommitAuthor(dir, path string) (author string, sha string) {
	out, err := Run(dir, "log", "-1", "--format=%H%x00%an <%ae>", "--", path)
	if err != nil || out == "" {
		return "", ""
	}
	f := strings.SplitN(out, "\x00", 2)
	if len(f) != 2 {
		return "", ""
	}
	return f[1], f[0]
}

// VerifyCommit reports whether sha carries a valid signature.
func VerifyCommit(dir, sha string) bool {
	_, err := Run(dir, "verify-commit", sha)
	return err == nil
}

// RemoteURL returns the push URL of origin.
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

// GitDir returns the per-worktree git directory, used to key locks and run state.
func GitDir(dir string) string {
	out, err := Run(dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return ""
	}
	return out
}
