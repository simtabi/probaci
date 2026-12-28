package fleet

import (
	"bytes"
	"cmp"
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

// gitLabHourly is the limit GitLab proposes to those who run a server. What a server
// allows is only in the headers of its answers, and gitlab.com allows more.
const gitLabHourly = 7200

// server is the address of a GitLab server's API.
func (c Connection) server() string {
	return strings.TrimRight(cmp.Or(c.API, status.GitLabCom), "/")
}

// GitLab asks a GitLab server about runners.
type GitLab struct {
	BaseURL string // https://HOST/api/v4
	Token   string
	HTTP    *http.Client
}

// send returns GitLab's status too, for the callers that expect one that is not a success.
func (g GitLab) send(ctx context.Context, method, path string, body, into any) (int, error) {
	var data io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		data = bytes.NewReader(raw)
	}
	got, code, err := status.GitLab{BaseURL: g.BaseURL, Token: g.Token, HTTP: g.HTTP}.Call(ctx, method, path, data, answerLimit)
	if err != nil {
		return 0, exitcode.New(exitcode.Environment, "GitLab cannot be reached: %v", err)
	}
	if code >= 200 && code < 300 {
		if into != nil {
			if err := json.Unmarshal(got, into); err != nil {
				return code, exitcode.New(exitcode.Environment, "GitLab's answer to %s cannot be read: %v", path, err)
			}
		}
		return code, nil
	}
	why := ""
	switch code {
	case http.StatusUnauthorized:
		why = ": the token is not accepted; it may have expired"
	case http.StatusForbidden:
		why = ": the token needs the scopes create_runner, manage_runner and read_api, and the Owner role there"
	case http.StatusNotFound:
		why = ": it does not exist, or the token cannot see it"
	case http.StatusTooManyRequests:
		why = ": too many requests; the server's limit is used up for now"
	}
	return code, exitcode.New(exitcode.Environment, "GitLab answered %d for %s%s", code, path, why)
}

func (g GitLab) get(ctx context.Context, path string, into any) error {
	_, err := g.send(ctx, http.MethodGet, path, nil, into)
	return err
}

// at is the address of the place.
func (g GitLab) at(c Connection) string {
	if c.Org != "" {
		return "/groups/" + url.PathEscape(c.Org)
	}
	return "/projects/" + url.PathEscape(c.Repo)
}

// kind is what GitLab calls a runner of the place.
func (g GitLab) kind(c Connection) string {
	if c.Org != "" {
		return "group"
	}
	return "project"
}

// Usable also asks which scopes the token has, so that one that can only read is refused
// before a runner is needed.
func (g GitLab) Usable(ctx context.Context, c Connection) error {
	open, err := g.Open(ctx, c)
	if err != nil {
		return err
	}
	if open != "" {
		return exitcode.New(exitcode.Usage, "%s", open)
	}
	var token struct {
		Scopes []string `json:"scopes"`
	}
	// A server may not say it of every kind of token; then registering a runner tells.
	if code, _ := g.send(ctx, http.MethodGet, "/personal_access_tokens/self", nil, &token); code == http.StatusOK && !slices.Contains(token.Scopes, "api") {
		for _, needs := range []string{"create_runner", "manage_runner", "read_api"} {
			if !slices.Contains(token.Scopes, needs) {
				return exitcode.New(exitcode.Environment, "the token of %s lacks the scope %s; it needs create_runner, manage_runner and read_api", c.Name, needs)
			}
		}
	}
	_, err = g.Runners(ctx, c)
	return err
}

// Open refuses what is not private. A private group can hold only private projects, so
// the group is all that has to be asked.
func (g GitLab) Open(ctx context.Context, c Connection) (string, error) {
	var place struct {
		Visibility string `json:"visibility"`
	}
	if err := g.get(ctx, g.at(c), &place); err != nil {
		return "", err
	}
	if place.Visibility != "private" {
		return fmt.Sprintf("%s is %s, so people you did not invite could run code on this computer; only a private %s can use it", c.Place(), cmp.Or(report.Plain(place.Visibility), "not private"), g.kind(c)), nil
	}
	return "", nil
}

// Runners lists the runners that belong to the place. GitLab lists no tags here.
func (g GitLab) Runners(ctx context.Context, c Connection) ([]Runner, error) {
	out := []Runner{}
	for page := 1; page <= 100; page++ {
		var got []struct {
			ID     int64  `json:"id"`
			Name   string `json:"description"`
			Status string `json:"status"`
			Job    string `json:"job_execution_status"`
			Paused bool   `json:"paused"`
			Online bool   `json:"online"`
		}
		if err := g.get(ctx, fmt.Sprintf("%s/runners?type=%s_type&per_page=100&page=%d", g.at(c), g.kind(c), page), &got); err != nil {
			return nil, err
		}
		for _, r := range got {
			one := Runner{ID: r.ID, Name: report.Plain(r.Name), Status: "offline", Busy: r.Job == "active", Paused: r.Paused, Labels: []string{}}
			if r.Online || r.Status == "online" {
				one.Status = "online"
			}
			one.Ours = strings.HasPrefix(one.Name, prefix)
			out = append(out, one)
		}
		if len(got) < 100 {
			break
		}
	}
	return out, nil
}

// tokenRe is what a runner's token may hold, so that it fits in the file it goes into.
var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{10,500}$`)

// Register makes a runner that stays with this project or group, and returns the settings
// GitLab's runner starts with. One without labels is for jobs without tags.
func (g GitLab) Register(ctx context.Context, c Connection, name string, labels []string) (int64, string, error) {
	var place struct {
		ID int64 `json:"id"`
	}
	if err := g.get(ctx, g.at(c), &place); err != nil {
		return 0, "", err
	}
	var got struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	_, err := g.send(ctx, http.MethodPost, "/user/runners", map[string]any{
		"runner_type": g.kind(c) + "_type", g.kind(c) + "_id": place.ID, "description": name,
		"tag_list": strings.Join(labels, ","), "run_untagged": len(labels) == 0, "locked": true,
	}, &got)
	if err != nil {
		return 0, "", err
	}
	if got.ID == 0 || !tokenRe.MatchString(got.Token) {
		return got.ID, "", exitcode.New(exitcode.Environment, "GitLab registered %s but sent no token for it", name)
	}
	return got.ID, fmt.Sprintf("concurrent = 1\n\n[[runners]]\n  name = \"probaci\"\n  url = %q\n  token = %q\n  executor = \"shell\"\n",
		strings.TrimSuffix(g.BaseURL, "/api/v4"), got.Token), nil
}

// lastJob is the state of the newest job a runner had, or "" when it had none, and how
// many seconds that job was pending, where GitLab says so.
func (g GitLab) lastJob(ctx context.Context, id int64) (string, *float64, error) {
	var jobs []struct {
		Status string   `json:"status"`
		Queued *float64 `json:"queued_duration"`
	}
	if err := g.get(ctx, fmt.Sprintf("/runners/%d/jobs?per_page=1&order_by=id&sort=desc", id), &jobs); err != nil || len(jobs) == 0 {
		return "", nil, err
	}
	return cmp.Or(jobs[0].Status, "unknown"), jobs[0].Queued, nil
}

// Waited asks for the runner's job, which GitLab forgets with the runner.
func (g GitLab) Waited(ctx context.Context, id int64) (time.Duration, bool, error) {
	_, queued, err := g.lastJob(ctx, id)
	if err != nil || queued == nil {
		return 0, false, err
	}
	return max(time.Duration(*queued*float64(time.Second)), 0), true, nil
}

// Unused asks for the runner's jobs: GitLab lists a runner until it is removed.
func (g GitLab) Unused(ctx context.Context, id int64) (bool, error) {
	job, _, err := g.lastJob(ctx, id)
	return err == nil && job == "", err
}

// Remove first pauses the runner, because GitLab removes one in the middle of its job
// too. After that it gets no job, so what is asked then stays true.
func (g GitLab) Remove(ctx context.Context, _ Connection, id int64) (bool, error) {
	at := fmt.Sprintf("/runners/%d", id)
	code, err := g.send(ctx, http.MethodPut, at, map[string]any{"paused": true}, nil)
	if code == http.StatusNotFound {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	job, _, err := g.lastJob(ctx, id)
	if err != nil {
		return false, err
	}
	if !slices.Contains([]string{"", "success", "failed", "canceled", "skipped"}, job) {
		return false, nil
	}
	code, err = g.send(ctx, http.MethodDelete, at, nil, nil)
	if code == http.StatusNotFound {
		return true, nil
	}
	return err == nil, err
}

// Repos lists the projects of a group and of the groups in it.
func (g GitLab) Repos(ctx context.Context, c Connection) ([]string, error) {
	if c.Org == "" {
		return []string{c.Repo}, nil
	}
	out := []string{}
	for page := 1; page <= 100; page++ {
		var got []struct {
			Path string `json:"path_with_namespace"`
		}
		if err := g.get(ctx, fmt.Sprintf("%s/projects?include_subgroups=true&with_shared=false&archived=false&simple=true&per_page=100&page=%d", g.at(c), page), &got); err != nil {
			return nil, err
		}
		for _, p := range got {
			if groupRe.MatchString(p.Path) {
				out = append(out, p.Path)
			}
		}
		if len(got) < 100 {
			break
		}
	}
	return out, nil
}

// Queued reads the pending jobs of each project.
func (g GitLab) Queued(ctx context.Context, c Connection) (Queue, error) {
	q := Queue{Asked: 1}
	projects, err := g.Repos(ctx, c)
	if err != nil {
		return q, err
	}
	if q.Asked = 0; c.Org != "" {
		q.Asked = 1 + len(projects)/100
	}
	for _, project := range projects {
		for page := 1; page <= 10; page++ {
			var got []struct {
				Tags []string `json:"tag_list"`
			}
			q.Asked++
			code, err := g.send(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/jobs?scope[]=pending&per_page=100&page=%d", url.PathEscape(project), page), nil, &got)
			if c.Org != "" && (code == http.StatusNotFound || code == http.StatusForbidden) {
				break // it went since the list was read, or has no CI
			}
			if err != nil {
				return q, err
			}
			for _, j := range got {
				q.Jobs = append(q.Jobs, j.Tags)
			}
			if len(got) < 100 {
				break
			}
		}
	}
	return q, nil
}

// Limit is a number that no server refuses by itself; see gitLabHourly.
func (g GitLab) Limit(context.Context) (int, error) { return gitLabHourly, nil }
