package status

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/report"
)

// RemoteRun is a hosted workflow run that did not succeed.
type RemoteRun struct {
	ID         int64       `json:"id"`
	Name       string      `json:"name"`
	Conclusion string      `json:"conclusion"`
	URL        string      `json:"url"`
	Jobs       []RemoteJob `json:"jobs"`
	Note       string      `json:"note,omitempty"`
}

// RemoteJob is one of its failed jobs, with the end of its log.
type RemoteJob struct {
	Name       string   `json:"name"`
	Conclusion string   `json:"conclusion"`
	FailedStep string   `json:"failed_step,omitempty"`
	URL        string   `json:"url"`
	Log        []string `json:"log"`
	Truncated  bool     `json:"truncated,omitempty"` // the log is longer than what is shown
	Note       string   `json:"note,omitempty"`
}

const (
	maxAnswer = 8 << 20 // an API answer
	maxLog    = 32 << 20
)

var stamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT[\d:.]+Z ?`)

func bad(conclusion string) bool {
	switch conclusion {
	case "", "success", "skipped", "neutral", "cancelled":
		return false
	}
	return true
}

// RemoteLogs is what GitHub says about the workflow runs of a commit.
type RemoteLogs struct {
	Runs       int         `json:"runs"`       // all of them
	Unfinished int         `json:"unfinished"` // queued or still going: neither passed nor failed
	Failed     []RemoteRun `json:"failed_runs"`
	Notes      []string    `json:"notes,omitempty"` // pipelines that were not followed
}

// perPage is the most GitHub returns at once.
const perPage = 100

type apiJob struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
	Steps      []struct {
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
	} `json:"steps"`
}

// FailedLogs returns the runs that failed for sha, or the one run named, with the
// last lines of each failed job's log. The logs are somebody else's text: control
// characters are removed and then mask is applied, in that order, so an escape
// sequence inside a secret does not hide it.
func (c Client) FailedLogs(ctx context.Context, repo, sha string, run int64, lines int, mask func(string) string) (*RemoteLogs, error) {
	clean := func(s string) string { return mask(report.Plain(s)) }
	type apiRun struct {
		ID         int64  `json:"id"`
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
		URL        string `json:"html_url"`
	}
	var runs []apiRun
	if run != 0 {
		var one apiRun
		if err := c.get(ctx, repo, fmt.Sprintf("/actions/runs/%d", run), &one); err != nil {
			return nil, err
		}
		runs = append(runs, one)
	} else {
		if !shaRe.MatchString(sha) {
			return nil, fmt.Errorf("%q is not a commit SHA", sha)
		}
		for page := 1; ; page++ {
			var list struct {
				Runs []apiRun `json:"workflow_runs"`
			}
			if err := c.get(ctx, repo, fmt.Sprintf("/actions/runs?per_page=%d&page=%d&head_sha=%s", perPage, page, url.QueryEscape(sha)), &list); err != nil {
				return nil, err
			}
			if runs = append(runs, list.Runs...); len(list.Runs) < perPage {
				break
			}
		}
	}
	out := &RemoteLogs{Runs: len(runs), Failed: []RemoteRun{}}
	for _, r := range runs {
		if r.Conclusion == "" {
			out.Unfinished++
		}
		if !bad(r.Conclusion) {
			continue
		}
		rr := RemoteRun{ID: r.ID, Name: clean(r.Name), Conclusion: clean(r.Conclusion), URL: clean(r.URL), Jobs: []RemoteJob{}}
		var jobs []apiJob
		for page := 1; ; page++ {
			var list struct {
				Jobs []apiJob `json:"jobs"`
			}
			if err := c.get(ctx, repo, fmt.Sprintf("/actions/runs/%d/jobs?filter=latest&per_page=%d&page=%d", r.ID, perPage, page), &list); err != nil {
				return nil, err
			}
			if jobs = append(jobs, list.Jobs...); len(list.Jobs) < perPage {
				break
			}
		}
		if len(jobs) == 0 {
			rr.Note = "GitHub refused the run before any job started; its page says why (often billing or an invalid workflow file)"
		}
		for _, j := range jobs {
			if !bad(j.Conclusion) {
				continue
			}
			rj := RemoteJob{Name: clean(j.Name), Conclusion: clean(j.Conclusion), URL: clean(j.URL), Log: []string{}}
			for _, s := range j.Steps {
				if bad(s.Conclusion) {
					rj.FailedStep = clean(s.Name)
					break
				}
			}
			body, status, err := c.fetch(ctx, http.MethodGet, repo, fmt.Sprintf("/actions/jobs/%d/logs", j.ID), nil, maxLog)
			switch {
			case err != nil:
				return nil, err
			case status == http.StatusNotFound || status == http.StatusGone:
				rj.Note = "GitHub has no log for this job; it never started, or the log expired"
			case status != http.StatusOK:
				return nil, fmt.Errorf("GitHub answered %d for the log of job %d", status, j.ID)
			default:
				rj.Log, rj.Truncated = end(clean(string(body)), lines, stamp)
			}
			rr.Jobs = append(rr.Jobs, rj)
		}
		out.Failed = append(out.Failed, rr)
	}
	return out, nil
}

// end returns the last lines of a log, without the time stamp each begins with.
func end(log string, lines int, stamp *regexp.Regexp) ([]string, bool) {
	all := strings.Split(strings.TrimRight(log, "\n"), "\n")
	long := len(all) > lines
	if long {
		all = all[len(all)-lines:]
	}
	out := []string{}
	for _, l := range all {
		out = append(out, stamp.ReplaceAllString(l, ""))
	}
	return out, long
}

func (c Client) get(ctx context.Context, repo, path string, into any) error {
	body, status, err := c.fetch(ctx, http.MethodGet, repo, path, nil, maxAnswer)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return answered(status, body)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("GitHub's answer is not readable: %w", err)
	}
	return nil
}

func answered(status int, body []byte) error {
	msg := strings.TrimSpace(report.Plain(string(body)))
	if len(msg) > 4096 {
		msg = msg[:4096]
	}
	return fmt.Errorf("GitHub answered %d: %s", status, msg)
}

// fetch calls the API for one repository.
func (c Client) fetch(ctx context.Context, method, repo, path string, body io.Reader, limit int) ([]byte, int, error) {
	if !repoRe.MatchString(repo) || strings.HasSuffix(repo, "/.") || strings.HasSuffix(repo, "/..") {
		return nil, 0, fmt.Errorf("%q is not a GitHub repository (owner/name)", repo)
	}
	return c.Call(ctx, method, "/repos/"+repo+path, body, limit)
}

// Call calls the API at path and returns the answer, or the end of one longer than limit.
func (c Client) Call(ctx context.Context, method, path string, body io.Reader, limit int) ([]byte, int, error) {
	base := c.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	return call(c.HTTP, req, limit)
}

// CallAs is Call for a service whose way to sign in is its own: auth is the Authorization header.
func CallAs(ctx context.Context, hc *http.Client, auth, method, address string, body io.Reader, limit int) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return call(hc, req, limit)
}

// call sends req. Of an answer longer than limit it keeps the end, which is where a
// log says what failed. Following a redirect to a log storage elsewhere, Go's client
// leaves the token behind.
func call(hc *http.Client, req *http.Request, limit int) ([]byte, int, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	var kept []byte
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		if kept = append(kept, buf[:n]...); len(kept) > 2*limit {
			kept = append(kept[:0], kept[len(kept)-limit:]...)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, resp.StatusCode, err
		}
	}
	if len(kept) > limit {
		kept = kept[len(kept)-limit:]
	}
	return kept, resp.StatusCode, nil
}
