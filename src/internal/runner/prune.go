package runner

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/local-ci/src/internal/store"
)

// RuntimeCLI runs one container runtime command and returns what it printed.
type RuntimeCLI func(ctx context.Context, args ...string) (string, error)

// RuntimeCommand runs bin.
func RuntimeCommand(bin string) RuntimeCLI {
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

// PruneContainers removes the containers and networks that this user's ended runs
// left behind. A runtime can be shared, so whatever another user or a run still
// going started stays, unless all is set.
func PruneContainers(ctx context.Context, run RuntimeCLI, dry, all bool) (removed int, notes []string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for _, kind := range []struct {
		what             string
		list, show, drop []string
	}{
		{"container", []string{"ps", "-aq"}, []string{"inspect", "--format", `{{.Id}} {{index .Config.Labels "local-ci.pid"}}`}, []string{"rm", "-f", "-v"}},
		{"network", []string{"network", "ls", "-q"}, []string{"network", "inspect", "--format", `{{.Name}} {{index .Labels "local-ci.pid"}}`}, []string{"network", "rm"}},
	} {
		every, err := run(ctx, append(kind.list, "--filter", "label=local-ci.run")...)
		if err != nil {
			return removed, append(notes, err.Error())
		}
		out, err := run(ctx, append(kind.list, "--filter", "label=local-ci.owner="+Owner())...)
		if err != nil {
			return removed, append(notes, err.Error())
		}
		mine := strings.Fields(out)
		if all {
			mine = strings.Fields(every)
		}
		if others := len(strings.Fields(every)) - len(mine); others > 0 {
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
			case !all && (err != nil || store.Alive(pid)):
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
