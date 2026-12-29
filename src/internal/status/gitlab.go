package status

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/simtabi/probaci/src/internal/report"
)

const (
	gitLabHost = "gitlab.com"
	gitLabAPI  = "/api/v4"

	// GitLabCom is where gitlab.com answers.
	GitLabCom = "https://" + gitLabHost + gitLabAPI
)

// projectRe splits a remote like remoteRe, but GitLab's groups can be nested.
var projectRe = regexp.MustCompile(`^(?:[a-z+]+://)?(?:[^@/]+@)?([^:/@]+)(?::\d+/|[:/])([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)/?$`)

// IsGitLab reports whether remote is on gitlab.com, or apiURL is a GitLab server's.
func IsGitLab(remote, apiURL string) bool {
	m := projectRe.FindStringSubmatch(strings.TrimSpace(remote))
	return strings.HasSuffix(strings.TrimRight(apiURL, "/"), gitLabAPI) || apiURL == "" && m != nil && strings.EqualFold(m[1], gitLabHost)
}

// GitLab is one GitLab server.
type GitLab struct {
	BaseURL string // https://gitlab.com/api/v4
	Token   string
	HTTP    *http.Client
}

// NewGitLab returns the server that remote is on, and the project's path there. The
// token goes to gitlab.com, or to the server that apiURL names, and to no other.
func NewGitLab(remote, apiURL string) (GitLab, string, error) {
	g, project, err := gitLabProject(remote, apiURL)
	if err != nil {
		return g, "", err
	}
	if g.Token = os.Getenv("GITLAB_TOKEN"); g.Token == "" {
		return g, "", fmt.Errorf("no token for %s: set GITLAB_TOKEN to one with the api scope, or with read_api if it only reads logs", webHost(g.BaseURL))
	}
	return g, project, nil
}

// gitLabProject is NewGitLab without the token.
func gitLabProject(remote, apiURL string) (GitLab, string, error) {
	g := GitLab{BaseURL: strings.TrimRight(apiURL, "/")}
	if g.BaseURL == "" {
		g.BaseURL = GitLabCom
	}
	m := projectRe.FindStringSubmatch(strings.TrimSpace(remote))
	if m == nil {
		return g, "", errors.New("origin is not a GitLab remote")
	}
	u, err := url.Parse(g.BaseURL)
	if err != nil || !strings.EqualFold(u.Hostname(), m[1]) {
		return g, "", fmt.Errorf("origin is on %s, which is not the server of %s", m[1], g.BaseURL)
	}
	project := strings.TrimSuffix(m[2], ".git")
	for _, part := range strings.Split(project, "/") {
		if part == "." || part == ".." {
			return g, "", fmt.Errorf("%q is not a GitLab project", project)
		}
	}
	return g, project, nil
}

// Send posts p for sha. GitLab shows it as a job of the commit's newest pipeline, or of
// one it makes for it.
func (g GitLab) Send(ctx context.Context, project, sha string, p Payload) (int, error) {
	if !shaRe.MatchString(sha) {
		return 0, fmt.Errorf("%q is not a commit SHA", sha)
	}
	switch p.State { // GitLab's own words
	case "failure":
		p.State = "failed"
	case "error":
		p.State = "canceled"
	}
	b, err := json.Marshal(p)
	if err != nil {
		return 0, err
	}
	body, status, err := g.Call(ctx, http.MethodPost, "/projects/"+url.PathEscape(project)+"/statuses/"+sha, bytes.NewReader(b), 4096)
	if err != nil {
		return status, err
	}
	text := strings.TrimSpace(report.Plain(string(body)))
	switch {
	case status == http.StatusCreated:
		return status, nil
	case status == http.StatusNotFound && (strings.Contains(text, "Commit Not Found") || strings.Contains(text, "References for commit Not Found")):
		return status, fmt.Errorf("GitLab does not have this commit yet; %w", ErrNotPushed)
	}
	return status, fmt.Errorf("GitLab answered %d: %s", status, text)
}

var (
	// A job's log marks its foldable sections in the text.
	sectionRe = regexp.MustCompile(`section_(?:start|end):\d+:[^\r\n]*(?:\r(?:\x1b\[0K)?)?`)
	// Newer runners put a time and a stream before each line: 2026-01-02T03:04:05.678901Z 01O
	traceStamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT[\d:.]+Z \d\d[OE][+ ]?`)
)

type glPipeline struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Status string `json:"status"`
	URL    string `json:"web_url"`
}

// glBridge is a job that starts another pipeline.
type glBridge struct {
	Name     string `json:"name"`
	Stage    string `json:"stage"`
	Status   string `json:"status"`
	Reason   string `json:"failure_reason"`
	Allowed  bool   `json:"allow_failure"`
	URL      string `json:"web_url"`
	Pipeline struct {
		Project int64 `json:"project_id"`
	} `json:"pipeline"`
	Child *struct {
		glPipeline
		Project int64 `json:"project_id"`
	} `json:"downstream_pipeline"`
}

const (
	maxDepth    = 3  // of child pipelines; GitLab itself allows 2
	maxChildren = 50 // that are followed for one commit
)

type glJob struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Stage   string `json:"stage"`
	Status  string `json:"status"`
	Reason  string `json:"failure_reason"`
	Allowed bool   `json:"allow_failure"`
	URL     string `json:"web_url"`
}

// FailedLogs is Client.FailedLogs for the pipelines of a commit, or the one named, and for
// the child pipelines they start, of which GitLab's own list says nothing.
func (g GitLab) FailedLogs(ctx context.Context, project, sha string, pipeline int64, lines int, mask func(string) string) (*RemoteLogs, error) {
	clean := func(s string) string { return mask(report.Plain(s)) }
	var list []glPipeline
	if pipeline != 0 {
		var one glPipeline
		if err := g.get(ctx, project, fmt.Sprintf("/pipelines/%d", pipeline), &one); err != nil {
			return nil, err
		}
		list = append(list, one)
	} else {
		if !shaRe.MatchString(sha) {
			return nil, fmt.Errorf("%q is not a commit SHA", sha)
		}
		var err error
		if list, err = pages[glPipeline](ctx, g, project, "/pipelines?sha="+url.QueryEscape(sha)); err != nil {
			return nil, err
		}
	}
	out := &RemoteLogs{Runs: len(list), Failed: []RemoteRun{}}
	type started struct {
		glPipeline
		depth int
	}
	var todo []started
	for _, p := range list {
		todo = append(todo, started{p, 0})
	}
	asked, children := map[int64]bool{}, 0
	for len(todo) > 0 {
		p := todo[0]
		todo = todo[1:]
		name := p.Name
		if name == "" {
			name = "pipeline " + p.Source
		}
		var refused []RemoteJob // jobs that failed to start a pipeline
		if !asked[p.ID] && p.Status != "skipped" {
			asked[p.ID] = true
			bridges, err := pages[glBridge](ctx, g, project, fmt.Sprintf("/pipelines/%d/bridges", p.ID))
			if err != nil && !errors.Is(err, errNotThere) {
				return nil, err
			}
			var next []started
			for _, b := range bridges {
				switch {
				case b.Child == nil && b.Status == "failed":
					job := RemoteJob{Name: clean(b.Name), Conclusion: clean(b.Status), FailedStep: clean(b.Stage), URL: clean(b.URL), Log: []string{}, Note: "it could not start its pipeline"}
					if b.Reason != "" {
						job.Note += ": GitLab says " + clean(b.Reason)
					}
					if b.Allowed {
						job.Note += "; this job is allowed to fail"
					}
					refused = append(refused, job)
				case b.Child == nil || asked[b.Child.ID]:
				case b.Child.Project != b.Pipeline.Project:
					if b.Child.Status == "failed" {
						out.Notes = append(out.Notes, fmt.Sprintf("%s started a pipeline of another project, which failed and is not followed: %s", clean(b.Name), clean(b.Child.URL)))
					}
				case p.depth >= maxDepth || children >= maxChildren:
					out.Notes = append(out.Notes, fmt.Sprintf("the child pipeline of %s is not followed; ask for it with --run %d", clean(b.Name), b.Child.ID))
				default:
					children++
					child := started{b.Child.glPipeline, p.depth + 1}
					child.Name = name + " > " + b.Name
					next = append(next, child)
				}
			}
			out.Runs += len(next)
			todo = append(next, todo...) // so that a child comes right after its parent
		}
		switch p.Status {
		case "failed":
		case "success", "canceled", "skipped", "manual":
			if len(refused) == 0 {
				continue
			}
		default: // created, pending, running and the like
			out.Unfinished++
			continue
		}
		run := RemoteRun{ID: p.ID, Name: clean(name), Conclusion: clean(p.Status), URL: clean(p.URL), Jobs: refused}
		if refused == nil {
			run.Jobs = []RemoteJob{}
		}
		jobs, err := pages[glJob](ctx, g, project, fmt.Sprintf("/pipelines/%d/jobs?scope%%5B%%5D=failed", p.ID))
		if err != nil {
			return nil, err
		}
		if len(jobs)+len(refused) == 0 {
			run.Note = "GitLab lists no failed job; the pipeline's page says why (often an invalid .gitlab-ci.yml or a failed child pipeline)"
		}
		for _, j := range jobs {
			job := RemoteJob{Name: clean(j.Name), Conclusion: clean(j.Status), FailedStep: clean(j.Stage), URL: clean(j.URL), Log: []string{}}
			var notes []string
			if j.Reason != "" && j.Reason != "script_failure" {
				notes = append(notes, "GitLab says "+clean(j.Reason))
			}
			if j.Allowed {
				notes = append(notes, "this job is allowed to fail")
			}
			body, status, err := g.fetch(ctx, project, fmt.Sprintf("/jobs/%d/trace", j.ID), maxLog)
			switch {
			case err != nil:
				return nil, err
			case status == http.StatusNotFound || status == http.StatusOK && len(body) == 0:
				notes = append(notes, "GitLab has no log for this job; it never started, or the log was erased")
			case status != http.StatusOK:
				return nil, fmt.Errorf("GitLab answered %d for the log of job %d", status, j.ID)
			default:
				job.Log, job.Truncated = end(clean(sectionRe.ReplaceAllString(string(body), "")), lines, traceStamp)
			}
			job.Note = strings.Join(notes, "; ")
			run.Jobs = append(run.Jobs, job)
		}
		out.Failed = append(out.Failed, run)
	}
	return out, nil
}

// pages reads every page of a list.
func pages[T any](ctx context.Context, g GitLab, project, path string) ([]T, error) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	var out []T
	for page := 1; ; page++ {
		var some []T
		if err := g.get(ctx, project, fmt.Sprintf("%s%sper_page=%d&page=%d", path, sep, perPage, page), &some); err != nil {
			return nil, err
		}
		if out = append(out, some...); len(some) < perPage {
			return out, nil
		}
	}
}

// errNotThere is what an address that a server does not have comes to.
var errNotThere = errors.New("GitLab does not have this")

func (g GitLab) get(ctx context.Context, project, path string, into any) error {
	body, status, err := g.fetch(ctx, project, path, maxAnswer)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		msg := strings.TrimSpace(report.Plain(string(body)))
		err := fmt.Errorf("GitLab answered %d: %s", status, msg[:min(len(msg), 4096)])
		if status == http.StatusNotFound {
			err = fmt.Errorf("%w; %w", err, errNotThere)
		}
		return err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("GitLab's answer is not readable: %w", err)
	}
	return nil
}

func (g GitLab) fetch(ctx context.Context, project, path string, limit int) ([]byte, int, error) {
	return g.Call(ctx, http.MethodGet, "/projects/"+url.PathEscape(project)+path, nil, limit)
}

// Call sends one request, whose body is JSON, and returns the answer and its status. Of
// an answer longer than limit it keeps the end.
func (g GitLab) Call(ctx context.Context, method, path string, body io.Reader, limit int) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, g.BaseURL+path, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+g.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return call(g.HTTP, req, limit)
}
