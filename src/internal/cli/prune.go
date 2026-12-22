package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/store"
)

// runtimeCLI runs one container runtime command and returns what it printed.
type runtimeCLI func(ctx context.Context, args ...string) (string, error)

func runtimeCommand(bin string) runtimeCLI {
	return func(ctx context.Context, args ...string) (string, error) {
		var stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("%s %s: %w %s", bin, args[0], err, strings.TrimSpace(stderr.String()))
		}
		return string(out), nil
	}
}

// pruneContainers removes the containers and networks that this user's ended runs
// left behind. A runtime can be shared, so whatever another user or a run still
// going started stays.
func pruneContainers(ctx context.Context, run runtimeCLI, dry bool) (removed int, notes []string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for _, kind := range []struct {
		what             string
		list, show, drop []string
	}{
		{"container", []string{"ps", "-aq"}, []string{"inspect", "--format", `{{.Id}} {{index .Config.Labels "local-ci.pid"}}`}, []string{"rm", "-f", "-v"}},
		{"network", []string{"network", "ls", "-q"}, []string{"network", "inspect", "--format", `{{.Name}} {{index .Labels "local-ci.pid"}}`}, []string{"network", "rm"}},
	} {
		all, err := run(ctx, append(kind.list, "--filter", "label=local-ci.run")...)
		if err != nil {
			return removed, append(notes, err.Error())
		}
		out, err := run(ctx, append(kind.list, "--filter", "label=local-ci.owner="+runner.Owner())...)
		if err != nil {
			return removed, append(notes, err.Error())
		}
		mine := strings.Fields(out)
		if others := len(strings.Fields(all)) - len(mine); others > 0 {
			notes = append(notes, fmt.Sprintf("left %d %s(s) that another user or an earlier version of local-ci started", others, kind.what))
		}
		if len(mine) == 0 {
			continue
		}
		shown, err := run(ctx, append(kind.show, mine...)...)
		if err != nil {
			return removed, append(notes, err.Error())
		}
		var ended []string
		live := 0
		for _, l := range strings.Split(strings.TrimSpace(shown), "\n") {
			id, label, _ := strings.Cut(strings.TrimSpace(l), " ")
			pid, err := strconv.Atoi(label)
			switch {
			case id == "":
			case err != nil || store.Alive(pid):
				live++
			default:
				ended = append(ended, id)
			}
		}
		if live > 0 {
			notes = append(notes, fmt.Sprintf("left %d %s(s) of runs still going", live, kind.what))
		}
		if len(ended) == 0 {
			continue
		}
		if !dry {
			if _, err := run(ctx, append(kind.drop, ended...)...); err != nil {
				return removed, append(notes, err.Error())
			}
		}
		if kind.what == "container" {
			removed = len(ended)
		}
	}
	return removed, notes
}

// pruneCaches removes the dependency caches under root and returns their size. The
// folder may be one the user chose, so only local-ci's own subfolder of it goes.
func pruneCaches(root string, dry bool) (freed int64, notes []string) {
	base := filepath.Join(root, runner.ProjectCaches)
	entries, err := os.ReadDir(base)
	if err != nil {
		return 0, nil // no caches yet
	}
	for _, e := range entries {
		dir := filepath.Join(base, e.Name())
		lock, err := store.AcquireFile(context.Background(), filepath.Join(dir, ".lock"), 0)
		if err != nil {
			notes = append(notes, "left "+dir+": "+err.Error())
			continue
		}
		freed += dirSize(dir)
		if !dry {
			err = removeContents(dir)
		}
		lock.Release()
		if err != nil {
			notes = append(notes, err.Error())
		}
	}
	return freed, notes
}

// removeContents empties dir but keeps the lock file, which a waiting run may have
// open. Go's module cache is read-only, so folders are made writable first.
func removeContents(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o755) //nolint:gosec // a cache folder about to be deleted
		}
		return nil
	})
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == ".lock" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
