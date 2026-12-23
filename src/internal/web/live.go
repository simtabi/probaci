package web

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
)

// maxLines is how much output the live page keeps. The job logs have it all.
const maxLines = 5000

var errBusy = errors.New("a run is already in progress")

type liveLine struct {
	Seq  int       `json:"seq"`
	Time time.Time `json:"time"`
	Job  string    `json:"job"`
	Text string    `json:"text"`
}

type liveJob struct {
	Job    string `json:"job"`
	Status string `json:"status"` // pending, running, or a report status
	Reason string `json:"reason,omitempty"`

	started time.Time
	took    time.Duration
}

// Elapsed is how long the job ran, or has been running, in milliseconds.
func (j liveJob) Elapsed() int64 {
	if j.Status == "running" {
		return time.Since(j.started).Milliseconds()
	}
	return j.took.Milliseconds()
}

// liveRun is the run this server started last. The run itself is in the project's
// own store; this only holds what the page shows while it goes on.
type liveRun struct {
	Project  string
	Input    app.RunInput
	RunID    string // "" when it ended before a record was written
	Started  time.Time
	Finished time.Time
	Jobs     []liveJob
	Lines    []liveLine
	Dropped  int
	Err      string
}

func (r liveRun) Running() bool { return r.Finished.IsZero() }

type live struct {
	mu      sync.Mutex
	run     *liveRun
	cancel  context.CancelFunc
	changed chan struct{} // closed and replaced at every change
	wg      sync.WaitGroup
}

// start begins a run, unless one is going on.
func (l *live) start(ctx context.Context, project string, in app.RunInput) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.run != nil && l.run.Running() {
		return errBusy
	}
	ctx, l.cancel = context.WithCancel(ctx)
	run := &liveRun{Project: project, Input: in, Started: time.Now()}
	l.run = run
	l.notify()
	l.wg.Go(func() {
		rep, _, err := app.Run(ctx, in, func(ev runner.Event) { l.observe(run, ev) })
		l.mu.Lock()
		defer l.mu.Unlock()
		run.Finished = time.Now()
		if err != nil {
			run.Err = report.Plain(err.Error())
		}
		if rep == nil {
			run.RunID = "" // there is no record to open
		}
		l.cancel()
		l.notify()
	})
	return nil
}

func (l *live) observe(run *liveRun, ev runner.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	job := &liveJob{}
	if i := slices.IndexFunc(run.Jobs, func(j liveJob) bool { return j.Job == ev.Job }); i >= 0 {
		job = &run.Jobs[i]
	}
	switch ev.Type {
	case runner.EventPlan:
		run.RunID = ev.RunID
		for _, name := range ev.Jobs {
			run.Jobs = append(run.Jobs, liveJob{Job: name, Status: "pending"})
		}
	case runner.EventStart:
		job.Status, job.started = "running", ev.Time
	case runner.EventLine:
		seq := run.Dropped + len(run.Lines) + 1
		if len(run.Lines) == maxLines { // keep the end, where the failure is
			run.Lines = slices.Delete(run.Lines, 0, maxLines/10)
			run.Dropped += maxLines / 10
		}
		run.Lines = append(run.Lines, liveLine{Seq: seq, Time: ev.Time, Job: ev.Job, Text: ev.Text})
	case runner.EventFinish:
		job.Status, job.Reason = ev.Status, ev.Reason
		if !job.started.IsZero() { // one whose needs did not pass never starts
			job.took = ev.Time.Sub(job.started)
		}
	}
	l.notify()
}

// notify wakes every page that follows the run. Callers hold the lock.
func (l *live) notify() {
	if l.changed != nil {
		close(l.changed)
	}
	l.changed = make(chan struct{})
}

// get returns a copy of the run with the lines after seq, and a channel that
// closes at the next change. It is false when nothing was started yet.
func (l *live) get(after int) (liveRun, <-chan struct{}, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.run == nil {
		return liveRun{}, nil, false
	}
	c := *l.run
	c.Jobs = slices.Clone(c.Jobs)
	skip := min(max(after-c.Dropped, 0), len(c.Lines))
	c.Lines = slices.Clone(c.Lines[skip:])
	return c, l.changed, true
}

func (l *live) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cancel != nil {
		l.cancel()
	}
}
