package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/status"
)

// prefix begins the name of every runner local-ci registers.
const prefix = "lci-"

// Runner is one registered at the platform.
type Runner struct {
	ID     int64    `json:"id"`
	Name   string   `json:"name"`
	OS     string   `json:"os"`
	Status string   `json:"status"` // online | offline
	Busy   bool     `json:"busy"`
	Labels []string `json:"labels"`
	Ours   bool     `json:"ours"` // local-ci registered it
}

// GitHub asks GitHub about runners.
type GitHub struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// OnGitHub is the client for a connection.
func OnGitHub(c Connection) (GitHub, error) {
	token, err := c.Secret()
	return GitHub{BaseURL: c.API, Token: token}, err
}

const answerLimit = 4 << 20

func (g GitHub) get(ctx context.Context, path string, into any) error {
	body, code, err := status.Client{BaseURL: g.BaseURL, Token: g.Token, HTTP: g.HTTP}.Call(ctx, http.MethodGet, path, nil, answerLimit)
	if err != nil {
		return exitcode.New(exitcode.Environment, "GitHub cannot be reached: %v", err)
	}
	if code == http.StatusOK {
		if err := json.Unmarshal(body, into); err != nil {
			return exitcode.New(exitcode.Environment, "GitHub's answer to %s cannot be read: %v", path, err)
		}
		return nil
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
	return exitcode.New(exitcode.Environment, "GitHub answered %d for %s%s", code, path, why)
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
	if c.Org != "" {
		var group struct {
			Public bool `json:"allows_public_repositories"`
		}
		if err := g.get(ctx, c.path()+"/actions/runner-groups/1", &group); err != nil {
			return err
		}
		if group.Public {
			return exitcode.New(exitcode.Usage, "the default runner group of %s serves public repositories, where anyone could run code on this computer; turn that off in the organisation's Actions settings", c.Org)
		}
	} else {
		var repo struct {
			Private bool `json:"private"`
		}
		if err := g.get(ctx, c.path(), &repo); err != nil {
			return err
		}
		if !repo.Private {
			return exitcode.New(exitcode.Usage, "%s is public, so anyone could run code on this computer with a pull request; use GitHub's runners there, which are free for it", c.Repo)
		}
	}
	_, err := g.Runners(ctx, c)
	return err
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
