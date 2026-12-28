package fleet

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
)

// circleGone is how long after CircleCI last heard of a runner it is taken to have ended.
// CircleCI has no way to remove one, and lists it for a while.
const circleGone = 10 * time.Minute

// CircleCI asks CircleCI about the runners of one resource class.
type CircleCI struct {
	service
	class  string // NAMESPACE/CLASS
	runner string // the token of the class, which its runners start with
}

func newCircleCI(c Connection, token, runner string) CircleCI {
	return CircleCI{service{site: "CircleCI", baseURL: strings.TrimRight(c.API, "/"), auth: basic(token, "")}, c.Org, runner}
}

// circleTokenRe is what the token of a class may hold, so that it fits in the file it goes into.
var circleTokenRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{10,300}$`)

type circleRunner struct {
	Name  string     `json:"name"`
	First time.Time  `json:"first_connected"`
	Last  time.Time  `json:"last_connected"`
	Used  *time.Time `json:"last_used"`
}

// had says whether it got a job. It takes one only, so it has that until it ends.
func (r circleRunner) had() bool { return r.Used != nil && !r.Used.IsZero() && !r.Used.Before(r.First) }

func (c CircleCI) all(ctx context.Context) ([]circleRunner, error) {
	var got struct {
		Items []circleRunner `json:"items"`
	}
	err := c.get(ctx, "/runner?resource-class="+url.QueryEscape(c.class), &got)
	return got.Items, err
}

// Usable reads the runners and what waits, which tells whether the token may.
func (c CircleCI) Usable(ctx context.Context, at Connection) error {
	if !circleTokenRe.MatchString(c.runner) {
		return exitcode.New(exitcode.Environment, "the token of the resource class %s is not one of CircleCI's", c.class)
	}
	if _, err := c.all(ctx); err != nil {
		return err
	}
	_, err := c.Queued(ctx, at)
	return err
}

// Open is never known to be so: CircleCI itself gives no job of a public project that
// builds pull requests from forks to a self-hosted runner, and its API does not say more.
func (c CircleCI) Open(context.Context, Connection) (string, error) { return "", nil }

// Repos is the resource class: which projects use it is not in the API.
func (c CircleCI) Repos(context.Context, Connection) ([]string, error) {
	return []string{c.class}, nil
}

// Runners lists those that CircleCI heard of lately.
func (c CircleCI) Runners(ctx context.Context, _ Connection) ([]Runner, error) {
	all, err := c.all(ctx)
	if err != nil {
		return nil, err
	}
	out := []Runner{}
	for _, r := range all {
		if time.Since(r.Last) > circleGone {
			continue
		}
		name := report.Plain(r.Name)
		out = append(out, Runner{ID: nameID(r.Name), Name: name, Status: "online", Busy: r.had(), Labels: []string{}, Ours: strings.HasPrefix(name, prefix)})
	}
	return out, nil
}

// Register returns what a runner starts with, a line each: the token of its class, the
// server, and its name. It is listed once it has started.
func (c CircleCI) Register(_ context.Context, _ Connection, name string, _ []string) (int64, string, error) {
	return nameID(name), strings.Join([]string{c.runner, strings.TrimSuffix(c.baseURL, "/api/v3"), name}, "\n"), nil
}

func (c CircleCI) one(ctx context.Context, id int64) (circleRunner, bool, error) {
	all, err := c.all(ctx)
	if err != nil {
		return circleRunner{}, false, err
	}
	i := slices.IndexFunc(all, func(r circleRunner) bool { return nameID(r.Name) == id })
	if i < 0 {
		return circleRunner{}, false, nil
	}
	return all[i], true, nil
}

// Unused asks whether the runner ever had a job.
func (c CircleCI) Unused(ctx context.Context, id int64) (bool, error) {
	r, there, err := c.one(ctx, id)
	return there && !r.had(), err
}

// Remove says whether the runner may be ended. CircleCI cannot be told to give it no job, so
// one that comes in between is lost.
func (c CircleCI) Remove(ctx context.Context, _ Connection, id int64) (bool, error) {
	r, there, err := c.one(ctx, id)
	if err != nil || !there || !r.had() {
		return err == nil, err
	}
	var got struct {
		Running int `json:"running_runner_tasks"`
	}
	err = c.get(ctx, "/runner/tasks/running?resource-class="+url.QueryEscape(c.class), &got)
	return err == nil && got.Running == 0, err
}

// Queued reads how many jobs wait. Each is for any runner of the class.
func (c CircleCI) Queued(ctx context.Context, _ Connection) (Queue, error) {
	out := Queue{Asked: 1}
	var got struct {
		Waiting int `json:"unclaimed_task_count"`
	}
	if err := c.get(ctx, "/runner/tasks?resource-class="+url.QueryEscape(c.class), &got); err != nil {
		return out, err
	}
	for range min(got.Waiting, 1000) {
		out.Jobs = append(out.Jobs, []string{})
	}
	return out, nil
}

// Waited is not asked: CircleCI shows it on the page of the job.
func (c CircleCI) Waited(context.Context, int64) (time.Duration, bool, error) { return 0, false, nil }

// Limit is 0: CircleCI names none for this API.
func (c CircleCI) Limit(context.Context) (int, error) { return 0, nil }
