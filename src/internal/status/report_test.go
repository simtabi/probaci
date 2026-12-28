package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// fakeAPI answers by method and path, and keeps what was written.
type fakeAPI struct {
	answers map[string]string
	wrote   []string
}

func (f *fakeAPI) Call(_ context.Context, method, path string, body io.Reader, _ int) ([]byte, int, error) {
	if method != "GET" {
		b, _ := io.ReadAll(body)
		f.wrote = append(f.wrote, method+" "+path+" "+string(b))
		return []byte("{}"), 200, nil
	}
	path, _, _ = strings.Cut(path, "?")
	if a, ok := f.answers[path]; ok {
		return []byte(a), 200, nil
	}
	return []byte("no " + path), 403, nil
}

const sha = "0123456789abcdef0123456789abcdef01234567"

func TestACommentIsChangedAndNotRepeated(t *testing.T) {
	t.Parallel()
	pulls := `[{"number":7,"state":"open","head":{"sha":"` + sha + `"}},{"number":8,"state":"closed","head":{"sha":"` + sha + `"}},{"number":9,"state":"open","head":{"sha":"ffff"}}]`
	ours := `{"id":5,"body":"<!-- probaci:ci -->\nold","user":{"login":"%s","type":"%s"}}`
	for name, c := range map[string]struct{ user, list, want string }{
		"ours":              {`{"login":"me"}`, fmt.Sprintf(ours, "me", "User"), "PATCH /repos/a/b/issues/comments/5 "},
		"someone else's":    {`{"login":"me"}`, fmt.Sprintf(ours, "you", "User"), "POST /repos/a/b/issues/7/comments "},
		"an app's":          {"", fmt.Sprintf(ours, "bot", "Bot"), "PATCH /repos/a/b/issues/comments/5 "},
		"none":              {`{"login":"me"}`, "", "POST /repos/a/b/issues/7/comments "},
		"of another hook's": {`{"login":"me"}`, strings.Replace(fmt.Sprintf(ours, "me", "User"), "probaci:ci ", "probaci:cd ", 1), "POST /repos/a/b/issues/7/comments "},
	} {
		f := &fakeAPI{answers: map[string]string{"/repos/a/b/commits/" + sha + "/pulls": pulls, "/repos/a/b/issues/7/comments": "[" + c.list + "]"}}
		if c.user != "" {
			f.answers["/user"] = c.user
		}
		n, err := commentGitHub(t.Context(), f, "a/b", sha, "ci", "text")
		if err != nil || n != 1 || len(f.wrote) != 1 || !strings.HasPrefix(f.wrote[0], c.want) {
			t.Errorf("%s: %d %v %q", name, n, err, f.wrote)
		}
	}
}

func TestACommentOnAMergeRequest(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{answers: map[string]string{
		"/projects/a%2Fb/repository/commits/" + sha + "/merge_requests": `[{"iid":3,"state":"opened","sha":"` + sha + `"},{"iid":4,"state":"merged","sha":"` + sha + `"}]`,
		"/user":                                  `{"username":"me"}`,
		"/projects/a%2Fb/merge_requests/3/notes": `[{"id":6,"body":"<!-- probaci:ci -->\nold","author":{"username":"me"}}]`,
	}}
	n, err := commentGitLab(t.Context(), f, "a/b", sha, "ci", "text")
	if err != nil || n != 1 || len(f.wrote) != 1 || !strings.HasPrefix(f.wrote[0], "PUT /projects/a%2Fb/merge_requests/3/notes/6 ") {
		t.Errorf("%d %v %q", n, err, f.wrote)
	}
}

func TestWhatIsSaidOfARunThatDidNotPass(t *testing.T) {
	t.Parallel()
	dir := testutil.Repo(t, map[string]string{"a": "b"})
	testutil.Git(t, dir, "remote", "add", "origin", "https://github.com/acme/shop.git")
	head := strings.TrimSpace(testutil.Git(t, dir, "rev-parse", "HEAD"))
	base := report.Record{Tier: "pre-push", Commit: head}
	for name, c := range map[string]struct {
		change func(*report.Record)
		state  string
	}{
		"running":   {func(*report.Record) {}, "pending"},
		"failed":    {func(r *report.Record) { r.Finished, r.ExitCode, r.ExitName = "x", 1, "check_failed" }, "failure"},
		"cancelled": {func(r *report.Record) { r.Finished, r.ExitCode = "x", 7 }, "error"},
		"partial":   {func(r *report.Record) { r.Selection.Partial = true }, ""},
		"dirty":     {func(r *report.Record) { r.Dirty = true }, ""},
		"quick":     {func(r *report.Record) { r.Tier = "pre-commit" }, ""},
		"moved":     {func(r *report.Record) { r.Commit = sha }, ""},
	} {
		r := base
		c.change(&r)
		p, err := Progress(dir, &r, "probaci/pre-push", "")
		if c.state == "" {
			if !errors.Is(err, ErrNotForStatus) {
				t.Errorf("%s: %v %v", name, p, err)
			}
		} else if err != nil || p.Payload.State != c.state || p.Repo != "acme/shop" {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
	// A pass that nobody signed is no proof.
	r := base
	r.Finished = "x"
	if p, err := Progress(dir, &r, "probaci/pre-push", ""); err == nil {
		b, _ := json.Marshal(p)
		t.Errorf("an unsigned pass was accepted: %s", b)
	}
}
