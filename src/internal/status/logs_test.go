package status_test

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/local-ci/src/internal/secrets"
	"github.com/simtabi/local-ci/src/internal/status"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func githubWith(t *testing.T, log string) *httptest.Server {
	t.Helper()
	testutil.RequireListen(t)
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to the log storage")
		}
		fmt.Fprint(w, log)
	}))
	t.Cleanup(storage.Close)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/app/actions/runs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("head_sha") != "abc123" {
			t.Errorf("asked for %s", r.URL)
		}
		fmt.Fprint(w, `{"workflow_runs":[{"id":1,"name":"ci","conclusion":"failure"},{"id":2,"name":"ok","conclusion":"success"},{"id":3,"name":"","conclusion":"startup_failure"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/app/actions/runs/1/jobs", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"jobs":[{"id":10,"name":"te\u001b[31mst","conclusion":"failure","steps":[{"name":"set up","conclusion":"success"},{"name":"go\u001b[31m test","conclusion":"failure"}]},{"id":11,"name":"lint","conclusion":"success"},{"id":12,"name":"gone","conclusion":"failure"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/app/actions/runs/3/jobs", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"jobs":[]}`) })
	mux.HandleFunc("GET /repos/acme/app/actions/jobs/10/logs", func(w http.ResponseWriter, r *http.Request) {
		// Another host name, so this is a redirect across hosts as GitHub's is.
		http.Redirect(w, r, strings.Replace(storage.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
	})
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	return api
}

func TestFailedLogsAreMaskedCleanedAndShort(t *testing.T) {
	secret := strings.ToLower(randomHex(t))
	var lines []string
	for i := range 200 {
		lines = append(lines, fmt.Sprintf("2026-12-22T10:00:00.1234567Z line %d", i))
	}
	half := len(secret) / 2
	lines = append(lines, "2026-12-22T10:00:01.0000000Z key="+secret, "split "+secret[:half]+"\x1b[0m"+secret[half:], "\x1b]0;title\x07\u202eend\r")
	api := githubWith(t, strings.Join(lines, "\n")+"\n")
	var mask secrets.Masker
	mask.Add(secret)
	res, err := status.Client{BaseURL: api.URL, Token: randomHex(t)}.FailedLogs(context.Background(), "acme/app", "abc123", 0, 50, mask.String)
	if err != nil {
		t.Fatal(err)
	}
	runs := res.Failed
	if len(runs) != 2 || runs[1].Note == "" || len(runs[0].Jobs) != 2 {
		t.Fatalf("runs: %+v", runs)
	}
	j := runs[0].Jobs[0]
	text := strings.Join(j.Log, "\n")
	if j.Name != "test" || j.FailedStep != "go test" || len(j.Log) != 50 || !j.Truncated || strings.Contains(text, "line 100") {
		t.Errorf("job: %+v", j)
	}
	if strings.Contains(text, secret) || strings.Count(text, secrets.Mask) != 2 {
		t.Errorf("the secret shows: %s", text[len(text)-200:])
	}
	if strings.ContainsAny(text, "\x1b\x07\r\u202e") || strings.Contains(text, "2026-12-22T") {
		t.Errorf("control characters or time stamps are left: %q", text[len(text)-200:])
	}
	if gone := runs[0].Jobs[1]; gone.Note == "" || len(gone.Log) != 0 {
		t.Errorf("a job without a log: %+v", gone)
	}
}

func TestLogsOfSomethingThatIsNoCommitAreNotAskedFor(t *testing.T) {
	testutil.RequireListen(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("asked for %s", r.URL) }))
	defer srv.Close()
	for _, sha := range []string{"", "main", "abc123&status=success", "--help"} {
		if _, err := (status.Client{BaseURL: srv.URL}).FailedLogs(context.Background(), "a/b", sha, 0, 10, func(s string) string { return s }); err == nil {
			t.Errorf("%q was taken for a commit", sha)
		}
	}
}

func TestAServerThatHangsTimesOut(t *testing.T) {
	testutil.RequireListen(t)
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-stop }))
	defer srv.Close()
	defer close(stop)
	start := time.Now()
	_, err := status.Client{BaseURL: srv.URL, HTTP: &http.Client{Timeout: 200 * time.Millisecond}}.FailedLogs(context.Background(), "a/b", "abc123", 0, 10, func(s string) string { return s })
	if err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("after %s: %v", time.Since(start), err)
	}
}

func randomHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := crand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func TestEveryPageOfRunsAndJobsIsRead(t *testing.T) {
	testutil.RequireListen(t)
	page := func(r *http.Request, all []string) string {
		n, _ := strconv.Atoi(r.URL.Query().Get("page"))
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		return strings.Join(all[min((n-1)*per, len(all)):min(n*per, len(all))], ",")
	}
	runs := []string{`{"id":1,"name":"going","conclusion":null}`}
	jobs := []string{}
	for i := 2; i <= 101; i++ {
		runs = append(runs, fmt.Sprintf(`{"id":%d,"name":"ok","conclusion":"success"}`, i))
		jobs = append(jobs, `{"id":1,"name":"ok","conclusion":"success"}`)
	}
	runs = append(runs, `{"id":500,"name":"ci","conclusion":"failure"}`)
	jobs = append(jobs, `{"id":9,"name":"last","conclusion":"failure"}`)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/app/actions/runs", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"workflow_runs":[%s]}`, page(r, runs))
	})
	mux.HandleFunc("GET /repos/acme/app/actions/runs/500/jobs", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"jobs":[%s]}`, page(r, jobs))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	res, err := status.Client{BaseURL: srv.URL}.FailedLogs(context.Background(), "acme/app", "abc123", 0, 10, func(s string) string { return s })
	if err != nil {
		t.Fatal(err)
	}
	if res.Runs != 102 || res.Unfinished != 1 || len(res.Failed) != 1 || len(res.Failed[0].Jobs) != 1 || res.Failed[0].Jobs[0].Name != "last" {
		t.Errorf("%+v", res)
	}
}
