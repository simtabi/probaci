package fleet

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
)

// Azure asks Azure DevOps about the agents of one agent pool.
type Azure struct {
	service
	org, pool string
	token     string // agents register with it, so it goes into the clone, and out before a job
}

func newAzure(c Connection, token string) Azure {
	org, pool := c.parts()
	return Azure{service{site: "Azure Pipelines", baseURL: strings.TrimRight(c.API, "/") + "/" + url.PathEscape(org), auth: basic("", token), why: map[int]string{
		http.StatusForbidden: ": the token needs the scopes Agent Pools (read and manage), Build (read) and Project and Team (read), and its owner has to administer the pool",
	}}, org, pool, token}
}

const azureVersion = "api-version=7.1"

type azureList[T any] struct {
	Value []T `json:"value"`
}

// find is the number of the pool.
func (a Azure) find(ctx context.Context) (int64, error) {
	var got azureList[struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Hosted bool   `json:"isHosted"`
	}]
	if err := a.get(ctx, "/_apis/distributedtask/pools?"+azureVersion, &got); err != nil {
		return 0, err
	}
	for _, p := range got.Value {
		if strings.EqualFold(p.Name, a.pool) {
			if p.Hosted {
				return 0, exitcode.New(exitcode.Usage, "%s is a pool of Microsoft's own machines; make a self-hosted one in the settings of the organisation", a.pool)
			}
			return p.ID, nil
		}
	}
	return 0, exitcode.New(exitcode.Environment, "Azure Pipelines has no agent pool %q in %s, or the token cannot see it", a.pool, a.org)
}

type azureProject struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Visibility string `json:"visibility"`
}

func (a Azure) projects(ctx context.Context) ([]azureProject, error) {
	var got azureList[azureProject]
	err := a.get(ctx, "/_apis/projects?$top=1000&"+azureVersion, &got)
	return got.Value, err
}

// Usable also reads the pool, what waits for it and its agents, which tells whether the token may.
func (a Azure) Usable(ctx context.Context, c Connection) error {
	open, err := a.Open(ctx, c)
	if err != nil {
		return err
	}
	if open != "" {
		return exitcode.New(exitcode.Usage, "%s", open)
	}
	if _, err = a.Runners(ctx, c); err != nil {
		return err
	}
	_, err = a.Queued(ctx, c)
	return err
}

// Open refuses an organisation with a public project, or with a pipeline that builds pull
// requests from forks: any of its projects may be allowed to use the pool.
func (a Azure) Open(ctx context.Context, _ Connection) (string, error) {
	all, err := a.projects(ctx)
	if err != nil {
		return "", err
	}
	const why = ", so people you did not invite could run code on this computer"
	for _, p := range all {
		if p.Visibility == "public" {
			return "the project " + report.Plain(p.Name) + " is public" + why + "; make it private", nil
		}
		var got azureList[struct {
			Name     string `json:"name"`
			Triggers []struct {
				Forks struct {
					Enabled bool `json:"enabled"`
				} `json:"forks"`
			} `json:"triggers"`
		}]
		if err := a.get(ctx, "/"+url.PathEscape(p.ID)+"/_apis/build/definitions?includeAllProperties=true&$top=5000&"+azureVersion, &got); err != nil {
			return "", err
		}
		for _, d := range got.Value {
			for _, t := range d.Triggers {
				if t.Forks.Enabled {
					return "the pipeline " + report.Plain(d.Name) + " of " + report.Plain(p.Name) + " builds pull requests from forks" + why + "; turn that off in its triggers", nil
				}
			}
		}
	}
	return "", nil
}

// Repos lists the projects of the organisation.
func (a Azure) Repos(ctx context.Context, _ Connection) ([]string, error) {
	all, err := a.projects(ctx)
	out := []string{}
	for _, p := range all {
		out = append(out, report.Plain(p.Name))
	}
	return out, err
}

type azureAgent struct {
	ID       int64             `json:"id"`
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	OS       string            `json:"osDescription"`
	Enabled  bool              `json:"enabled"`
	Status   string            `json:"status"`
	Labels   map[string]string `json:"userCapabilities"`
	Assigned *struct{}         `json:"assignedRequest"`
	Last     *struct{}         `json:"lastCompletedRequest"`
}

func (a Azure) agents(ctx context.Context) (string, []azureAgent, error) {
	pool, err := a.find(ctx)
	if err != nil {
		return "", nil, err
	}
	at := fmt.Sprintf("/_apis/distributedtask/pools/%d/agents", pool)
	var got azureList[azureAgent]
	err = a.get(ctx, at+"?includeCapabilities=true&includeAssignedRequest=true&includeLastCompletedRequest=true&"+azureVersion, &got)
	return at, got.Value, err
}

// Runners lists the agents of the pool.
func (a Azure) Runners(ctx context.Context, _ Connection) ([]Runner, error) {
	_, all, err := a.agents(ctx)
	if err != nil {
		return nil, err
	}
	out := []Runner{}
	for _, g := range all {
		r := Runner{ID: nameID(g.Name), Name: report.Plain(g.Name), OS: report.Plain(g.OS), Status: "offline", Busy: g.Assigned != nil, Paused: !g.Enabled, Labels: pairs(g.Labels)}
		if g.Status == "online" {
			r.Status = "online"
		}
		r.Ours = strings.HasPrefix(r.Name, prefix)
		out = append(out, r)
	}
	return out, nil
}

// Register returns what an agent registers itself with, a line each: the address of the
// organisation, the token, the pool, its name and its labels. Azure has no token for one agent.
func (a Azure) Register(ctx context.Context, _ Connection, name string, labels []string) (int64, string, error) {
	if _, err := a.find(ctx); err != nil {
		return 0, "", err
	}
	return nameID(name), strings.Join([]string{a.baseURL, a.token, a.pool, name, strings.Join(labels, ",")}, "\n"), nil
}

func (a Azure) agent(ctx context.Context, id int64) (string, azureAgent, bool, error) {
	at, all, err := a.agents(ctx)
	if err != nil {
		return "", azureAgent{}, false, err
	}
	i := slices.IndexFunc(all, func(g azureAgent) bool { return nameID(g.Name) == id })
	if i < 0 {
		return at, azureAgent{}, false, nil
	}
	return at, all[i], true, nil
}

// Unused asks whether the agent ever finished a job.
func (a Azure) Unused(ctx context.Context, id int64) (bool, error) {
	_, g, there, err := a.agent(ctx, id)
	return there && g.Assigned == nil && g.Last == nil, err
}

// Remove first turns the agent off, after which it gets no job, and then looks whether it
// got one before that.
func (a Azure) Remove(ctx context.Context, _ Connection, id int64) (bool, error) {
	at, g, there, err := a.agent(ctx, id)
	if err != nil || !there {
		return err == nil, err
	}
	one := fmt.Sprintf("%s/%d", at, g.ID)
	code, err := a.send(ctx, http.MethodPatch, one+"?"+azureVersion, map[string]any{"id": g.ID, "name": g.Name, "version": g.Version, "enabled": false}, nil)
	if code == http.StatusNotFound {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if _, g, there, err = a.agent(ctx, id); err != nil || there && g.Assigned != nil {
		return false, err
	}
	if code, err = a.send(ctx, http.MethodDelete, one+"?"+azureVersion, nil, nil); code == http.StatusNotFound {
		err = nil
	}
	return err == nil, err
}

// Queued reads what waits for the pool. What a job demands is written as a pool's labels are.
func (a Azure) Queued(ctx context.Context, _ Connection) (Queue, error) {
	out := Queue{Asked: 1}
	pool, err := a.find(ctx)
	if err != nil {
		return out, err
	}
	out.Asked = 2
	var got azureList[struct {
		Result  *string   `json:"result"`
		Agent   *struct{} `json:"reservedAgent"`
		Demands []string  `json:"demands"`
	}]
	if err := a.get(ctx, fmt.Sprintf("/_apis/distributedtask/pools/%d/jobrequests?%s", pool, azureVersion), &got); err != nil {
		return out, err
	}
	for _, r := range got.Value {
		if r.Result != nil || r.Agent != nil {
			continue
		}
		wants := []string{}
		for _, d := range r.Demands {
			name, value, equals := strings.Cut(d, " -equals ")
			switch {
			case strings.HasPrefix(d, "Agent.Version "): // the agent brings itself up to date
			case equals:
				wants = append(wants, report.Plain(name+"="+value))
			default:
				wants = append(wants, report.Plain(d))
			}
		}
		out.Jobs = append(out.Jobs, wants)
	}
	return out, nil
}

// Waited is not asked: Azure shows it on the page of the run.
func (a Azure) Waited(context.Context, int64) (time.Duration, bool, error) { return 0, false, nil }

// Limit is 0: Azure slows a busy token down, and has no number of requests.
func (a Azure) Limit(context.Context) (int, error) { return 0, nil }
