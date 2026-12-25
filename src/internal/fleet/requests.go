package fleet

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/store"
)

// What a person asks of a running supervisor, apart from the pools, is a file it looks
// for: ask-RUNNER ends that runner, and ask-down everything. A file outlives a supervisor
// that is killed, so the next one does what was asked.
const (
	askPrefix = "ask-"
	askDown   = askPrefix + "down"
	whenIdle  = "when idle" // after its job, if it has one
	atOnce    = "at once"   // with its job
)

// AskEnd asks probaci runners up to end one runner: with its job when now is set, else
// once it has none.
func AskEnd(name string, now bool) error {
	if !runnerRe.MatchString(name) {
		return exitcode.New(exitcode.Usage, "%q is not a runner of probaci's", name)
	}
	if now {
		return ask(askPrefix+name, atOnce)
	}
	return ask(askPrefix+name, whenIdle)
}

// AskDown asks probaci runners up to finish its jobs and end.
func AskDown() error { return ask(askDown, whenIdle) }

func ask(file, what string) error {
	dir, err := Dir()
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err == nil {
		err = store.WriteFileAtomic(filepath.Join(dir, file), []byte(what))
	}
	if err != nil {
		return exitcode.New(exitcode.Environment, "%v", err)
	}
	return nil
}

// asked is what is wanted of each runner.
func asked() map[string]string {
	out := map[string]string{}
	dir, err := Dir()
	if err != nil {
		return out
	}
	files, _ := filepath.Glob(filepath.Join(dir, askPrefix+prefix+"*"))
	for _, f := range files {
		if raw, err := os.ReadFile(f); err == nil {
			out[strings.TrimPrefix(filepath.Base(f), askPrefix)] = string(raw)
		}
	}
	return out
}

func answered(file string) {
	if dir, err := Dir(); err == nil {
		_ = os.Remove(filepath.Join(dir, file))
	}
}

// untilDown ends once someone asked for that.
func untilDown(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := context.WithCancel(ctx)
	dir, err := Dir()
	if err != nil {
		return ctx, stop
	}
	go func() {
		for ; ctx.Err() == nil; pause(ctx, time.Second) {
			if _, err := os.Stat(filepath.Join(dir, askDown)); err == nil {
				stop()
			}
		}
	}()
	return ctx, stop
}

// End ends one runner while no supervisor runs, as AskEnd does while one does. It
// reports whether the runner is still there, because it has a job.
func (s *Supervisor) End(ctx context.Context, name string, now bool) (left bool, err error) {
	if !runnerRe.MatchString(name) {
		return false, exitcode.New(exitcode.Usage, "%q is not a runner of probaci's", name)
	}
	lock, err := s.open(ctx)
	if err != nil {
		return false, err
	}
	defer lock.Release()
	setup, err := Load()
	if err != nil {
		return false, err
	}
	all, off, err := s.machines(ctx, setup)
	if err != nil {
		return false, err
	}
	there := false
	for _, m := range all {
		there = there || m.name == name
	}
	if !there {
		if off != nil {
			return false, off
		}
		return false, exitcode.New(exitcode.Usage, "%s is not running here; probaci runners list shows what is registered", name)
	}
	s.sole, s.wanted = name, whenIdle
	if now {
		s.wanted = atOnce
	}
	alive, err := s.step(ctx, false)
	for look := 1; err == nil && !s.Dry && len(alive) > 0 && look <= missingIdle; look++ {
		alive, err = s.step(ctx, false) // what one look stopped is removed by the next
	}
	if err == nil && s.unseen != nil {
		err = exitcode.New(exitcode.Environment, "%s was not looked after: %v", name, s.unseen)
	}
	return len(alive) > 0, err
}
