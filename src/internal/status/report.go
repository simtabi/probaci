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
	"strings"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/report"
)

// ErrNotForStatus is a run that says too little about the commit to be reported at all.
var ErrNotForStatus = errors.New("only a whole pre-push or full run of a clean commit is reported")

// Progress builds the post for a run that has started, or for one that did not pass. A
// pass goes through Prepare, which wants proof of it.
func Progress(root string, r *report.Record, ctxName, apiURL string) (*Post, error) {
	if !Postable(r.Tier) || r.Selection.Partial || r.Dirty || r.Commit == "" || r.Commit != gitx.HEAD(root) {
		return nil, ErrNotForStatus
	}
	if r.Finished != "" && r.ExitCode == 0 {
		return Prepare(root, r, ctxName, apiURL)
	}
	repo, err := project(root, apiURL)
	if err != nil {
		return nil, err
	}
	p := Payload{State: "pending", Context: ctxName, Description: r.Tier + " is running"}
	if r.Finished != "" {
		p.State, p.Description = "failure", r.Tier+" did not pass: "+strings.ReplaceAll(r.ExitName, "_", " ")
		if code := exitcode.Code(r.ExitCode); code == exitcode.Cancelled || code == exitcode.Environment {
			p.State = "error"
		}
	}
	return &Post{Repo: repo, SHA: r.Commit, Payload: p, ConfigHash: r.ConfigHash, ImageDigest: ImagesDigest(r.Images), RecordHash: r.RecordHash}, nil
}

// project is the path of root's repository on the server its remote is on.
func project(root, apiURL string) (string, error) {
	remote := gitx.PushURL(root)
	if IsGitLab(remote, apiURL) {
		_, repo, err := gitLabProject(remote, apiURL)
		return repo, err
	}
	return Repo(remote, apiURL)
}

// Host names the kind of server root's remote is on, and the repository there.
func Host(root, apiURL string) (kind, repo string, err error) {
	kind = "github"
	if IsGitLab(gitx.PushURL(root), apiURL) {
		kind = "gitlab"
	}
	repo, err = project(root, apiURL)
	return kind, repo, err
}

// marker starts a comment of ours, so the next run changes it and adds none. It is in no
// text that a run writes, as "<" is replaced there.
const marker = "<!-- probaci:"

type comment struct {
	ID     int64  `json:"id"`
	Body   string `json:"body"`
	System bool   `json:"system"`
	User   struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Author struct {
		Username string `json:"username"`
	} `json:"author"`
}

// caller is one server's API.
type caller interface {
	Call(ctx context.Context, method, path string, body io.Reader, limit int) ([]byte, int, error)
}

// Comment writes text on every open pull or merge request whose newest commit is sha. A
// comment it wrote before for the same name is changed. It returns how many it wrote.
func Comment(ctx context.Context, root, apiURL, sha, name, text string) (int, error) {
	if !shaRe.MatchString(sha) {
		return 0, fmt.Errorf("%q is not a commit SHA", sha)
	}
	kind, repo, err := Host(root, apiURL)
	if err != nil {
		return 0, err
	}
	body := marker + name + " -->\n" + text
	if kind == "gitlab" {
		g, _, err := NewGitLab(gitx.PushURL(root), apiURL)
		if err != nil {
			return 0, err
		}
		return commentGitLab(ctx, g, repo, sha, name, body)
	}
	token, err := Token(apiURL)
	if err != nil {
		return 0, err
	}
	return commentGitHub(ctx, Client{BaseURL: apiURL, Token: token}, repo, sha, name, body)
}

func commentGitHub(ctx context.Context, c caller, repo, sha, name, body string) (int, error) {
	var pulls []struct {
		Number int64  `json:"number"`
		State  string `json:"state"`
		Head   struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := ask(ctx, c, http.MethodGet, "/repos/"+repo+"/commits/"+sha+"/pulls?per_page=100", nil, &pulls); err != nil {
		return 0, err
	}
	var me struct {
		Login string `json:"login"`
	}
	known := false
	n := 0
	for _, p := range pulls {
		if p.State != "open" || p.Head.SHA != sha {
			continue
		}
		if !known { // an app's token has no user; its comments are those of a bot
			_ = ask(ctx, c, http.MethodGet, "/user", nil, &me)
			known = true
		}
		ours := func(m comment) bool {
			if me.Login == "" {
				return m.User.Type == "Bot"
			}
			return m.User.Login == me.Login
		}
		base := fmt.Sprintf("/repos/%s/issues", repo)
		id, err := find(ctx, c, fmt.Sprintf("%s/%d/comments", base, p.Number), name, ours)
		if err != nil {
			return n, err
		}
		method, path := http.MethodPost, fmt.Sprintf("%s/%d/comments", base, p.Number)
		if id != 0 {
			method, path = http.MethodPatch, fmt.Sprintf("%s/comments/%d", base, id)
		}
		if err := ask(ctx, c, method, path, map[string]string{"body": body}, nil); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func commentGitLab(ctx context.Context, c caller, repo, sha, name, body string) (int, error) {
	base := "/projects/" + url.PathEscape(repo)
	var requests []struct {
		IID   int64  `json:"iid"`
		State string `json:"state"`
		SHA   string `json:"sha"`
	}
	if err := ask(ctx, c, http.MethodGet, base+"/repository/commits/"+sha+"/merge_requests?per_page=100", nil, &requests); err != nil {
		return 0, err
	}
	var me struct {
		Username string `json:"username"`
	}
	n := 0
	for _, r := range requests {
		if r.State != "opened" || r.SHA != sha {
			continue
		}
		if me.Username == "" {
			if err := ask(ctx, c, http.MethodGet, "/user", nil, &me); err != nil {
				return n, err
			}
		}
		notes := fmt.Sprintf("%s/merge_requests/%d/notes", base, r.IID)
		id, err := find(ctx, c, notes, name, func(m comment) bool { return !m.System && m.Author.Username == me.Username })
		if err != nil {
			return n, err
		}
		method, path := http.MethodPost, notes
		if id != 0 {
			method, path = http.MethodPut, fmt.Sprintf("%s/%d", notes, id)
		}
		if err := ask(ctx, c, method, path, map[string]string{"body": body}, nil); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// find returns the comment for name that ours wrote, or 0.
func find(ctx context.Context, c caller, path, name string, ours func(comment) bool) (int64, error) {
	for page := 1; ; page++ {
		var some []comment
		if err := ask(ctx, c, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", path, page), nil, &some); err != nil {
			return 0, err
		}
		for _, m := range some {
			if strings.HasPrefix(m.Body, marker+name+" -->") && ours(m) {
				return m.ID, nil
			}
		}
		if len(some) < 100 {
			return 0, nil
		}
	}
}

// ask sends in, if there is any, and reads the answer into out, if it is wanted.
func ask(ctx context.Context, c caller, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	b, code, err := c.Call(ctx, method, path, body, maxAnswer)
	if err != nil {
		return err
	}
	if code != http.StatusOK && code != http.StatusCreated {
		msg := strings.TrimSpace(report.Plain(string(b)))
		return fmt.Errorf("the server answered %d: %s", code, msg[:min(len(msg), 400)])
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}
