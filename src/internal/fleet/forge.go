package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/status"
)

// Forge asks a Gitea or a Forgejo server about runners. Forgejo began as a copy of Gitea,
// and most of the two APIs is still the same.
type Forge struct {
	BaseURL string // https://HOST/api/v1
	Token   string
	Forgejo bool
	HTTP    *http.Client
	settle  time.Duration // shorter in tests; 0 is forgejoSettle
}

// forgejoSettle is longer than Forgejo's runner takes to report on a job it was given.
const forgejoSettle = 3 * time.Second

// forgePage is the most entries that both servers put on a page by default.
const forgePage = 50

// noRunner is a number that no runner has.
const noRunner int64 = 1<<53 - 1

// secretRe is what a runner's token and number may hold, so that they fit in the file they go into.
var secretRe = regexp.MustCompile(`^[A-Za-z0-9-]{10,500}$`)

func (g Forge) site() string {
	if g.Forgejo {
		return "Forgejo"
	}
	return "Gitea"
}

// host is the address of the server itself.
func (g Forge) host() string { return strings.TrimSuffix(g.BaseURL, "/api/v1") }

// send returns the server's status too, for the callers that expect one that is not a success.
func (g Forge) send(ctx context.Context, method, address string, body, into any) (int, error) {
	var data io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		data = bytes.NewReader(raw)
	}
	base, path := g.BaseURL, address
	if strings.HasPrefix(address, registerAt) {
		base = g.host()
	}
	got, code, err := status.GitLab{BaseURL: base, Token: g.Token, HTTP: g.HTTP}.Call(ctx, method, path, data, answerLimit)
	if err != nil {
		return 0, exitcode.New(exitcode.Environment, "%s cannot be reached: %v", g.site(), err)
	}
	if code >= 200 && code < 300 {
		if into != nil {
			if err := json.Unmarshal(got, into); err != nil {
				return code, exitcode.New(exitcode.Environment, "%s's answer to %s cannot be read: %v", g.site(), path, err)
			}
		}
		return code, nil
	}
	why := ""
	switch code {
	case http.StatusUnauthorized:
		why = ": the token is not accepted; it may have expired"
	case http.StatusForbidden:
		why = ": the token needs the scope write:repository, or write:organization for an organisation, of someone who may administer it"
	case http.StatusNotFound:
		why = ": it does not exist, or the token cannot see it"
	}
	return code, exitcode.New(exitcode.Environment, "%s answered %d for %s%s", g.site(), code, path, why)
}

func (g Forge) get(ctx context.Context, path string, into any) error {
	_, err := g.send(ctx, http.MethodGet, path, nil, into)
	return err
}

// Usable also tries to remove a runner that does not exist: a token that can only read is
// refused that, and so is found out before a runner is needed.
func (g Forge) Usable(ctx context.Context, c Connection) error {
	open, err := g.Open(ctx, c)
	if err != nil {
		return err
	}
	if open != "" {
		return exitcode.New(exitcode.Usage, "%s", open)
	}
	if code, err := g.send(ctx, http.MethodDelete, fmt.Sprintf("%s/actions/runners/%d", c.path(), noRunner), nil, nil); err != nil && code != http.StatusNotFound {
		return err
	}
	_, err = g.Runners(ctx, c)
	return err
}

// Open refuses what others can see. In a private organisation only its members see the
// repositories, also those that are not private themselves.
func (g Forge) Open(ctx context.Context, c Connection) (string, error) {
	if c.Org != "" {
		var org struct {
			Visibility string `json:"visibility"`
		}
		if err := g.get(ctx, c.path(), &org); err != nil {
			return "", err
		}
		if org.Visibility != "private" {
			return fmt.Sprintf("the organisation %s is not private, so people you did not invite could run code on this computer; make its visibility private, or connect one private repository", c.Org), nil
		}
		return "", nil
	}
	var repo struct {
		Private  bool `json:"private"`
		Internal bool `json:"internal"` // in a private organisation
	}
	if err := g.get(ctx, c.path(), &repo); err != nil {
		return "", err
	}
	if !repo.Private && !repo.Internal {
		return fmt.Sprintf("%s is not private, so people you did not invite could run code on this computer; only a private repository can use it", c.Repo), nil
	}
	return "", nil
}

// forgeRunner is a runner as either server describes it.
type forgeRunner struct {
	ID       int64             `json:"id"`
	Name     string            `json:"name"`
	Status   string            `json:"status"`   // Gitea: online, offline. Forgejo: idle, active, offline
	Busy     bool              `json:"busy"`     // Gitea
	Disabled bool              `json:"disabled"` // Gitea
	Labels   []json.RawMessage `json:"labels"`   // Gitea: objects. Forgejo: names
}

func (r forgeRunner) labels() []string {
	out := []string{}
	for _, raw := range r.Labels {
		var name string
		if json.Unmarshal(raw, &name) != nil {
			var one struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &one) // else it has no name to show
			name = one.Name
		}
		out = append(out, report.Plain(name))
	}
	return out
}

// Runners lists the runners that belong to the place.
func (g Forge) Runners(ctx context.Context, c Connection) ([]Runner, error) {
	out := []Runner{}
	for page := 1; page <= 100; page++ {
		var raw json.RawMessage
		if err := g.get(ctx, fmt.Sprintf("%s/actions/runners?limit=%d&page=%d", c.path(), forgePage, page), &raw); err != nil {
			return nil, err
		}
		var got []forgeRunner
		var err error
		if g.Forgejo {
			err = json.Unmarshal(raw, &got)
		} else {
			var list struct {
				Runners []forgeRunner `json:"runners"`
			}
			err = json.Unmarshal(raw, &list)
			got = list.Runners
		}
		if err != nil {
			return nil, exitcode.New(exitcode.Environment, "%s's list of runners cannot be read: %v", g.site(), err)
		}
		for _, r := range got {
			one := Runner{ID: r.ID, Name: report.Plain(r.Name), Status: "online", Busy: r.Busy || r.Status == "active", Paused: r.Disabled, Labels: r.labels()}
			if r.Status == "offline" {
				one.Status = "offline"
			}
			one.Ours = strings.HasPrefix(one.Name, prefix)
			out = append(out, one)
		}
		if len(got) == 0 { // a server may allow fewer on a page than were asked for
			break
		}
	}
	return out, nil
}

// registerAt is where Gitea's own runner registers itself; its API cannot make a runner.
const registerAt = "/api/actions/runner.v1.RunnerService/Register"

// Register makes a runner that the server removes after its one job, and returns what it
// starts with: for Gitea the file that its runner keeps of a registration, for Forgejo
// the settings of its runner.
func (g Forge) Register(ctx context.Context, c Connection, name string, labels []string) (int64, string, error) {
	hosts := make([]string, len(labels))
	for i, l := range labels {
		hosts[i] = l + ":host" // the job runs in the clone itself, not in a container there
	}
	if g.Forgejo {
		var got struct {
			ID    int64  `json:"id"`
			UUID  string `json:"uuid"`
			Token string `json:"token"`
		}
		if _, err := g.send(ctx, http.MethodPost, c.path()+"/actions/runners", map[string]any{"name": name, "ephemeral": true}, &got); err != nil {
			return 0, "", err
		}
		if got.ID == 0 || !secretRe.MatchString(got.UUID) || !secretRe.MatchString(got.Token) {
			return got.ID, "", exitcode.New(exitcode.Environment, "Forgejo registered %s but sent no token for it", name)
		}
		list, err := json.Marshal(hosts)
		// The pool's own limit ends a job; the runner's would after 3 hours.
		return got.ID, fmt.Sprintf("runner:\n  timeout: 24h\nserver:\n  connections:\n    probaci:\n      url: %q\n      uuid: %q\n      token: %q\n      labels: %s\n",
			g.host(), got.UUID, got.Token, list), err
	}
	var key struct {
		Token string `json:"token"`
	}
	if _, err := g.send(ctx, http.MethodPost, c.path()+"/actions/runners/registration-token", nil, &key); err != nil {
		return 0, "", err
	}
	var got struct {
		Runner struct {
			ID    int64  `json:"id,string"`
			UUID  string `json:"uuid"`
			Token string `json:"token"`
		} `json:"runner"`
	}
	if _, err := g.send(ctx, http.MethodPost, registerAt, map[string]any{"name": name, "token": key.Token, "labels": labels, "ephemeral": true}, &got); err != nil {
		return 0, "", err
	}
	r := got.Runner
	if r.ID == 0 || !secretRe.MatchString(r.UUID) || !secretRe.MatchString(r.Token) {
		return r.ID, "", exitcode.New(exitcode.Environment, "Gitea registered %s but sent no token for it", name)
	}
	file, err := json.Marshal(map[string]any{"id": r.ID, "uuid": r.UUID, "name": name, "token": r.Token, "address": g.host(), "labels": hosts, "ephemeral": true})
	return r.ID, string(file), err
}

// Unused is true: the server removes a runner once its job has ended.
func (g Forge) Unused(context.Context, int64) (bool, error) { return true, nil }

// Remove makes sure first that the runner has no job, because both servers remove one in
// the middle of its job too.
func (g Forge) Remove(ctx context.Context, c Connection, id int64) (bool, error) {
	at := fmt.Sprintf("%s/actions/runners/%d", c.path(), id)
	free := g.freeAtGitea
	if g.Forgejo {
		free = g.freeAtForgejo
	}
	yes, err := free(ctx, c, at, id)
	if err != nil || !yes {
		return false, err
	}
	code, err := g.send(ctx, http.MethodDelete, at, nil, nil)
	if code == http.StatusNotFound {
		return true, nil
	}
	return err == nil, err
}

// freeAtGitea turns the runner off, after which it gets no job, and then asks for its job.
// Gitea's own "busy" is late by some seconds.
func (g Forge) freeAtGitea(ctx context.Context, c Connection, at string, id int64) (bool, error) {
	code, err := g.send(ctx, http.MethodPatch, at, map[string]any{"disabled": true}, nil)
	if code == http.StatusNotFound {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	jobs, _, err := g.jobs(ctx, c, "in_progress")
	return !slices.ContainsFunc(jobs, func(j forgeJob) bool { return j.Runner == id }), err
}

// freeAtForgejo cannot turn the runner off, nor ask which job it has. So it stays while a
// job waits that it could get, and it is asked after some seconds, when a runner that was
// given a job just before has said so.
func (g Forge) freeAtForgejo(ctx context.Context, c Connection, at string, _ int64) (bool, error) {
	var r forgeRunner
	code, err := g.send(ctx, http.MethodGet, at, nil, &r)
	if code == http.StatusNotFound || err == nil && r.Status == "offline" {
		return true, nil
	}
	if err != nil || r.Status == "active" {
		return false, err
	}
	waits := func() (bool, error) {
		jobs, _, err := g.jobs(ctx, c, "waiting")
		return slices.ContainsFunc(jobs, func(j forgeJob) bool { return c.serves(r.labels(), j.Labels) }), err
	}
	if some, err := waits(); err != nil || some {
		return false, err
	}
	pause := g.settle
	if pause == 0 {
		pause = forgejoSettle
	}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(pause):
	}
	if some, err := waits(); err != nil || some {
		return false, err
	}
	code, err = g.send(ctx, http.MethodGet, at, nil, &r)
	if code == http.StatusNotFound {
		return true, nil
	}
	return err == nil && r.Status != "active", err
}

// Repos lists the repositories of an organisation.
func (g Forge) Repos(ctx context.Context, c Connection) ([]string, error) {
	if c.Org == "" {
		return []string{c.Repo}, nil
	}
	out := []string{}
	for page := 1; page <= 100; page++ {
		var got []struct {
			Name     string `json:"full_name"`
			Archived bool   `json:"archived"`
		}
		if err := g.get(ctx, fmt.Sprintf("%s/repos?limit=%d&page=%d", c.path(), forgePage, page), &got); err != nil {
			return nil, err
		}
		for _, r := range got {
			if !r.Archived {
				out = append(out, report.Plain(r.Name))
			}
		}
		if len(got) == 0 {
			break
		}
	}
	return out, nil
}

type forgeJob struct {
	Status string   `json:"status"`
	Labels []string `json:"labels"`
	RunsOn []string `json:"runs_on"`   // Forgejo's name for them
	Runner int64    `json:"runner_id"` // Gitea
}

// jobs lists the jobs in a state, and says how many requests that took. Forgejo answers
// with all that wait or run at once.
func (g Forge) jobs(ctx context.Context, c Connection, state string) (jobs []forgeJob, asked int, err error) {
	if g.Forgejo {
		var got []forgeJob
		if err := g.get(ctx, c.path()+"/actions/runners/jobs", &got); err != nil {
			return nil, 1, err
		}
		for _, j := range got {
			if j.Labels = j.RunsOn; j.Status == state {
				jobs = append(jobs, j)
			}
		}
		return jobs, 1, nil
	}
	for page := 1; page <= 20; page++ {
		var got struct {
			Jobs []forgeJob `json:"jobs"`
		}
		if err := g.get(ctx, fmt.Sprintf("%s/actions/jobs?status=%s&limit=%d&page=%d", c.path(), url.QueryEscape(state), forgePage, page), &got); err != nil {
			return nil, page, err
		}
		asked = page
		if jobs = append(jobs, got.Jobs...); len(got.Jobs) == 0 {
			break
		}
	}
	return jobs, asked, nil
}

// Queued asks once for the whole place, also where that is an organisation.
func (g Forge) Queued(ctx context.Context, c Connection) (Queue, error) {
	state := "queued"
	if g.Forgejo {
		state = "waiting"
	}
	jobs, asked, err := g.jobs(ctx, c, state)
	q := Queue{Asked: asked}
	for _, j := range jobs {
		q.Jobs = append(q.Jobs, j.Labels)
	}
	return q, err
}

// Waited is not known here.
func (g Forge) Waited(context.Context, int64) (time.Duration, bool, error) { return 0, false, nil }

// Limit is 0: neither server limits the requests of a token.
func (g Forge) Limit(context.Context) (int, error) { return 0, nil }
