package probaci

import (
	"context"
	"time"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/fleet"
)

type (
	// Pool is a group of runners, as `probaci runners pool add` made it.
	Pool = fleet.Pool
	// RunnerEvent is one thing that happened to the runners, or to what looks after them.
	RunnerEvent = fleet.Event
)

// RunnerOptions choose which runners are served and how that ends.
type RunnerOptions struct {
	Pool string // only this pool; every one when empty
	Once bool   // start one runner, wait until it has done a job, and end
	// Wait is how long running jobs may go on once the context has ended; 0 is until they
	// are done. What still runs then is found by the next ServeRunners or `runners up`.
	Wait time.Duration
	// Events, when set, is called for each event, from the goroutine that serves.
	Events func(RunnerEvent)
}

// Pools lists the pools of this person on this computer.
func Pools() ([]Pool, error) {
	if err := machine(); err != nil {
		return nil, err
	}
	setup, err := fleet.Load()
	if err != nil {
		return nil, err
	}
	return setup.Pools, nil
}

// ServeRunners starts a runner for each job that waits for a pool, as `probaci runners up`
// does, until ctx ends. Then idle runners go at once and running jobs are waited for. Only
// one can serve at a time, that command included.
func ServeRunners(ctx context.Context, o RunnerOptions) error {
	if err := machine(); err != nil {
		return err
	}
	s, err := app.Supervisor(o.Events)
	if err != nil {
		return err
	}
	s.Only, s.Once = o.Pool, o.Once
	return s.Up(ctx, o.hurry)
}

// hurry ends when running jobs have had their time.
func (o RunnerOptions) hurry() (context.Context, context.CancelFunc) {
	if o.Wait == 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), o.Wait)
}
