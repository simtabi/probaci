package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/egress"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/notify"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/store"
)

// sendTime is how long the messages of one hook may take together.
const sendTime = 40 * time.Second

// hookJob is a hook's command as a job, so it gets the same sandbox and time limit.
func hookJob(h config.Hook) config.Job {
	return config.Job{Name: "hook:" + h.Name, Kind: "custom", Run: h.Run, Dir: h.Dir, Image: h.Image, Network: h.Network, Timeout: h.Timeout, Secrets: h.Secrets}
}

// before runs the commands of the hooks before the run, in order, in the copy of the
// project that every job starts from. The first that does not pass ends it.
func (e *engine) before(ctx context.Context) *report.JobResult {
	for _, h := range e.cfg.Hooks {
		if h.At != "before" || h.Run == "" {
			continue
		}
		j := hookJob(h)
		e.events.send(Event{Type: EventStart, Job: j.Name})
		e.workMu.Lock()
		r := e.hookCommand(ctx, h, e.shared(), notify.New(notify.Started, h, e.rec, nil))
		e.workMu.Unlock()
		e.hooked = append(e.hooked, *r)
		e.events.finish(r, e.masker.String)
		if r.Status != report.StatusPass {
			return r
		}
	}
	return nil
}

// hookCommand runs one hook's command in work. It gets the event as $PROBACI_OUT/event.json.
func (e *engine) hookCommand(ctx context.Context, h config.Hook, work string, ev notify.Event) *report.JobResult {
	j := hookJob(h)
	r := &report.JobResult{Name: j.Name, Kind: j.Kind, Dir: j.Dir, Runner: "-"}
	start := time.Now()
	fail := func(status, why string) *report.JobResult {
		why = e.masker.String(why)
		r.Status, r.Reason, r.DurationMS = status, why, time.Since(start).Milliseconds()
		r.Failures = []report.Failure{{Job: j.Name, Check: "hook", Message: why, Next: "read " + r.LogPath}}
		return r
	}
	if e.exec == nil {
		return fail(report.StatusError, e.execErr.Error())
	}
	r.Runner = e.exec.Name()
	if e.inContainer() {
		r.Image = e.image(j)
		if why := e.unsigned(ctx, e.cfg.Image(j)); why != "" && !e.cfg.Runner.Signer.Advice {
			return fail(report.StatusError, why)
		}
	}
	name := j.Name
	if ev.Job != nil {
		name += ":" + ev.Job.Name
	}
	logPath, out, err := e.jobDirs(name)
	if err != nil {
		return fail(report.StatusError, err.Error())
	}
	r.LogPath, r.OutDir = logPath, out
	if err := e.handOver(ev, out); err != nil {
		return fail(report.StatusError, err.Error())
	}
	env, secretEnv, err := e.jobEnv(j)
	if err != nil {
		return fail(report.StatusError, err.Error())
	}
	env["PROBACI_EVENT"], env["PROBACI_RUN_ID"], env["PROBACI_TIER"], env["PROBACI_STATUS"] = ev.Event, ev.RunID, ev.Tier, ev.Status
	if ev.Job != nil {
		env["PROBACI_JOB"] = ev.Job.Name
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fail(report.StatusError, err.Error())
	}
	defer f.Close()
	mw, flush := e.output(f, j.Name)
	spec := Spec{RunID: e.rec.ID, Job: name, Image: r.Image, PIDs: e.cfg.Runner.PIDs, Platform: e.cfg.JobPlatform(j), Work: work, Subdir: j.Dir, Out: out,
		Script: j.Run, Env: env, Secrets: secretEnv, Network: "none", CPUs: e.cfg.Runner.CPUs, Memory: e.cfg.Runner.Memory, Stdout: mw}
	e.started(&spec)
	if e.cfg.JobNetwork(j) == "registry" {
		spec.Network = "registry"
		proxy, err := e.installProxy()
		if err != nil && e.inContainer() {
			return fail(report.StatusError, "egress proxy: "+err.Error())
		}
		if proxy != nil {
			tok := token()
			e.tagJob(tok, j.Name)
			proxy.Register(tok, egress.Policy{Allow: e.cfg.Runner.Registry, Paid: e.cfg.AI.PaidHosts})
			spec.Proxy = e.proxyFor(tok, proxy.Addr())
		}
	}
	hctx, cancel := context.WithTimeout(ctx, e.cfg.JobTimeout(j))
	defer cancel()
	code, err := e.exec.Exec(hctx, spec)
	_ = flush()
	r.ExitCode, r.Attempts, r.DurationMS = code, 1, time.Since(start).Milliseconds()
	if merr := e.maskOutputs(out); merr != nil {
		_ = os.RemoveAll(out) // unmasked files must not stay
		return fail(report.StatusError, "mask the hook's output: "+merr.Error())
	}
	switch {
	case ctx.Err() != nil:
		return fail(report.StatusCancelled, "run cancelled or tier budget exhausted")
	case hctx.Err() != nil:
		return fail(report.StatusTimeout, "timed out after "+e.cfg.JobTimeout(j).String())
	case err != nil:
		return fail(report.StatusError, err.Error())
	case code != 0:
		return fail(report.StatusFail, fmt.Sprintf("exit %d: %s", code, lastLine(report.StripANSI(string(readTail(logPath, 64<<10))))))
	}
	r.Status = report.StatusPass
	return r
}

// handOver puts the event, and after a run its reports, where the command finds them.
func (e *engine) handOver(ev notify.Event, out string) error {
	b, err := json.MarshalIndent(ev, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "event.json"), b, 0o600); err != nil || ev.Event != notify.Ended {
		return err
	}
	for _, name := range []string{"report.json", "junit.xml", "results.sarif"} {
		b, err := os.ReadFile(filepath.Join(e.runDir, name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, name), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// wanted reports whether h wants to know of a result.
func wanted(h config.Hook, at, result string) bool {
	if h.At != at {
		return false
	}
	good := result == report.StatusPass || result == report.StatusFlaky || result == report.StatusSkipped
	return h.When == "" || h.When == "always" || (h.When == "pass") == good
}

// tell runs what is due at a moment of the run, all of it at once, and waits. Nothing it
// does changes the result: what went wrong is printed and kept in the run's folder.
func (e *engine) tell(ctx context.Context, at, event string, job *report.JobResult) {
	result := e.rec.Status
	if job != nil {
		result = job.Status
	}
	var wg sync.WaitGroup
	for _, h := range e.cfg.Hooks {
		if !wanted(h, at, result) || at == "before" && h.Run != "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ev := notify.New(event, h, e.rec, job)
			var err error
			if h.Run != "" {
				err = e.tellCommand(ctx, h, ev)
			} else {
				err = e.tellServer(ctx, h, ev)
			}
			e.told(h, ev, err)
		}()
	}
	wg.Wait()
}

func (e *engine) tellCommand(ctx context.Context, h config.Hook, ev notify.Event) error {
	work, drop, err := e.workspace(store.Slug("hook-" + ev.Delivery))
	if err != nil {
		return err
	}
	defer drop()
	if r := e.hookCommand(ctx, h, work, ev); r.Status != report.StatusPass {
		return errors.New(r.Reason + " (log: " + r.LogPath + ")")
	}
	return nil
}

// errUnreviewed keeps what a branch adds from sending the project's results elsewhere.
var errUnreviewed = errors.New("nothing was sent: this hook, or a secret it names, is not the same in the commit the branch started from; it works once the change is merged")

// tellServer sends an event outside. That is not a job's work, so a run that was cut off
// can still say so.
func (e *engine) tellServer(ctx context.Context, h config.Hook, ev notify.Event) error {
	if !guard.Reviewed(e.opt.Root, e.rec.BaseCommit, h, e.cfg.Secrets) {
		return errUnreviewed
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTime)
	defer cancel()
	for i := range ev.Failures {
		ev.Failures[i].Message = e.masker.String(ev.Failures[i].Message)
	}
	switch h.Report {
	case "status":
		return e.postStatus(ctx, h)
	case "comment":
		if e.rec.Commit == "" || e.rec.Dirty {
			return status.ErrNotForStatus
		}
		n, err := status.Comment(ctx, e.opt.Root, h.APIURL, e.rec.Commit, h.Name, ev.Text())
		if err == nil && n == 0 {
			err = errors.New("no open pull or merge request has this commit as its newest")
		}
		return err
	case "sange":
		return e.postSange(ctx, h)
	}
	vals, err := e.hookSecrets(h)
	if err != nil {
		return err
	}
	address := h.Webhook
	if name, ok := strings.CutPrefix(address, "secret:"); ok {
		address = strings.TrimSpace(vals[name])
	}
	return notify.Webhook(ctx, address, h.Format, vals[h.Sign], ev)
}

func (e *engine) hookSecrets(h config.Hook) (map[string]string, error) {
	vals, err := (&secrets.Resolver{Root: e.opt.Root, Defs: e.cfg.Secrets}).Resolve(h.SecretNames())
	if err != nil {
		return nil, err
	}
	for name, v := range vals {
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("secret %s is empty", name)
		}
		e.masker.Add(v)
	}
	return vals, nil
}

func (e *engine) postStatus(ctx context.Context, h config.Hook) error {
	p, err := status.Progress(e.opt.Root, e.rec, e.cfg.Remote.StatusContext, h.APIURL)
	if err != nil {
		return err
	}
	send, err := status.Sender(e.opt.Root, h.APIURL)
	if err != nil {
		return err
	}
	_, err = send(ctx, p.Repo, p.SHA, p.Payload)
	return err
}

// sangeRun is a CI run in the form that `sange deploy ci record` reads.
type sangeRun struct {
	ID         string `json:"id"`
	Project    string `json:"project"`
	Repo       string `json:"repo"`
	Host       string `json:"host"`
	Workflow   string `json:"workflow"`
	Ref        string `json:"ref,omitempty"`
	Commit     string `json:"commit"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}

// postSange gives sange the result. sange's promotions read it as a check of the commit,
// so the rules are those of a commit status.
func (e *engine) postSange(ctx context.Context, h config.Hook) error {
	if _, err := status.Progress(e.opt.Root, e.rec, e.cfg.Remote.StatusContext, h.APIURL); err != nil {
		return err
	}
	bin, err := LookPath("sange")
	if err != nil {
		return errors.New("sange is not on this machine's PATH")
	}
	host, repo, err := status.Host(e.opt.Root, h.APIURL)
	if err != nil {
		return err
	}
	r := sangeRun{ID: host + ":" + repo + ":" + e.rec.ID, Project: e.rec.Project, Repo: repo, Host: host, Workflow: e.cfg.Remote.StatusContext, Ref: e.rec.Branch,
		Commit: e.rec.Commit, Status: "completed", Conclusion: "success", StartedAt: e.rec.Started, FinishedAt: e.rec.Finished}
	if e.rec.ExitCode != 0 {
		r.Conclusion = "failure"
	}
	b, err := json.Marshal([]sangeRun{r})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, "deploy", "ci", "record", "-")
	cmd.Dir, cmd.Stdin = e.opt.Root, strings.NewReader(string(b))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sange: %w: %s", err, lastLine(report.Plain(string(out))))
	}
	return nil
}

// told notes what became of a hook, in the run's folder and for the person who runs it.
func (e *engine) told(h config.Hook, ev notify.Event, err error) {
	line := struct {
		Time  time.Time `json:"time"`
		Hook  string    `json:"hook"`
		Event string    `json:"event"`
		Job   string    `json:"job,omitempty"`
		Sent  bool      `json:"ok"`
		Error string    `json:"error,omitempty"`
	}{Time: time.Now().UTC(), Hook: h.Name, Event: ev.Event, Sent: err == nil}
	if ev.Job != nil {
		line.Job = ev.Job.Name
	}
	if err != nil {
		line.Error = e.masker.String(report.Plain(err.Error()))
	}
	diag.Log().Info("hook", "name", h.Name, "event", ev.Event, "error", line.Error)
	b, _ := json.Marshal(line)
	e.mu.Lock()
	defer e.mu.Unlock()
	if f, err := os.OpenFile(filepath.Join(e.runDir, "hooks.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
	}
	if err != nil && !e.hookSaid[h.Name+line.Error] {
		e.hookSaid[h.Name+line.Error] = true
		fmt.Fprintf(os.Stderr, "probaci: hook %s: %s\n", h.Name, line.Error)
	}
}
