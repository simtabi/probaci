package status_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestGitLabsFailedJobsAreMaskedCleanedAndShort(t *testing.T) {
	testutil.RequireListen(t)
	secret, token := strings.ToLower(randomHex(t)), randomHex(t)
	half := len(secret) / 2
	var log strings.Builder
	log.WriteString("section_start:1700000000:step_script\r\x1b[0K\x1b[36;1mscript\x1b[0;m\n")
	for i := range 100 {
		fmt.Fprintf(&log, "2026-12-22T10:00:00.123456Z 01O line %d\n", i)
	}
	fmt.Fprintf(&log, "split %s\x1b[0m%s\nkey %ssection_end:1700000001:x\r\x1b[0K%s\n", secret[:half], secret[half:], secret[:half], secret[half:])
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to the log storage")
		}
		fmt.Fprint(w, log.String())
	}))
	defer storage.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("no token on %s", r.URL)
		}
		path, ok := strings.CutPrefix(r.URL.EscapedPath(), "/api/v4/projects/group%2Fsub%2Fapp")
		first := r.URL.Query().Get("page") == "1"
		switch {
		case !ok:
			t.Errorf("another project: %s", r.URL.EscapedPath())
		case path == "/pipelines" && r.URL.Query().Get("sha") == "abc123" && first:
			// A full page, so the next one has to be read too.
			fmt.Fprint(w, "["+strings.Repeat(`{"id":9,"status":"success"},`, 99)+`{"id":8,"status":"running"}]`)
		case path == "/pipelines":
			fmt.Fprint(w, `[{"id":1,"status":"failed","source":"push","web_url":"https://gl.example/1"},{"id":2,"status":"failed","name":"nightly"},{"id":3,"status":"canceled"}]`)
		case path == "/pipelines/1/jobs" && r.URL.Query().Get("scope[]") == "failed":
			fmt.Fprint(w, `[{"id":10,"name":"te\u001b[31mst","stage":"unit","status":"failed","failure_reason":"script_failure"},{"id":11,"name":"gone","stage":"x","status":"failed","failure_reason":"runner_system_failure","allow_failure":true}]`)
		case path == "/pipelines/2/jobs":
			fmt.Fprint(w, `[]`)
		case path == "/jobs/10/trace":
			http.Redirect(w, r, strings.Replace(storage.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
		case path == "/jobs/11/trace": // an erased log is an empty answer
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	var mask secrets.Masker
	mask.Add(secret)
	res, err := status.GitLab{BaseURL: api.URL + "/api/v4", Token: token}.FailedLogs(context.Background(), "group/sub/app", "abc123", 0, 50, mask.String)
	if err != nil {
		t.Fatal(err)
	}
	if res.Runs != 103 || res.Unfinished != 1 || len(res.Failed) != 2 || res.Failed[0].Name != "pipeline push" || res.Failed[1].Name != "nightly" || res.Failed[1].Note == "" {
		t.Fatalf("%+v", res)
	}
	j, gone := res.Failed[0].Jobs[0], res.Failed[0].Jobs[1]
	text := strings.Join(j.Log, "\n")
	if j.Name != "test" || j.FailedStep != "unit" || j.Note != "" || len(j.Log) != 50 || !j.Truncated || !strings.Contains(text, "\nline 99\n") {
		t.Errorf("job: %+v", j)
	}
	if strings.Contains(text, secret) || strings.Count(text, secrets.Mask) != 2 || strings.ContainsAny(text, "\x1b\r") || strings.Contains(text, "section_") {
		t.Errorf("the end of the log: %q", text[len(text)-200:])
	}
	if len(gone.Log) != 0 || !strings.Contains(gone.Note, "runner_system_failure") || !strings.Contains(gone.Note, "allowed to fail") || !strings.Contains(gone.Note, "no log") {
		t.Errorf("a job without a log: %+v", gone)
	}
	if _, err := (status.GitLab{BaseURL: api.URL + "/api/v4", Token: token}).FailedLogs(context.Background(), "group/sub/app", "main", 0, 5, mask.String); err == nil {
		t.Error("a branch was taken for a commit")
	}
}

func TestTheGitLabTokenGoesToTheProjectsOwnServerOnly(t *testing.T) {
	token := randomHex(t)
	t.Setenv("GITLAB_TOKEN", token)
	for _, c := range []struct {
		remote, api, project, base string
		gitlab                     bool
	}{
		{"git@gitlab.com:group/sub/app.git", "", "group/sub/app", "https://gitlab.com/api/v4", true},
		{"https://user@gitlab.com/group/app", "", "group/app", "https://gitlab.com/api/v4", true},
		{"ssh://git@git.example.com:2222/a/b/c.git", "https://git.example.com/api/v4/", "a/b/c", "https://git.example.com/api/v4", true},
		{"git@github.com:a/b.git", "", "", "", false},
		{"git@git.example.com:a/b.git", "", "", "", false},
		{"https://gitlab.com.evil.example/a/b", "", "", "", false},
		{"git@gitlab.com:a/b.git", "https://git.example.com/api/v4", "", "", true},     // another server
		{"git@gitlab.com:a/../b.git", "", "", "", true},                                // not a project
		{"git@github.com:a/b.git", "https://github.example.com/api/v3", "", "", false}, // GitHub Enterprise
	} {
		if got := status.IsGitLab(c.remote, c.api); got != c.gitlab {
			t.Errorf("%s with %q: GitLab %v", c.remote, c.api, got)
		}
		if !c.gitlab {
			continue
		}
		g, project, err := status.NewGitLab(c.remote, c.api)
		if (err == nil) != (c.project != "") || project != c.project || c.project != "" && (g.BaseURL != c.base || g.Token != token) {
			t.Errorf("%s with %q: %q at %s, %v", c.remote, c.api, project, g.BaseURL, err)
		}
	}
	t.Setenv("GITLAB_TOKEN", "")
	if _, _, err := status.NewGitLab("git@gitlab.com:a/b.git", ""); err == nil || !strings.Contains(err.Error(), "GITLAB_TOKEN") {
		t.Errorf("without a token: %v", err)
	}
}

// The answers are those of GitLab 19.7.
func TestAStatusOnGitLab(t *testing.T) {
	testutil.RequireListen(t)
	token, sha := randomHex(t), strings.Repeat("ab", 20)
	answer, body, got := http.StatusCreated, "{}", ""
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.EscapedPath() + " " + r.Header.Get("Authorization") + " " + string(b)
		w.WriteHeader(answer)
		fmt.Fprint(w, body)
	}))
	defer api.Close()
	server := status.GitLab{BaseURL: api.URL + "/api/v4", Token: token}
	p := status.Payload{State: "success", Description: "pre-push pass", Context: "probaci/pre-push"}
	if code, err := server.Send(context.Background(), "group/sub/app", sha, p); code != http.StatusCreated || err != nil {
		t.Errorf("%d, %v", code, err)
	}
	if want := "POST /api/v4/projects/group%2Fsub%2Fapp/statuses/" + sha + " Bearer " + token + ` {"state":"success","description":"pre-push pass","context":"probaci/pre-push"}`; got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
	for _, c := range []struct {
		code      int
		body      string
		notPushed bool
	}{
		{http.StatusNotFound, `{"message":"404 Commit Not Found"}`, true},
		{http.StatusNotFound, `{"message":"404 References for commit Not Found"}`, true},
		{http.StatusNotFound, `{"message":"404 Project Not Found"}`, false},
		{http.StatusForbidden, `{"error":"insufficient_scope"}`, false},
		{http.StatusConflict, `{"message":"409 Conflict"}`, false},
	} {
		answer, body = c.code, c.body
		_, err := server.Send(context.Background(), "a/b", sha, p)
		if err == nil || errors.Is(err, status.ErrNotPushed) != c.notPushed || !c.notPushed && !strings.Contains(err.Error(), fmt.Sprint(c.code)) {
			t.Errorf("%d %s: %v", c.code, c.body, err)
		}
	}
	got = ""
	if _, err := server.Send(context.Background(), "a/b", "main", p); err == nil || got != "" {
		t.Errorf("a branch was taken for a commit: %v, %s", err, got)
	}
}
