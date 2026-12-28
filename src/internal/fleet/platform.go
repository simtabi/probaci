package fleet

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
)

// Platform is a service that hands out jobs.
type Platform interface {
	// Usable says why the runners of this computer cannot serve the place: the token has
	// no right to manage them, or strangers could send jobs.
	Usable(ctx context.Context, c Connection) error
	// Open says why anyone could run code on this computer through the place, or "".
	Open(ctx context.Context, c Connection) (string, error)
	// Runners lists every runner registered at the place, ours and others.
	Runners(ctx context.Context, c Connection) ([]Runner, error)
	// Register makes a runner for one job, and returns its number and what it starts
	// with, which is a secret.
	Register(ctx context.Context, c Connection, name string, labels []string) (int64, string, error)
	// Unused reports whether a runner that has ended, and is still listed, never had a job.
	Unused(ctx context.Context, id int64) (bool, error)
	// Remove removes a runner. It reports false for one that has a job, which it keeps. One
	// that is already gone counts as removed.
	Remove(ctx context.Context, c Connection, id int64) (bool, error)
	// Repos lists the repositories or projects that a runner of the place can serve.
	Repos(ctx context.Context, c Connection) ([]string, error)
	// Queued reads the jobs that wait. What it asked is said after a failure too.
	Queued(ctx context.Context, c Connection) (Queue, error)
	// Waited is how long the job of a runner that has ended had waited for it, or false
	// where the platform is not asked for that.
	Waited(ctx context.Context, id int64) (time.Duration, bool, error)
	// Limit is how many requests the token may send in an hour, or 0 where there is no limit.
	Limit(ctx context.Context) (int, error)
}

// Queue is what one look at the jobs of a place found.
type Queue struct {
	Jobs   [][]string               // the labels of each job that waits
	Asked  int                      // how many requests that took
	Waited map[string]time.Duration // how long jobs that have begun had waited, by runner; GitHub only
}

// On is the platform of a connection.
func On(c Connection) (Platform, error) {
	token, err := c.Secret()
	if err != nil {
		return nil, err
	}
	switch c.Platform {
	case "github":
		return GitHub{BaseURL: c.API, Token: token}, nil
	case "gitlab":
		return GitLab{BaseURL: c.server(), Token: token}, nil
	case "gitea", "forgejo":
		return Forge{BaseURL: strings.TrimRight(c.API, "/"), Token: token, Forgejo: c.Platform == "forgejo"}, nil
	case "woodpecker":
		return Woodpecker{BaseURL: strings.TrimRight(c.API, "/"), Token: token}, nil
	case "buildkite":
		return newBuildkite(c, token), nil
	case "azure":
		return newAzure(c, token), nil
	case "circleci":
		runner, err := c.secretAt(c.Runner)
		if err != nil {
			return nil, err
		}
		return newCircleCI(c, token, runner), nil
	}
	return nil, exitcode.New(exitcode.ConfigError, "%s: platform %q is not one probaci can use", c.Name, c.Platform) // checked when it was read
}

// Site is the platform's name for people.
func (c Connection) Site() string {
	switch c.Platform {
	case "gitlab":
		return "GitLab"
	case "gitea":
		return "Gitea"
	case "forgejo":
		return "Forgejo"
	case "woodpecker":
		return "Woodpecker"
	case "buildkite":
		return "Buildkite"
	case "azure":
		return "Azure Pipelines"
	case "circleci":
		return "CircleCI"
	}
	return "GitHub"
}

// PoolsOn lists the pools whose jobs come from one of the platforms.
func (s *Setup) PoolsOn(platforms ...string) []Pool {
	var out []Pool
	for _, p := range s.Pools {
		if c, ok := s.Connection(p.On); ok && slices.Contains(platforms, c.Platform) {
			out = append(out, p)
		}
	}
	return out
}
