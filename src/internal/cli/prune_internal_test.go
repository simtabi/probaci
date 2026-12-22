package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/store"
)

func TestCleanLeavesOtherPeoplesAndRunningContainers(t *testing.T) {
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	gone, here := strconv.Itoa(ended.Process.Pid), strconv.Itoa(os.Getpid())
	var calls []string
	run := func(_ context.Context, args ...string) (string, error) {
		line := strings.Join(args, " ")
		calls = append(calls, line)
		mine := strings.Contains(line, "label=local-ci.owner="+runner.Owner())
		switch {
		case args[0] == "ps" && mine:
			return "c1\nc2\n", nil
		case args[0] == "ps":
			return "c1\nc2\ntheirs\n", nil
		case args[0] == "inspect":
			return "c1 " + gone + "\nc2 " + here + "\n", nil
		case strings.HasPrefix(line, "network ls"):
			return "n1\nn2\n", nil
		case strings.HasPrefix(line, "network inspect"):
			return "n1 " + gone + "\nn2 " + here + "\n", nil
		}
		return "", nil
	}
	n, _ := pruneContainers(context.Background(), run, true)
	if n != 1 || slices.ContainsFunc(calls, func(c string) bool { return strings.Contains(c, "rm ") }) {
		t.Errorf("dry run: %d, %q", n, calls)
	}
	n, notes := pruneContainers(context.Background(), run, false)
	if n != 1 || !slices.Contains(calls, "rm -f -v c1") || !slices.Contains(calls, "network rm n1") {
		t.Errorf("%d, %q", n, calls)
	}
	if all := strings.Join(notes, "\n"); !strings.Contains(all, "left 1 container(s) that another user") || !strings.Contains(all, "left 1 network(s) of runs still going") {
		t.Errorf("notes: %s", all)
	}
}

func TestCleanCachesRemovesOnlyItsOwnFolders(t *testing.T) {
	root := t.TempDir()
	write := func(parts ...string) string {
		p := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	other := write("projects", "thesis.txt")
	idle, busy := write(runner.ProjectCaches, "a", "gomod", "m"), write(runner.ProjectCaches, "b", "npm", "m")
	if err := os.Chmod(filepath.Dir(idle), 0o500); err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireFile(context.Background(), filepath.Join(root, runner.ProjectCaches, "b", ".lock"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if freed, _ := pruneCaches(root, true); freed == 0 || !exists(idle) {
		t.Errorf("a dry run frees %d and removes nothing", freed)
	}
	_, notes := pruneCaches(root, false)
	if exists(idle) || !exists(busy) || !exists(other) || len(notes) != 1 {
		t.Errorf("idle %v busy %v other %v notes %q", exists(idle), exists(busy), exists(other), notes)
	}
}
