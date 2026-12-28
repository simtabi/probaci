// Package notify tells other programs and servers what happens in a run.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/version"
)

// The names of the events.
const (
	Started  = "run.started"
	JobEnded = "job.finished"
	Ended    = "run.finished"
	Test     = "test"
)

// Job is one job's result.
type Job struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
}

// Event is what a webhook receives. It names no person, no path on this machine, and
// nothing a job printed, unless the hook asks for details.
type Event struct {
	Version    int              `json:"version"`
	Event      string           `json:"event"`
	Delivery   string           `json:"delivery"` // the same when it is sent again
	Time       time.Time        `json:"time"`
	RunID      string           `json:"run_id"`
	Project    string           `json:"project"`
	Commit     string           `json:"commit,omitempty"`
	Branch     string           `json:"branch,omitempty"`
	Tier       string           `json:"tier"`
	Partial    bool             `json:"partial"` // it does not stand for the whole tier
	Dirty      bool             `json:"dirty"`   // it tested files that are in no commit
	Status     string           `json:"status,omitempty"`
	ExitCode   int              `json:"exit_code"`
	ExitName   string           `json:"exit_name,omitempty"`
	DurationMS int64            `json:"duration_ms,omitempty"`
	Tests      int              `json:"tests,omitempty"`
	Job        *Job             `json:"job,omitempty"`
	Jobs       []Job            `json:"jobs,omitempty"`
	Failures   []report.Failure `json:"failures,omitempty"`
}

// mostFailures is how many failures one message names.
const mostFailures = 20

// New makes the event of a run for one hook.
func New(name string, h config.Hook, r *report.Record, job *report.JobResult) Event {
	ev := Event{Version: 1, Event: name, Delivery: r.ID + "/" + h.Name, Time: time.Now().UTC(), RunID: r.ID, Project: r.Project,
		Commit: r.Commit, Branch: r.Branch, Tier: r.Tier, Partial: r.Selection.Partial, Dirty: r.Dirty}
	short := func(j report.JobResult) Job { return Job{j.Name, j.Kind, j.Status, j.DurationMS} }
	jobs := r.Jobs
	switch {
	case job != nil:
		one := short(*job)
		ev.Job, ev.Status, ev.Delivery = &one, job.Status, ev.Delivery+"/"+job.Name
		jobs = []report.JobResult{*job}
	case name == Ended:
		ev.Status, ev.ExitCode, ev.ExitName, ev.DurationMS, ev.Tests = r.Status, r.ExitCode, r.ExitName, r.DurationMS, r.TestCount
		for _, j := range r.Jobs {
			ev.Jobs = append(ev.Jobs, short(j))
		}
	}
	if h.Details {
		for _, j := range jobs {
			for _, f := range j.Failures {
				if len(ev.Failures) < mostFailures {
					ev.Failures = append(ev.Failures, report.Failure{Job: f.Job, Check: f.Check, File: f.File, Line: f.Line, Rule: f.Rule, Test: f.Test, Message: f.Message})
				}
			}
		}
	}
	return ev
}

// Text is the event for people, in Markdown.
func (ev Event) Text() string {
	var b strings.Builder
	switch {
	case ev.Event == Test:
		fmt.Fprintf(&b, "probaci: this is a test of a hook of %s", ev.Project)
	case ev.Event == Started:
		fmt.Fprintf(&b, "%s: the %s tier has started", ev.Project, ev.Tier)
	case ev.Job != nil:
		fmt.Fprintf(&b, "%s: job %s: %s", ev.Project, ev.Job.Name, ev.Job.Status)
	default:
		fmt.Fprintf(&b, "%s: the %s tier: %s, %d tests, %s", ev.Project, ev.Tier, strings.ReplaceAll(ev.ExitName, "_", " "), ev.Tests, (time.Duration(ev.DurationMS) * time.Millisecond).Round(time.Second))
	}
	if ev.Commit != "" {
		fmt.Fprintf(&b, " (%.7s", ev.Commit)
		if ev.Branch != "" {
			fmt.Fprintf(&b, " on %s", ev.Branch)
		}
		b.WriteString(")")
	}
	if ev.Partial {
		b.WriteString("\nOnly a part of the tier was run.")
	}
	if ev.Dirty {
		b.WriteString("\nWith changes that are in no commit.")
	}
	for _, j := range ev.Jobs {
		if j.Status != report.StatusPass && j.Status != report.StatusSkipped {
			fmt.Fprintf(&b, "\n- %s: %s", j.Name, j.Status)
		}
	}
	for _, f := range ev.Failures {
		fmt.Fprintf(&b, "\n- %s", f.Job)
		if f.File != "" {
			fmt.Fprintf(&b, " %s:%d", f.File, f.Line)
		}
		fmt.Fprintf(&b, " %s", oneLine(f.Message))
	}
	// A branch or a job can be called anything, so nothing in here may name people.
	return strings.NewReplacer("@", "@\u200b", "<", "‹", ">", "›").Replace(b.String())
}

// oneLine shortens a message, and keeps it from breaking the list.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(report.Plain(s)), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// Body is the message as the receiver of format reads it.
func (ev Event) Body(format string) ([]byte, error) {
	switch format {
	case "slack": // Mattermost and Rocket.Chat read it too
		return json.Marshal(map[string]string{"text": ev.Text()})
	case "discord":
		text := []rune(ev.Text())
		return json.Marshal(map[string]any{"content": string(text[:min(len(text), 1900)]), "allowed_mentions": map[string]any{"parse": []string{}}})
	}
	return json.Marshal(ev)
}

// Sign is the signature of a message: HMAC-SHA256 over the time, a dot and the body.
func Sign(key, at string, body []byte) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(at + "."))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

var (
	client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	pause  = 2 * time.Second // before the second try; shorter in tests
)

// Webhook sends the event to address, and once more when the server or the way there
// failed. Its errors do not repeat the address, which can be a secret itself.
func Webhook(ctx context.Context, address, format, key string, ev Event) error {
	if err := config.CheckWebhook(address); err != nil {
		return err
	}
	body, err := ev.Body(format)
	if err != nil {
		return err
	}
	for try := 1; ; try++ {
		again, err := post(ctx, address, key, ev, body)
		if err == nil || !again || try == 2 {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pause):
		}
	}
}

func post(ctx context.Context, address, key string, ev Event, body []byte) (again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return false, errors.New("the address cannot be used")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "probaci/"+version.Version)
	req.Header.Set("X-Probaci-Event", ev.Event)
	req.Header.Set("X-Probaci-Delivery", ev.Delivery)
	if key != "" {
		at := strconv.FormatInt(time.Now().Unix(), 10)
		req.Header.Set("X-Probaci-Timestamp", at)
		req.Header.Set("X-Probaci-Signature-256", Sign(key, at, body))
	}
	resp, err := client.Do(req)
	if err != nil {
		var with interface{ Unwrap() error }
		if errors.As(err, &with) && with.Unwrap() != nil { // url.Error names the address
			err = with.Unwrap()
		}
		return true, fmt.Errorf("the server cannot be reached: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests, fmt.Errorf("the server answered %d", resp.StatusCode)
	}
	return false, nil
}
