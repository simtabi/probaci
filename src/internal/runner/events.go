package runner

import (
	"io"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/local-ci/src/internal/diag"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/secrets"
)

// Event types. A run sends one plan, then for each job a start, its output line by
// line, and a finish.
const (
	EventPlan   = "plan"
	EventStart  = "start"
	EventLine   = "line"
	EventFinish = "finish"
)

// Event is something that happened in a run. The JSON form is one line.
type Event struct {
	Type   string    `json:"event"`
	Time   time.Time `json:"time"`
	RunID  string    `json:"run_id"`
	Jobs   []string  `json:"jobs,omitempty"` // plan: the jobs that will run, in config order
	Job    string    `json:"job,omitempty"`
	Text   string    `json:"text,omitempty"`   // line: masked, without control characters
	Status string    `json:"status,omitempty"` // finish
	Reason string    `json:"reason,omitempty"` // finish
	// finish: what the job's command exited with, left out when 0, and how long it took.
	ExitCode   int   `json:"exit_code,omitempty"`
	DurationMS int64 `json:"duration_ms,omitempty"`
	Done       int   `json:"done,omitempty"`  // finish: how many jobs have finished
	Total      int   `json:"total,omitempty"` // plan, finish
	// plan: the files on disk are tested, and they are in no commit.
	Uncommitted bool `json:"uncommitted,omitempty"`
}

// In returns the event with the project's name before each job's, for a view that
// follows several projects at once.
func (ev Event) In(project string) Event {
	if ev.Job != "" {
		ev.Job = project + " · " + ev.Job
	}
	jobs := make([]string, len(ev.Jobs))
	for i, j := range ev.Jobs {
		jobs[i] = project + " · " + j
	}
	ev.Jobs = jobs
	return ev
}

// emitter hands events to one receiver, one at a time. A nil emitter, or one with
// no receiver, drops them.
type emitter struct {
	mu    sync.Mutex
	to    func(Event)
	runID string
	total int
	done  int
}

func (m *emitter) send(ev Event) {
	if m == nil || m.to == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sendLocked(ev)
}

func (m *emitter) sendLocked(ev Event) {
	ev.Time, ev.RunID = time.Now().UTC(), m.runID
	m.to(ev)
}

func (m *emitter) finish(r *report.JobResult, mask func(string) string) {
	diag.Log().Info("job", "name", r.Name, "status", r.Status, "reason", mask(report.Plain(r.Reason)), "ms", r.DurationMS)
	if m == nil || m.to == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.done++
	m.sendLocked(Event{Type: EventFinish, Job: r.Name, Status: r.Status, Reason: mask(report.Plain(r.Reason)), ExitCode: r.ExitCode, DurationMS: r.DurationMS, Done: m.done, Total: m.total})
}

// lines sends every complete line written to it as an event of job.
func (m *emitter) lines(job string, masker *secrets.Masker) *lineWriter {
	return &lineWriter{to: m, job: job, mask: masker}
}

// maxLine is where output without a line break is cut, as in the log.
const maxLine = 64 << 10

type lineWriter struct {
	to   *emitter
	job  string
	mask *secrets.Masker
	buf  string
}

func (w *lineWriter) Write(p []byte) (int, error) {
	if w.to == nil || w.to.to == nil {
		return len(p), nil
	}
	w.buf += string(p)
	for {
		line, rest, ok := strings.Cut(w.buf, "\n")
		if !ok {
			if len(w.buf) > maxLine {
				w.flush()
			}
			return len(p), nil
		}
		w.buf = rest
		w.line(line)
	}
}

func (w *lineWriter) flush() {
	if w.buf != "" {
		w.line(w.buf)
		w.buf = ""
	}
}

// line gets text that is masked already. An escape in the middle of a secret hides
// it from that pass, so where one was removed the text is masked again.
func (w *lineWriter) line(s string) {
	text := report.Plain(s)
	if text != s {
		text = w.mask.String(text)
	}
	w.to.send(Event{Type: EventLine, Job: w.job, Text: text})
}

// output is where a job's text goes: its log, and the receiver of events.
func (e *engine) output(log io.Writer, job string) (*secrets.Writer, func() error) {
	lw := e.events.lines(job, e.masker)
	mw := e.masker.NewWriter(io.MultiWriter(log, lw))
	return mw, func() error {
		err := mw.Flush()
		lw.flush()
		return err
	}
}
