package fleet

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
)

// followPoll is how often a file that is followed is looked at.
const followPoll = 300 * time.Millisecond

// plain takes control characters out of what is written through it.
type plain struct{ w io.Writer }

func (p plain) Write(b []byte) (int, error) {
	_, err := io.WriteString(p.w, report.Plain(string(b)))
	return len(b), err
}

// FollowLog writes what a runner printed and prints, until it ends or ctx does.
func FollowLog(ctx context.Context, bin, name string, to io.Writer) error {
	if !runnerRe.MatchString(name) {
		return exitcode.New(exitcode.Usage, "%q is not a runner of probaci's", name)
	}
	out := (&secrets.Masker{}).NewWriter(plain{to})
	defer func() { _ = out.Flush() }()
	raw, err := vmPath(name, "raw")
	if err != nil {
		return err
	}
	if f, err := os.Open(raw); err == nil {
		defer f.Close()
		lock, _ := vmPath(name, "lock")
		for {
			alive := locked(lock) // asked first, so that its last words are read
			if _, err := io.Copy(out, f); err != nil || !alive || ctx.Err() != nil {
				return err
			}
			pause(ctx, followPoll)
		}
	}
	if text, err := Log(ctx, "", name); err == nil { // it has ended
		_, err = io.WriteString(to, text)
		return err
	}
	if bin == "" {
		return exitcode.New(exitcode.Usage, "there is no log of %s", name)
	}
	cmd := exec.CommandContext(ctx, bin, "logs", "--follow", "--tail", logLimit, name)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		return exitcode.New(exitcode.Usage, "there is no log of %s", name)
	}
	return nil
}

// FollowEvents tells the last n events and each that follows, until ctx ends.
func FollowEvents(ctx context.Context, n int, tell func(Event)) error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "events.jsonl")
	f, err := os.Open(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return exitcode.New(exitcode.Environment, "%v", err)
	}
	defer func() { _ = f.Close() }()
	before, err := readEvents(path + ".old")
	if err != nil {
		return err
	}
	begun := false
	take := func(e Event) {
		if begun {
			tell(e)
		} else {
			before = append(before, e)
		}
	}
	for lines, part := bufio.NewReader(f), []byte(nil); ; pause(ctx, followPoll) {
		// Asked before reading: a file that was replaced gets no more lines.
		now, gone := os.Stat(path)
		for f != nil {
			line, end := lines.ReadBytes('\n')
			if part = append(part, line...); end != nil {
				break
			}
			var e Event
			if json.Unmarshal(part, &e) == nil {
				take(e)
			}
			part = nil
		}
		if !begun {
			for _, e := range before[max(0, len(before)-n):] {
				tell(e)
			}
			begun, before = true, nil
		}
		if ctx.Err() != nil {
			return nil
		}
		if gone != nil {
			continue
		}
		if f != nil {
			if mine, err := f.Stat(); err != nil || os.SameFile(mine, now) {
				continue
			}
			_ = f.Close()
		}
		if f, err = os.Open(path); err != nil {
			return exitcode.New(exitcode.Environment, "%v", err)
		}
		lines, part = bufio.NewReader(f), nil
	}
}

// Shown is all that is known of one runner.
type Shown struct {
	Name    string  `json:"name"`
	Stage   string  `json:"stage"` // as in Seen, or ended
	Pool    string  `json:"pool"`
	Backend string  `json:"backend,omitempty"`
	Place   string  `json:"place,omitempty"`
	Job     string  `json:"job,omitempty"`
	Result  string  `json:"result,omitempty"`
	Started string  `json:"started,omitempty"`
	Ended   string  `json:"ended,omitempty"`
	Events  []Event `json:"events"`
}

// Show gathers what the last look, the events and the log say of one runner.
func Show(ctx context.Context, bin, name string) (Shown, error) {
	part := runnerRe.FindStringSubmatch(name)
	if part == nil {
		return Shown{}, exitcode.New(exitcode.Usage, "%q is not a runner of probaci's", name)
	}
	r := Shown{Name: name, Pool: part[1], Stage: "ended", Events: []Event{}}
	setup, err := Load()
	if err != nil {
		return r, err
	}
	if p, ok := setup.Pool(r.Pool); ok {
		c, _ := setup.Connection(p.On)
		r.Backend, r.Place = p.Backend, c.Place()
	}
	all, err := Events(1 << 30)
	if err != nil {
		return r, err
	}
	for _, e := range all {
		if e.Runner != name {
			continue
		}
		switch r.Events = append(r.Events, e); e.Kind {
		case "started":
			r.Started = e.Time
		case "ended":
			r.Ended = e.Time
		}
	}
	last, err := Last()
	if err != nil {
		return r, err
	}
	seen := false
	for _, one := range last.Runners {
		if one.Name == name {
			seen = true
			if r.Ended != "" {
				continue // since that look
			}
			r.Stage, r.Started = one.Stage, one.Started
			if !last.Running() {
				r.Stage = "unknown" // nobody looks after it now
			}
		}
	}
	if !seen && r.Ended == "" && last.Running() && last.Only != "" && last.Only != r.Pool {
		r.Stage = "unknown" // that probaci runners up looks after another pool only
	}
	log, err := Log(ctx, bin, name)
	if err != nil && !seen && len(r.Events) == 0 {
		return r, exitcode.New(exitcode.Usage, "nothing is known of %s", name)
	}
	r.Job, r.Result = JobIn(log)
	return r, nil
}

var (
	jobRe    = regexp.MustCompile(`(?m)Running job: (.+?)\s*$`)
	resultRe = regexp.MustCompile(`(?m)Job .+ completed with result: (\w+)`)

	// GitLab's runner prints these; what the job itself prints goes to GitLab only.
	gitLabJobRe = regexp.MustCompile(`(?m)^Checking for jobs\.\.\. *received .*?\bjob_name=(.+?) job_url=`)
	giteaJobRe  = regexp.MustCompile(`(?m) msg="task started" .*?\bjob=("(?:[^"\\]|\\.)*"|\S+) job_id=`)
	// Buildkite's agent says only where the job is, not how it ended.
	buildkiteJobRe = regexp.MustCompile(`(?m)Starting job at https://\S+?/([^/\s]+/[^/\s]+)/builds/(\d+)`)
	gitLabResultRe = regexp.MustCompile(`(?m)^(?:WARNING: |ERROR: )?Job (succeeded|failed)\b`)
)

// woodpeckerJob reads a line of the log of Woodpecker's agent. What a step prints goes to
// the server only. A step that fails is no error of the workflow there, so its own line counts.
func woodpeckerJob(log string) (job, result string) {
	failed := false
	for line := range strings.Lines(log) {
		var l struct {
			Message  string `json:"message"`
			Repo     string `json:"repo"`
			Pipeline string `json:"pipeline"`
			Error    string `json:"error"`
			Canceled bool   `json:"canceled"`
			ExitCode int    `json:"exit_code"`
			Exited   bool   `json:"exited"`
		}
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &l) != nil {
			continue
		}
		switch l.Message {
		case "received execution":
			job = l.Repo + " #" + l.Pipeline
		case "update step status":
			failed = failed || l.Exited && (l.ExitCode != 0 || l.Error != "")
		case "workflow finished":
			switch result = "Succeeded"; {
			case l.Canceled:
				result = "Canceled"
			case failed || l.Error != "":
				result = "Failed"
			}
		}
	}
	return job, result
}

// JobIn finds in the log of a runner which job it had and how that ended.
func JobIn(log string) (job, result string) {
	if m := jobRe.FindStringSubmatch(log); m != nil {
		job = m[1]
	}
	if m := resultRe.FindStringSubmatch(log); m != nil {
		result = m[1]
	}
	if m := gitLabJobRe.FindStringSubmatch(log); job == "" && m != nil {
		job = m[1]
		if m := gitLabResultRe.FindStringSubmatch(log); m != nil {
			result = strings.ToUpper(m[1][:1]) + m[1][1:] // as GitHub's runner writes it
		}
	}
	if m := giteaJobRe.FindStringSubmatch(log); job == "" && m != nil { // how it ended is at Gitea only
		if job = m[1]; job[0] == '"' {
			job, _ = strconv.Unquote(job)
		}
	}
	if m := buildkiteJobRe.FindStringSubmatch(log); job == "" && m != nil {
		job = m[1] + " #" + m[2]
	}
	if job == "" {
		return woodpeckerJob(log)
	}
	return job, result
}
