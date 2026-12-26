package fleet

import (
	"context"
	"slices"
	"strings"

	"github.com/simtabi/probaci/src/internal/exitcode"
)

// Platform is a server that hands out jobs: GitHub, GitLab, Gitea, Forgejo or
// Woodpecker.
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
	// Queued returns the labels of each job that waits, and how many requests that took.
	Queued(ctx context.Context, c Connection) (jobs [][]string, asked int, err error)
	// Limit is how many requests the token may send in an hour, or 0 where there is no limit.
	Limit(ctx context.Context) (int, error)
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
