// Package vcs recognises version-control systems and exports what a project has
// committed, so `run --committed` tests that and not the files being edited.
// Everything else that reads history (guardrails, hooks, statuses) is git only.
package vcs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Checkout is a working copy of one version-control system.
type Checkout struct {
	System string `json:"system"`
	Root   string `json:"root"`
	// CanExport says whether `run --committed` can read this system.
	CanExport bool `json:"can_export"`
}

// Only is the one system to look for, or "" for all. It is this person's setting, read
// once when local-ci starts; a checkout inside another system's needs it.
var Only string

// Detect finds the working copy dir is in, the nearest one first, or nil.
func Detect(dir string) *Checkout {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	is := func(d, system string, names ...string) bool {
		return (Only == "" || Only == system) && slices.ContainsFunc(names, func(n string) bool { return has(d, n) })
	}
	for d := abs; ; d = filepath.Dir(d) {
		switch {
		case is(d, "git", ".git"):
			return &Checkout{"git", d, true}
		case is(d, "hg", ".hg"):
			return &Checkout{"hg", d, true}
		case is(d, "svn", ".svn"):
			return &Checkout{"svn", d, true}
		case is(d, "fossil", ".fslckout", "_FOSSIL_"):
			return &Checkout{"fossil", d, true}
		case is(d, "bzr", ".bzr"):
			return &Checkout{"bzr", d, true}
		case is(d, "sl", ".sl"):
			return &Checkout{"sl", d, true}
		case is(d, "p4", ".p4config", "P4CONFIG"):
			return &Checkout{"p4", d, false}
		case is(d, "cvs", "CVS/Root"):
			return &Checkout{"cvs", d, false}
		}
		if filepath.Dir(d) == d {
			return nil
		}
	}
}

func has(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
	return err == nil
}

// Export writes the revision the checkout is at into dest, an empty folder, and
// returns that revision. What was changed, added or left untracked since is not in it.
func (c *Checkout) Export(ctx context.Context, dest string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	switch c.System {
	case "git":
		return c.git(ctx, dest)
	case "hg", "sl":
		rev, err := c.run(ctx, c.System, "id", "-i", "-r", ".")
		if err != nil {
			return "", err
		}
		_, err = c.run(ctx, c.System, "archive", "--config", "ui.archivemeta=False", "--type", "files", "-r", rev, dest)
		return rev, err
	case "svn":
		rev, err := c.run(ctx, "svn", "info", "--non-interactive", "--show-item", "revision", ".")
		if err != nil {
			return "", err
		}
		// Without BASE, svn exports the edited files.
		_, err = c.run(ctx, "svn", "export", "--quiet", "--non-interactive", "--force", "-r", "BASE", ".", dest)
		return "r" + rev, err
	case "fossil":
		return c.fossil(ctx, dest)
	case "bzr":
		rev, err := c.run(ctx, "bzr", "revno", "--tree")
		if err != nil {
			return "", err
		}
		// bzr makes the folder itself and refuses one that exists.
		if err := os.Remove(dest); err != nil {
			return "", err
		}
		_, err = c.run(ctx, "bzr", "export", "-r", rev, dest)
		return "r" + rev, err
	}
	return "", fmt.Errorf("local-ci recognises %s but cannot export a committed revision from it; run without --committed", c.System)
}

// git reads HEAD into an index of its own, so the project's index is not touched.
func (c *Checkout) git(ctx context.Context, dest string) (string, error) {
	rev, err := c.run(ctx, "git", "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	index := dest + ".index"
	defer os.Remove(index)
	if _, err := c.runEnv(ctx, []string{"GIT_INDEX_FILE=" + index}, "git", "read-tree", rev); err != nil {
		return "", err
	}
	_, err = c.runEnv(ctx, []string{"GIT_INDEX_FILE=" + index}, "git", "checkout-index", "--all", "--force", "--ignore-skip-worktree-bits", "--prefix="+filepath.ToSlash(dest)+"/")
	return rev, err
}

var fossilRev = regexp.MustCompile(`(?m)^checkout:\s+([0-9a-f]+)`)

// fossil writes a tarball with one top folder and nothing else.
func (c *Checkout) fossil(ctx context.Context, dest string) (string, error) {
	info, err := c.run(ctx, "fossil", "info")
	if err != nil {
		return "", err
	}
	m := fossilRev.FindStringSubmatch(info)
	if m == nil {
		return "", fmt.Errorf("fossil info names no checkout")
	}
	tarball := dest + ".tar.gz"
	defer os.Remove(tarball)
	if _, err := c.run(ctx, "fossil", "tarball", "--name", "export", m[1], tarball); err != nil {
		return "", err
	}
	_, err = c.run(ctx, "tar", "-xzf", tarball, "-C", dest, "--strip-components", "1")
	return m[1], err
}

// Dirty reports whether files differ from the revision Export writes.
func (c *Checkout) Dirty(ctx context.Context) (bool, error) {
	var args []string
	switch c.System {
	case "git":
		args = []string{"status", "--porcelain"}
	case "hg", "sl", "svn", "bzr":
		args = []string{"status"}
	case "fossil":
		args = []string{"changes", "--differ"}
	default:
		return false, fmt.Errorf("local-ci cannot read the state of a %s checkout", c.System)
	}
	out, err := c.run(ctx, c.System, args...)
	return out != "", err
}

func (c *Checkout) run(ctx context.Context, bin string, args ...string) (string, error) {
	return c.runEnv(ctx, nil, bin, args...)
}

// runEnv runs bin in the checkout, without a shell.
func (c *Checkout) runEnv(ctx context.Context, env []string, bin string, args ...string) (string, error) {
	if _, err := exec.LookPath(bin); err != nil {
		return "", fmt.Errorf("%s is not installed", bin)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = c.Root
	// In a hook git names its own repository in these, which need not be this one.
	inherited := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY"}, name)
	})
	cmd.Env = append(append(inherited, "HGPLAIN=1", "GIT_NO_REPLACE_OBJECTS=1"), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", bin, args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}
