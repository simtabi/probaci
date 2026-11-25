// Package hooks installs git hooks that run local-ci: plain hooks by default, or
// a lefthook.yml when the project already uses lefthook.
package hooks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/simtabi/local-ci/src/internal/gitx"
)

// Marker identifies a hook file local-ci wrote.
const Marker = "# local-ci:managed"

// Scripts are the plain git hooks. A previous hook is kept as <name>.pre-local-ci
// and still runs first, so installing never removes someone else's hook.
var Scripts = map[string]string{
	"pre-commit": "#!/bin/sh\n" + Marker + "\n" +
		"prev=\"$(dirname \"$0\")/pre-commit.pre-local-ci\"\n" +
		"[ -x \"$prev\" ] && { \"$prev\" \"$@\" || exit $?; }\n" +
		"exec local-ci run --tier pre-commit --staged\n",
	"pre-push": "#!/bin/sh\n" + Marker + "\n" +
		"prev=\"$(dirname \"$0\")/pre-push.pre-local-ci\"\n" +
		"[ -x \"$prev\" ] && { \"$prev\" \"$@\" || exit $?; }\n" +
		"# A failing pre-push run blocks the push. `git push --no-verify` skips this,\n" +
		"# and the missing local-ci/pre-push commit status then shows the bypass.\n" +
		"local-ci run --tier pre-push || exit 1\n" +
		"local-ci status post --if-configured || true\n",
}

// Lefthook is the lefthook.yml written when lefthook is the chosen manager.
const Lefthook = `# local-ci:managed
pre-commit:
  jobs:
    - name: local-ci
      run: local-ci run --tier pre-commit --staged
pre-push:
  jobs:
    - name: local-ci
      run: local-ci run --tier pre-push
`

// Result describes what changed.
type Result struct {
	Manager string   `json:"manager"`
	Written []string `json:"written"`
	Kept    []string `json:"kept,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// Install writes hooks. manager is "git", "lefthook" or "auto".
func Install(root, manager string) (*Result, error) {
	if !gitx.IsRepo(root) {
		return nil, errors.New("not a git repository")
	}
	if manager == "auto" {
		manager = "git"
		if _, err := os.Stat(filepath.Join(root, "lefthook.yml")); err == nil {
			manager = "lefthook"
		}
	}
	res := &Result{Manager: manager}
	if manager == "lefthook" {
		p := filepath.Join(root, "lefthook.yml")
		if b, err := os.ReadFile(p); err == nil && !strings.Contains(string(b), Marker) {
			if strings.Contains(string(b), "local-ci run") {
				res.Kept = append(res.Kept, p)
				return res, nil
			}
			return nil, fmt.Errorf("lefthook.yml exists without local-ci; add these jobs to it by hand:\n%s", Lefthook)
		}
		if err := os.WriteFile(p, []byte(Lefthook), 0o644); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, p)
		if _, err := exec.LookPath("lefthook"); err != nil {
			res.Notes = append(res.Notes, "lefthook is not on PATH; install it, then run `lefthook install`")
		} else if out, err := lefthookInstall(root); err != nil {
			res.Notes = append(res.Notes, "lefthook install: "+strings.TrimSpace(string(out)))
		}
		return res, nil
	}
	dir := gitx.HooksPath(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for name, body := range Scripts {
		p := filepath.Join(dir, name)
		if b, err := os.ReadFile(p); err == nil && !strings.Contains(string(b), Marker) {
			if err := os.Rename(p, p+".pre-local-ci"); err != nil {
				return nil, err
			}
			res.Kept = append(res.Kept, p+".pre-local-ci")
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, p)
	}
	return res, nil
}

// Uninstall removes only hooks local-ci wrote, restoring any hook it moved aside.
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
		if _, err := os.Stat(p + ".pre-local-ci"); err == nil {
			if err := os.Rename(p+".pre-local-ci", p); err != nil {
				return nil, err
			}
			res.Kept = append(res.Kept, p+" (restored)")
		}
	}
	lf := filepath.Join(root, "lefthook.yml")
	if b, err := os.ReadFile(lf); err == nil && strings.HasPrefix(string(b), Marker) {
		if err := os.Remove(lf); err != nil {
			return nil, err
		}
		res.Written = append(res.Written, lf+" (removed)")
		res.Notes = append(res.Notes, "run `lefthook uninstall` to remove lefthook's own hook shims")
	}
	return res, nil
}

// lefthookInstall runs `lefthook install`, bounded so a hung lefthook cannot
// hang local-ci.
func lefthookInstall(root string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, "lefthook", "-C", root, "install").CombinedOutput()
}
