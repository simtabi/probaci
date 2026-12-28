package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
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

// Woodpecker asks a Woodpecker server about its agents, which is its word for runners. An
// agent belongs to an organisation; one for a single repository has that as a filter,
// which the server applies.
type Woodpecker struct {
	BaseURL string // https://HOST/api
	Token   string // of an admin of the server: nobody else may see what waits
	HTTP    *http.Client
}

// agentHeard is how long ago an agent that runs can have been heard of. It reports every
// ten seconds; the rest is for clocks that differ.
const agentHeard = 2 * time.Minute

// agentTokenRe is what an agent's token may hold, so that it fits in the file it goes into.
var agentTokenRe = regexp.MustCompile(`^[A-Z2-7]{10,200}=*$`)

// send returns the server's status too, for the callers that expect one that is not a success.
func (w Woodpecker) send(ctx context.Context, method, path string, body, into any) (int, error) {
	var data io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		data = bytes.NewReader(raw)
	}
	got, code, err := status.GitLab{BaseURL: w.BaseURL, Token: w.Token, HTTP: w.HTTP}.Call(ctx, method, path, data, answerLimit)
	if err != nil {
		return 0, exitcode.New(exitcode.Environment, "Woodpecker cannot be reached: %v", err)
	}
	if code >= 200 && code < 300 {
		if into != nil {
			if err := json.Unmarshal(got, into); err != nil { // an address it does not know gets its web page
				return code, exitcode.New(exitcode.Environment, "Woodpecker's answer to %s cannot be read: %v", path, err)
			}
		}
		return code, nil
	}
	why := ""
	switch code {
	case http.StatusUnauthorized:
		why = ": the token is not accepted"
	case http.StatusForbidden:
		why = ": the token has to be of an admin of the server"
	case http.StatusNotFound:
		why = ": it does not exist, or the token cannot see it"
	}
	return code, exitcode.New(exitcode.Environment, "Woodpecker answered %d for %s%s", code, path, why)
}

func (w Woodpecker) get(ctx context.Context, path string, into any) error {
	_, err := w.send(ctx, http.MethodGet, path, nil, into)
	return err
}

type woodRepo struct {
	Name    string `json:"full_name"`
	Org     int64  `json:"org_id"`
	Private bool   `json:"private"`
	Active  bool   `json:"active"`
}

// place finds the organisation of a connection, and its repository when it is for one.
func (w Woodpecker) place(ctx context.Context, c Connection) (org int64, repo woodRepo, err error) {
	if c.Repo != "" {
		err = w.get(ctx, "/repos/lookup/"+c.Repo, &repo)
		return repo.Org, repo, err
	}
	var got struct {
		ID int64 `json:"id"`
	}
	err = w.get(ctx, "/orgs/lookup/"+url.PathEscape(c.Org), &got)
	return got.ID, repo, err
}

// Usable also reads what waits, which tells whether the token is an admin's.
func (w Woodpecker) Usable(ctx context.Context, c Connection) error {
	open, err := w.Open(ctx, c)
	if err != nil {
		return err
	}
	if open != "" {
		return exitcode.New(exitcode.Usage, "%s", open)
	}
	_, err = w.Runners(ctx, c)
	return err
}

// Open refuses a repository that others can see, also when it is one of an organisation's.
func (w Woodpecker) Open(ctx context.Context, c Connection) (string, error) {
	const why = "is not private, so people you did not invite could run code on this computer"
	org, repo, err := w.place(ctx, c)
	if err != nil {
		return "", err
	}
	if c.Repo != "" {
		if !repo.Private {
			return c.Repo + " " + why + "; only a private repository can use it", nil
		}
		return "", nil
	}
	repos, err := w.repos(ctx, org)
	if err != nil {
		return "", err
	}
	for _, r := range repos {
		if !r.Private {
			return report.Plain(r.Name) + " " + why + "; make it private, turn it off in Woodpecker, or connect one private repository", nil
		}
	}
	return "", nil
}

// repos lists the repositories of an organisation that Woodpecker runs workflows for.
func (w Woodpecker) repos(ctx context.Context, org int64) ([]woodRepo, error) {
	var out []woodRepo
	for page := 1; page <= 200; page++ {
		var got []woodRepo
		if err := w.get(ctx, fmt.Sprintf("/repos?active=true&perPage=50&page=%d", page), &got); err != nil {
			return nil, err
		}
		if len(got) == 0 {
			return out, nil
		}
		for _, r := range got {
			if r.Org == org && r.Active {
				out = append(out, r)
			}
		}
	}
	return nil, exitcode.New(exitcode.Environment, "the Woodpecker server has more repositories than probaci can look through; connect one repository")
}

// Repos lists the repositories of an organisation.
func (w Woodpecker) Repos(ctx context.Context, c Connection) ([]string, error) {
	if c.Org == "" {
		return []string{c.Repo}, nil
	}
	org, _, err := w.place(ctx, c)
	if err != nil {
		return nil, err
	}
	repos, err := w.repos(ctx, org)
	out := []string{}
	for _, r := range repos {
		out = append(out, report.Plain(r.Name))
	}
	return out, err
}

type woodTask struct {
	Labels map[string]string `json:"labels"`
	Agent  int64             `json:"agent_id"`
}

type woodQueue struct {
	Pending []woodTask `json:"pending"`
	Running []woodTask `json:"running"`
	Paused  bool       `json:"paused"`
}

func (w Woodpecker) queue(ctx context.Context) (q woodQueue, err error) {
	return q, w.get(ctx, "/queue/info", &q)
}

type woodAgent struct {
	ID       int64             `json:"id"`
	Name     string            `json:"name"`
	Platform string            `json:"platform"`
	Heard    int64             `json:"last_contact"`
	Worked   int64             `json:"last_work"`
	Off      bool              `json:"no_schedule"`
	Labels   map[string]string `json:"custom_labels"`
	Filters  map[string]string `json:"filters"`
}

// Runners lists the agents of the organisation, also those for its other repositories.
func (w Woodpecker) Runners(ctx context.Context, c Connection) ([]Runner, error) {
	org, _, err := w.place(ctx, c)
	if err != nil {
		return nil, err
	}
	q, err := w.queue(ctx)
	if err != nil {
		return nil, err
	}
	out := []Runner{}
	for page := 1; page <= 100; page++ {
		var got []woodAgent
		if err := w.get(ctx, fmt.Sprintf("/orgs/%d/agents?perPage=50&page=%d", org, page), &got); err != nil {
			return nil, fmt.Errorf("%w; the server has to let organisations have agents of their own (WOODPECKER_DISABLE_USER_AGENT_REGISTRATION is not set)", err)
		}
		for _, a := range got {
			one := Runner{ID: a.ID, Name: report.Plain(a.Name), OS: report.Plain(a.Platform), Status: "offline", Paused: a.Off, Labels: pairs(a.Labels),
				Busy: slices.ContainsFunc(q.Running, func(t woodTask) bool { return t.Agent == a.ID })}
			if time.Since(time.Unix(a.Heard, 0)).Abs() < agentHeard {
				one.Status = "online"
			}
			one.Ours = strings.HasPrefix(one.Name, prefix)
			out = append(out, one)
		}
		if len(got) == 0 {
			break
		}
	}
	return out, nil
}

// pairs writes labels as key=value, in order.
func pairs(labels map[string]string) []string {
	out := []string{}
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		out = append(out, report.Plain(k+"="+labels[k]))
	}
	return out
}

// Register makes an agent for this place only, and returns what it starts with, a line
// each: its token, the address it asks for work, its name and its labels.
func (w Woodpecker) Register(ctx context.Context, c Connection, name string, labels []string) (int64, string, error) {
	org, repo, err := w.place(ctx, c)
	if err != nil {
		return 0, "", err
	}
	filters := map[string]string{}
	if c.Repo != "" {
		filters["repo"] = repo.Name // as the server writes it, because it compares letter by letter
	}
	var got struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	if _, err := w.send(ctx, http.MethodPost, fmt.Sprintf("/orgs/%d/agents", org), map[string]any{"name": name, "filters": filters}, &got); err != nil {
		return 0, "", err
	}
	if got.ID == 0 || !agentTokenRe.MatchString(got.Token) {
		return got.ID, "", exitcode.New(exitcode.Environment, "Woodpecker registered %s but sent no token for it", name)
	}
	return got.ID, strings.Join([]string{got.Token, c.Agent, name, strings.Join(labels, ",")}, "\n"), nil
}

// Unused asks whether the agent ever worked: Woodpecker lists one until it is removed.
func (w Woodpecker) Unused(ctx context.Context, id int64) (bool, error) {
	var a woodAgent
	err := w.get(ctx, fmt.Sprintf("/agents/%d", id), &a)
	return err == nil && a.Worked == 0, err
}

// Remove first turns the agent off, after which it gets no work. The server itself
// refuses to remove one that has some.
func (w Woodpecker) Remove(ctx context.Context, _ Connection, id int64) (bool, error) {
	at := fmt.Sprintf("/agents/%d", id)
	var a woodAgent
	code, err := w.send(ctx, http.MethodGet, at, nil, &a)
	if code == http.StatusNotFound {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	// A change sets all three, so the name and the filters are sent as they are.
	code, err = w.send(ctx, http.MethodPatch, at, map[string]any{"name": a.Name, "filters": a.Filters, "no_schedule": true}, nil)
	if err == nil {
		code, err = w.send(ctx, http.MethodDelete, at, nil, nil)
	}
	switch code {
	case http.StatusNotFound:
		return true, nil
	case http.StatusConflict:
		return false, nil
	}
	return err == nil, err
}

// Queued asks once for the whole server and keeps what is for the place. The labels that
// the server itself puts on a workflow are left out.
func (w Woodpecker) Queued(ctx context.Context, c Connection) (Queue, error) {
	out := Queue{Asked: 1}
	org, _, err := w.place(ctx, c)
	if err != nil {
		return out, err
	}
	out.Asked = 2
	q, err := w.queue(ctx)
	if err != nil || q.Paused {
		return out, err
	}
	for _, t := range q.Pending {
		if t.Labels["org-id"] != fmt.Sprint(org) || c.Repo != "" && !strings.EqualFold(t.Labels["repo"], c.Repo) {
			continue
		}
		wants := maps.Clone(t.Labels)
		maps.DeleteFunc(wants, func(k, v string) bool {
			return v == "" || k == "org-id" || k == "repo" || strings.HasPrefix(k, "woodpecker-ci.org")
		})
		out.Jobs = append(out.Jobs, pairs(wants))
	}
	return out, nil
}

// Waited is not known here.
func (w Woodpecker) Waited(context.Context, int64) (time.Duration, bool, error) { return 0, false, nil }

// Limit is 0: the server does not limit the requests of a token.
func (w Woodpecker) Limit(context.Context) (int, error) { return 0, nil }

// ownLabels are those that an agent, or the server, sets by itself.
var ownLabels = []string{"backend", "hostname", "org-id", "platform", "repo"}

// offers is what a job can ask of a pool's runners: its labels, and in Woodpecker and Azure
// also what the agent says of itself.
func (c Connection) offers(p Pool) []string {
	if c.Platform != "woodpecker" && c.Platform != "azure" {
		return p.Labels
	}
	image, _, _ := FindImage(p.Base()) // CheckBase says what is wrong with it before a clone starts
	if c.Platform == "azure" {
		out := []string{"Agent.OS=" + map[string]string{"linux": "Linux", "macos": "Darwin", "windows": "Windows_NT"}[image.Runs()], "Agent.OSArchitecture=" + strings.ToUpper(image.Processor)}
		for _, l := range p.Labels {
			if name, _, pair := strings.Cut(l, "="); pair {
				out = append(out, name) // a job may demand only that there is one
			}
			out = append(out, l)
		}
		return out
	}
	system, backend := image.Runs(), "docker"
	if system == "macos" {
		system, backend = "darwin", "local"
	}
	processor := image.Processor
	if processor == "x64" {
		processor = "amd64"
	}
	return append(slices.Clone(p.Labels), "backend="+backend, "platform="+system+"/"+processor)
}
