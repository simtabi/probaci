package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/status"
)

// prefix begins the name of every runner probaci registers.
const prefix = "probaci-"

// Runner is one registered at a platform.
type Runner struct {
	ID     int64    `json:"id"`
	Name   string   `json:"name"`
	OS     string   `json:"os"`
	Status string   `json:"status"` // online | offline
	Busy   bool     `json:"busy"`
	Labels []string `json:"labels"`
	Ours   bool     `json:"ours"`             // probaci registered it
	Paused bool     `json:"paused,omitempty"` // GitLab or Gitea gives it no job
}

// GitHub asks GitHub about runners.
type GitHub struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

const answerLimit = 4 << 20

func (g GitHub) get(ctx context.Context, path string, into any) error {
	_, err := g.send(ctx, http.MethodGet, path, nil, into)
	return err
}

// send returns GitHub's status too, for the callers that expect one that is not a success.
func (g GitHub) send(ctx context.Context, method, path string, body, into any) (int, error) {
	var data io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		data = bytes.NewReader(raw)
	}
	got, code, err := status.Client{BaseURL: g.BaseURL, Token: g.Token, HTTP: g.HTTP}.Call(ctx, method, path, data, answerLimit)
	if err != nil {
		return 0, exitcode.New(exitcode.Environment, "GitHub cannot be reached: %v", err)
	}
	if code >= 200 && code < 300 {
		if into != nil {
			if err := json.Unmarshal(got, into); err != nil {
				return code, exitcode.New(exitcode.Environment, "GitHub's answer to %s cannot be read: %v", path, err)
			}
		}
		return code, nil
	}
	why := ""
	switch code {
	case http.StatusUnauthorized:
		why = ": the token is not accepted; it may have expired"
	case http.StatusForbidden:
		why = ": the token needs admin rights there, or its hourly limit is used up"
	case http.StatusNotFound:
		why = ": it does not exist, or the token cannot see it"
	}
	return code, exitcode.New(exitcode.Environment, "GitHub answered %d for %s%s", code, path, why)
}

func (c Connection) path() string {
	if c.Org != "" {
		return "/orgs/" + c.Org
	}
	return "/repos/" + c.Repo
}

// Usable says why the runners of this computer cannot serve the place: the token has no
// right to manage them, or strangers could send jobs. GitHub's default group, 1, is the
// one an organisation's runners join.
func (g GitHub) Usable(ctx context.Context, c Connection) error {
	open, err := g.Open(ctx, c)
	if err != nil {
		return err
	}
	if open != "" {
		return exitcode.New(exitcode.Usage, "%s", open)
	}
	_, err = g.Runners(ctx, c)
	return err
}

// LastDay is when GitHub stops giving jobs to the runner probaci uses. It is zero while
// GitHub has not set one.
func (g GitHub) LastDay(ctx context.Context, c Connection) (time.Time, error) {
	var got struct {
		Runtime time.Time `json:"runtime_deprecates_at"`
	}
	err := g.get(ctx, c.path()+"/actions/runners/deprecations/"+runnerVersion, &got)
	return got.Runtime, err
}

// Open says why anyone could run code on this computer through the place, or "" when
// only its members can.
func (g GitHub) Open(ctx context.Context, c Connection) (string, error) {
	if c.Org != "" {
		var group struct {
			Public bool `json:"allows_public_repositories"`
		}
		if err := g.get(ctx, c.path()+"/actions/runner-groups/1", &group); err != nil {
			return "", err
		}
		if group.Public {
			return fmt.Sprintf("the default runner group of %s serves public repositories, where anyone could run code on this computer; turn that off in the organisation's Actions settings", c.Org), nil
		}
	} else {
		var repo struct {
			Private bool `json:"private"`
		}
		if err := g.get(ctx, c.path(), &repo); err != nil {
			return "", err
		}
		if !repo.Private {
			return fmt.Sprintf("%s is public, so anyone could run code on this computer with a pull request; use GitHub's runners there, which are free for it", c.Repo), nil
		}
	}
	return "", nil
}

// Runners lists every runner registered at the place, ours and others.
func (g GitHub) Runners(ctx context.Context, c Connection) ([]Runner, error) {
	out := []Runner{}
	for page := 1; page <= 100; page++ {
		var got struct {
			Total   int `json:"total_count"`
			Runners []struct {
				Runner
				Labels []struct {
					Name string `json:"name"`
				} `json:"labels"`
			} `json:"runners"`
		}
		if err := g.get(ctx, fmt.Sprintf("%s/actions/runners?per_page=100&page=%d", c.path(), page), &got); err != nil {
			return nil, err
		}
		for _, r := range got.Runners {
			one := r.Runner
			one.Name, one.OS, one.Status = report.Plain(r.Name), report.Plain(r.OS), report.Plain(r.Status)
			one.Labels = []string{}
			for _, l := range r.Labels {
				one.Labels = append(one.Labels, report.Plain(l.Name))
			}
			one.Ours = strings.HasPrefix(one.Name, prefix)
			out = append(out, one)
		}
		if len(got.Runners) == 0 || len(out) >= got.Total {
			break
		}
	}
	return out, nil
}

// Register makes a runner that GitHub removes after one job, and returns its number and
// the registration, which is a secret.
func (g GitHub) Register(ctx context.Context, c Connection, name string, labels []string) (int64, string, error) {
	var got struct {
		Runner struct {
			ID int64 `json:"id"`
		} `json:"runner"`
		Config string `json:"encoded_jit_config"`
	}
	_, err := g.send(ctx, http.MethodPost, c.path()+"/actions/runners/generate-jitconfig",
		map[string]any{"name": name, "runner_group_id": 1, "labels": labels, "work_folder": "_work"}, &got)
	if err == nil && (got.Runner.ID == 0 || got.Config == "") {
		err = exitcode.New(exitcode.Environment, "GitHub registered %s but sent no registration", name)
	}
	return got.Runner.ID, got.Config, err
}

// Remove removes a runner. It reports false for one that is running a job, which GitHub
// keeps. One that is already gone counts as removed.
func (g GitHub) Remove(ctx context.Context, c Connection, id int64) (bool, error) {
	code, err := g.send(ctx, http.MethodDelete, fmt.Sprintf("%s/actions/runners/%d", c.path(), id), nil, nil)
	switch code {
	case http.StatusNotFound:
		return true, nil
	case http.StatusUnprocessableEntity:
		return false, nil
	}
	return err == nil, err
}

// Unused is always so: GitHub drops a runner once it has done its job.
func (g GitHub) Unused(context.Context, int64) (bool, error) { return true, nil }

// Repos lists the repositories an organisation's runners can serve: its private ones that
// are still in use. For a repository it is that one.
func (g GitHub) Repos(ctx context.Context, c Connection) ([]string, error) {
	if c.Org == "" {
		return []string{c.Repo}, nil
	}
	out := []string{}
	for page := 1; page <= 100; page++ {
		var got []struct {
			Name     string `json:"full_name"`
			Private  bool   `json:"private"`
			Archived bool   `json:"archived"`
			Disabled bool   `json:"disabled"`
		}
		if err := g.get(ctx, fmt.Sprintf("/orgs/%s/repos?type=private&per_page=100&page=%d", c.Org, page), &got); err != nil {
			return nil, err
		}
		for _, r := range got {
			// The name goes into the next address, so only a name gets there.
			if r.Private && !r.Archived && !r.Disabled && repoRe.MatchString(r.Name) {
				out = append(out, r.Name)
			}
		}
		if len(got) < 100 {
			break
		}
	}
	return out, nil
}

// Queued reads the jobs that wait at the place. A run that has begun can still have such
// jobs, so those are read too, the newest 20 of each. They also say how long the jobs that
// have begun had waited: GitHub makes a job once those it needs are done, so that is no
// part of it.
func (g GitHub) Queued(ctx context.Context, c Connection) (Queue, error) {
	q := Queue{Asked: 1, Waited: map[string]time.Duration{}}
	repos, err := g.Repos(ctx, c)
	if err != nil {
		return q, err
	}
	if q.Asked = 0; c.Org != "" {
		q.Asked = 1 + len(repos)/100
	}
	for _, repo := range repos {
		for _, state := range []string{"queued", "in_progress"} {
			var runs struct {
				Runs []struct {
					ID int64 `json:"id"`
				} `json:"workflow_runs"`
			}
			q.Asked++
			code, err := g.send(ctx, http.MethodGet, "/repos/"+repo+"/actions/runs?per_page=20&status="+state, nil, &runs)
			if code == http.StatusNotFound && c.Org != "" {
				break // it went since the list was read
			}
			if err != nil {
				return q, err
			}
			for _, r := range runs.Runs {
				for page, read := 1, 0; page <= 10; page++ {
					var got struct {
						Total int `json:"total_count"`
						Jobs  []struct {
							Status  string    `json:"status"`
							Labels  []string  `json:"labels"`
							Runner  string    `json:"runner_name"`
							Created time.Time `json:"created_at"`
							Started time.Time `json:"started_at"`
						} `json:"jobs"`
					}
					q.Asked++
					code, err := g.send(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs/%d/jobs?per_page=100&page=%d", repo, r.ID, page), nil, &got)
					if code == http.StatusNotFound {
						break // the run was deleted since the list was read
					}
					if err != nil {
						return q, err
					}
					for _, j := range got.Jobs {
						switch {
						case j.Status == "queued":
							q.Jobs = append(q.Jobs, j.Labels)
						case IsRunner(j.Runner) && !j.Created.IsZero() && !j.Started.IsZero():
							q.Waited[j.Runner] = max(j.Started.Sub(j.Created), 0)
						}
					}
					if read += len(got.Jobs); len(got.Jobs) == 0 || read >= got.Total {
						break
					}
				}
			}
		}
	}
	return q, nil
}

// Waited is not asked: Queued says it.
func (g GitHub) Waited(context.Context, int64) (time.Duration, bool, error) { return 0, false, nil }

// Limit is how many requests GitHub takes from the token in an hour, or 0 where a server
// has no limit. Asking does not count.
func (g GitHub) Limit(ctx context.Context) (int, error) {
	var got struct {
		Resources struct {
			Core struct {
				Limit int `json:"limit"`
			} `json:"core"`
		} `json:"resources"`
	}
	code, err := g.send(ctx, http.MethodGet, "/rate_limit", nil, &got)
	if code == http.StatusNotFound {
		return 0, nil
	}
	return got.Resources.Core.Limit, err
}

// Pace is the time between two looks that take so many requests each: 30 seconds, or
// longer so that all connections together stay under half of what the token may ask.
func Pace(asked, limit, connections int) time.Duration {
	if limit <= 0 {
		return poll
	}
	return max(poll, time.Duration(asked*connections*2)*time.Hour/time.Duration(limit))
}

// serves reports whether a runner with the labels has gets a job that asks for wants. In
// GitLab one without any gets the jobs without, and in Woodpecker every runner gets those.
// Only GitHub, Gitea and Azure take no notice of capitals. In Azure and CircleCI a job that
// asks for nothing is for every agent of the pool, and in Buildkite * is any value.
func (c Connection) serves(has, wants []string) bool {
	same := strings.EqualFold
	if !slices.Contains([]string{"github", "gitea", "azure"}, c.Platform) {
		same = func(a, b string) bool { return a == b }
	}
	if c.Platform == "buildkite" {
		same = func(a, b string) bool {
			key, any := strings.CutSuffix(b, "=*")
			return a == b || any && strings.HasPrefix(a, key+"=")
		}
	}
	for _, w := range wants {
		if !slices.ContainsFunc(has, func(h string) bool { return same(h, w) }) {
			return false
		}
	}
	return len(wants) > 0 || slices.Contains([]string{"woodpecker", "azure", "circleci"}, c.Platform) || c.Platform == "gitlab" && len(has) == 0
}
