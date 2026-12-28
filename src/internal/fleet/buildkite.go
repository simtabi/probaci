package fleet

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
)

// Buildkite asks Buildkite about the agents of one cluster.
type Buildkite struct {
	service
	org, cluster string // the cluster's name or its ID
}

func newBuildkite(c Connection, token string) Buildkite {
	org, cluster := c.parts()
	return Buildkite{service{site: "Buildkite", baseURL: strings.TrimRight(c.API, "/"), auth: "Bearer " + token, why: map[int]string{
		http.StatusForbidden: ": the token needs the scopes read_agents, write_agents, read_clusters, write_clusters, read_builds and read_pipelines, and its owner has to manage the cluster",
	}}, org, cluster}
}

// buildkiteTokenRe is what an agent's token may hold, so that it fits on a line of its own.
var buildkiteTokenRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{10,300}$`)

const pageSize = 100

// pages reads a list to its end.
func pages[T any](ctx context.Context, s service, path string, size int) ([]T, error) {
	join := "?"
	if strings.Contains(path, "?") {
		join = "&"
	}
	var out []T
	for page := 1; page <= 100; page++ {
		var got []T
		if err := s.get(ctx, fmt.Sprintf("%s%sper_page=%d&page=%d", path, join, size, page), &got); err != nil {
			return nil, err
		}
		out = append(out, got...)
		if len(got) < size {
			return out, nil
		}
	}
	return nil, exitcode.New(exitcode.Environment, "%s has more at %s than probaci can look through", s.site, path)
}

func (b Buildkite) at(path string) string {
	return "/organizations/" + url.PathEscape(b.org) + path
}

type buildkiteCluster struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Queue string `json:"default_queue_id"`
}

func (b Buildkite) find(ctx context.Context) (buildkiteCluster, error) {
	all, err := pages[buildkiteCluster](ctx, b.service, b.at("/clusters"), pageSize)
	if err != nil {
		return buildkiteCluster{}, err
	}
	i := slices.IndexFunc(all, func(c buildkiteCluster) bool { return c.ID == b.cluster || strings.EqualFold(c.Name, b.cluster) })
	if i < 0 {
		return buildkiteCluster{}, exitcode.New(exitcode.Environment, "Buildkite has no cluster %q in %s, or the token cannot see it", b.cluster, b.org)
	}
	return all[i], nil
}

type buildkitePipeline struct {
	Slug       string `json:"slug"`
	Cluster    string `json:"cluster_id"`
	Visibility string `json:"visibility"`
	Provider   struct {
		Settings struct {
			Forks bool `json:"build_pull_request_forks"`
		} `json:"settings"`
	} `json:"provider"`
}

func (b Buildkite) pipelines(ctx context.Context) ([]buildkitePipeline, error) {
	cluster, err := b.find(ctx)
	if err != nil {
		return nil, err
	}
	all, err := pages[buildkitePipeline](ctx, b.service, b.at("/pipelines"), pageSize)
	return slices.DeleteFunc(all, func(p buildkitePipeline) bool { return p.Cluster != cluster.ID }), err
}

// Usable also reads the agents and what waits, which tells whether the token may.
func (b Buildkite) Usable(ctx context.Context, c Connection) error {
	open, err := b.Open(ctx, c)
	if err != nil {
		return err
	}
	if open != "" {
		return exitcode.New(exitcode.Usage, "%s", open)
	}
	if _, err = b.Runners(ctx, c); err != nil {
		return err
	}
	_, err = b.Queued(ctx, c)
	return err
}

// Open refuses a cluster with a pipeline that builds what strangers send.
func (b Buildkite) Open(ctx context.Context, _ Connection) (string, error) {
	all, err := b.pipelines(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range all {
		switch {
		case p.Provider.Settings.Forks:
			return "the pipeline " + report.Plain(p.Slug) + " builds pull requests from forks, so people you did not invite could run code on this computer; turn that off in its settings", nil
		case p.Visibility == "public":
			return "the pipeline " + report.Plain(p.Slug) + " is public, so anyone can read what your runners print; make it private", nil
		}
	}
	return "", nil
}

// Repos lists the pipelines of the cluster.
func (b Buildkite) Repos(ctx context.Context, _ Connection) ([]string, error) {
	all, err := b.pipelines(ctx)
	out := []string{}
	for _, p := range all {
		out = append(out, report.Plain(p.Slug))
	}
	return out, err
}

type buildkiteAgent struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	State    string    `json:"connection_state"`
	OS       string    `json:"os_id"`
	Arch     string    `json:"arch"`
	Tags     []string  `json:"meta_data"`
	Job      *struct{} `json:"job"`
	Finished string    `json:"last_job_finished_at"`
}

func (b Buildkite) agents(ctx context.Context) ([]buildkiteAgent, error) {
	return pages[buildkiteAgent](ctx, b.service, b.at("/agents"), pageSize)
}

// Runners lists the agents of the organisation: Buildkite does not say of which cluster one is.
func (b Buildkite) Runners(ctx context.Context, _ Connection) ([]Runner, error) {
	all, err := b.agents(ctx)
	if err != nil {
		return nil, err
	}
	out := []Runner{}
	for _, a := range all {
		r := Runner{ID: nameID(a.Name), Name: report.Plain(a.Name), OS: report.Plain(strings.Trim(a.OS+"/"+a.Arch, "/")), Status: "offline", Busy: a.Job != nil, Labels: []string{}}
		if a.State == "connected" {
			r.Status = "online"
		}
		for _, t := range a.Tags {
			r.Labels = append(r.Labels, report.Plain(t))
		}
		r.Ours = strings.HasPrefix(r.Name, prefix)
		out = append(out, r)
	}
	return out, nil
}

// agentTokenLife is how long a clone may take to start its agent. One that is connected
// keeps its connection after that.
const agentTokenLife = time.Hour

// Register makes a token that connects agents to the pool's queue and to no other, and
// returns what the agent starts with, a line each: that token, its name and its tags.
func (b Buildkite) Register(ctx context.Context, _ Connection, name string, labels []string) (int64, string, error) {
	cluster, err := b.find(ctx)
	if err != nil {
		return 0, "", err
	}
	queues, err := pages[struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}](ctx, b.service, b.at("/clusters/"+url.PathEscape(cluster.ID)+"/queues"), pageSize)
	if err != nil {
		return 0, "", err
	}
	want, queue := queueOf(labels), ""
	for _, q := range queues {
		if q.Key == want {
			queue = q.ID
		}
	}
	if queue == "" {
		return 0, "", exitcode.New(exitcode.ConfigError, "the cluster %s has no queue %q; make it in Buildkite, or change the pool's label queue=%s", b.cluster, want, want)
	}
	var got struct {
		Token string `json:"token"`
	}
	if _, err := b.send(ctx, http.MethodPost, b.at("/clusters/"+url.PathEscape(cluster.ID)+"/tokens"), map[string]any{
		"description": name, "expires_at": time.Now().Add(agentTokenLife).UTC().Format(time.RFC3339), "allow_all_queues": false, "allowed_queue_ids": []string{queue},
	}, &got); err != nil {
		return 0, "", err
	}
	if !buildkiteTokenRe.MatchString(got.Token) {
		return nameID(name), "", exitcode.New(exitcode.Environment, "Buildkite sent no token for %s", name)
	}
	return nameID(name), strings.Join([]string{got.Token, name, strings.Join(labels, ",")}, "\n"), nil
}

// queueOf is the queue among a pool's labels, which has to have one.
func queueOf(labels []string) string {
	for _, l := range labels {
		if q, ok := strings.CutPrefix(l, "queue="); ok {
			return q
		}
	}
	return ""
}

func (b Buildkite) agent(ctx context.Context, id int64) (buildkiteAgent, bool, error) {
	all, err := b.agents(ctx)
	if err != nil {
		return buildkiteAgent{}, false, err
	}
	i := slices.IndexFunc(all, func(a buildkiteAgent) bool { return nameID(a.Name) == id })
	if i < 0 {
		return buildkiteAgent{}, false, nil
	}
	return all[i], true, nil
}

// Unused asks whether the agent ever finished a job.
func (b Buildkite) Unused(ctx context.Context, id int64) (bool, error) {
	a, there, err := b.agent(ctx, id)
	return there && a.Job == nil && a.Finished == "", err
}

// Remove tells the agent to stop, after which it gets no job, and then looks whether it got
// one before that.
func (b Buildkite) Remove(ctx context.Context, _ Connection, id int64) (bool, error) {
	a, there, err := b.agent(ctx, id)
	if err != nil || a.Job != nil {
		return false, err
	}
	if there {
		at := b.at("/agents/" + url.PathEscape(a.ID))
		// 400 says that it is not connected any more.
		if code, err := b.send(ctx, http.MethodPut, at+"/stop", map[string]any{"force": false}, nil); err != nil && code != http.StatusBadRequest && code != http.StatusNotFound {
			return false, err
		}
		var now buildkiteAgent
		if code, err := b.send(ctx, http.MethodGet, at, nil, &now); err != nil && code != http.StatusNotFound {
			return false, err
		}
		if now.Job != nil {
			return false, nil
		}
	}
	return true, b.revoke(ctx, id)
}

// revoke removes the token that was made for a runner.
func (b Buildkite) revoke(ctx context.Context, id int64) error {
	cluster, err := b.find(ctx)
	if err != nil {
		return err
	}
	at := b.at("/clusters/" + url.PathEscape(cluster.ID) + "/tokens")
	tokens, err := pages[struct {
		ID    string `json:"id"`
		About string `json:"description"`
	}](ctx, b.service, at, pageSize)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if strings.HasPrefix(t.About, prefix) && nameID(t.About) == id {
			if code, err := b.send(ctx, http.MethodDelete, at+"/"+url.PathEscape(t.ID), nil, nil); err != nil && code != http.StatusNotFound {
				return err
			}
		}
	}
	return nil
}

// Queued reads the jobs that wait in the cluster. One that names no queue is for the
// cluster's default one.
func (b Buildkite) Queued(ctx context.Context, _ Connection) (Queue, error) {
	out := Queue{Asked: 2}
	cluster, err := b.find(ctx)
	if err != nil {
		return out, err
	}
	usual := "default"
	if cluster.Queue != "" {
		var q struct {
			Key string `json:"key"`
		}
		out.Asked++
		if err := b.get(ctx, b.at("/clusters/"+url.PathEscape(cluster.ID)+"/queues/"+url.PathEscape(cluster.Queue)), &q); err != nil {
			return out, err
		}
		usual = cmp.Or(q.Key, usual)
	}
	builds, err := pages[struct {
		Jobs []struct {
			Type    string   `json:"type"`
			State   string   `json:"state"`
			Cluster string   `json:"cluster_id"`
			Rules   []string `json:"agent_query_rules"`
		} `json:"jobs"`
	}](ctx, b.service, b.at("/builds?state[]=scheduled&state[]=running&state[]=failing&exclude_pipeline=true"), 30) // each has all its jobs
	if err != nil {
		return out, err
	}
	for _, build := range builds {
		for _, j := range build.Jobs {
			if j.Type != "script" || j.State != "scheduled" || j.Cluster != "" && j.Cluster != cluster.ID {
				continue
			}
			wants := []string{}
			for _, r := range j.Rules {
				if r != "*" {
					wants = append(wants, report.Plain(r))
				}
			}
			if queueOf(wants) == "" {
				wants = append(wants, "queue="+usual)
			}
			out.Jobs = append(out.Jobs, wants)
		}
	}
	return out, nil
}

// Waited is not asked: Buildkite shows it on the page of the job.
func (b Buildkite) Waited(context.Context, int64) (time.Duration, bool, error) { return 0, false, nil }

// Limit is Buildkite's own: 200 requests a minute for an organisation.
func (b Buildkite) Limit(context.Context) (int, error) { return 200 * 60, nil }
