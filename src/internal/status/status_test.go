package status_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// testKey signs the records these tests build.
var testPub, testKey, _ = ed25519.GenerateKey(rand.Reader)

func passing(sha string) *report.Record {
	r := &report.Record{ID: "r", Tier: "pre-push", Commit: sha, ExitCode: 0, ExitName: "pass", ConfigHash: "sha256:" + strings.Repeat("c", 64), Images: map[string]string{"go:test": "golang@sha256:abc"}}
	report.Finalize(r, testKey)
	return r
}

func TestEligibility(t *testing.T) {
	sha := strings.Repeat("a", 40)
	if err := status.Eligible(passing(sha), sha, testPub); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(r *report.Record){
		"failed":     func(r *report.Record) { r.ExitCode, r.ExitName = 1, "check_failed" },
		"pre-commit": func(r *report.Record) { r.Tier = "pre-commit" },
		"partial":    func(r *report.Record) { r.Selection.Partial = true },
		"dirty":      func(r *report.Record) { r.Dirty = true },
		"other sha":  func(r *report.Record) { r.Commit = strings.Repeat("b", 40) },
	}
	for name, mut := range cases {
		r := passing(sha)
		mut(r)
		if name != "other sha" && name != "failed" {
			report.Finalize(r, testKey)
		}
		if err := status.Eligible(r, sha, testPub); err == nil {
			t.Errorf("%s must not be postable", name)
		}
	}
	r := passing(sha)
	r.TestCount = 99 // tampered after hashing
	if err := status.Eligible(r, sha, testPub); err == nil {
		t.Error("a tampered record must not be postable")
	}
}

func TestPayloadAndSend(t *testing.T) {
	testutil.RequireListen(t)
	r := passing(strings.Repeat("a", 40))
	p := status.Build(r, "probaci/pre-push")
	if p.State != "success" || len(p.Description) > 140 || !strings.Contains(p.Description, "cfg cccccccc") {
		t.Fatalf("payload: %+v", p)
	}
	var got map[string]any
	var path, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	code, err := status.Client{BaseURL: srv.URL, Token: "t0k"}.Send(context.Background(), "acme/app", "abc123", p)
	if err != nil || code != 201 || path != "/repos/acme/app/statuses/abc123" || auth != "Bearer t0k" || got["context"] != "probaci/pre-push" {
		t.Fatalf("send: %d %v %s %s %v", code, err, path, auth, got)
	}
}

func TestRepoParsing(t *testing.T) {
	const ghe = "https://git.acme.dev/api/v3"
	for _, c := range []struct{ remote, api, want string }{
		{"git@github.com:acme/app.git", "", "acme/app"},
		{"https://github.com/acme/app", "https://api.github.com", "acme/app"},
		{"https://github.com/acme/app.git", "", "acme/app"},
		{"https://user@github.com/acme/app.git/", "", "acme/app"},
		{"ssh://git@github.com:22/acme/app.git", "", "acme/app"},
		{"https://gitlab.com/a/b", "", ""},
		{"https://notgithub.com/a/b", "", ""},
		{"https://github.com.evil.dev/a/b", "", ""},
		{"https://git.acme.dev/acme/app.git", "", ""},
		{"https://git.acme.dev/acme/app.git", ghe, "acme/app"},
		{"git@git.acme.dev:acme/app.git", ghe, "acme/app"},
		{"ssh://git@git.acme.dev:2222/acme/app.git", ghe, "acme/app"},
		{"https://other.dev/acme/app.git", ghe, ""},
	} {
		got, err := status.Repo(c.remote, c.api)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s with %q: %q %v, want %q", c.remote, c.api, got, err, c.want)
		}
	}
}

// A github.com token is not handed to another server.
func TestAnEnterpriseServerGetsItsOwnToken(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no gh
	public, own := testutil.Hex(t, 8), testutil.Hex(t, 8)
	t.Setenv("GITHUB_TOKEN", public)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_ENTERPRISE_TOKEN", "")
	t.Setenv("GH_ENTERPRISE_TOKEN", "")
	if got, err := status.Token(""); got != public || err != nil {
		t.Errorf("github.com: %v", err)
	}
	if got, err := status.Token("https://git.acme.dev/api/v3"); got != "" || err == nil {
		t.Error("another server was given the github.com token")
	}
	t.Setenv("GH_ENTERPRISE_TOKEN", own)
	if got, err := status.Token("https://git.acme.dev/api/v3"); got != own || err != nil {
		t.Errorf("enterprise: %v", err)
	}
	// GitHub hosts these, and gh sends them GH_TOKEN.
	if got, err := status.Token("https://api.acme.ghe.com"); got != public || err != nil {
		t.Errorf("ghe.com was given another server's token, or none: %v", err)
	}
}

func TestWorkflowAndCost(t *testing.T) {
	wf := status.Workflow("probaci/pre-push", "go test -short ./...")
	for _, want := range []string{"pull_request:", "timeout-minutes: 10", "cancel-in-progress: true", "probaci/pre-push", "go test -short ./...", "actions/checkout@v7", "draft != true", "types: [opened, synchronize, reopened, ready_for_review]"} {
		if !strings.Contains(wf, want) {
			t.Errorf("workflow lacks %q", want)
		}
	}
	if strings.Contains(wf, "push:\n") {
		t.Error("the trimmed workflow must not trigger on branch pushes")
	}
	est := status.Estimate()
	if len(est) != 3 || est[0].USDWith != 0 || est[2].USDWithout <= est[2].USDWith {
		t.Fatalf("estimates: %+v", est)
	}
}

func TestSendRefusesARepoOrShaThatIsNotOne(t *testing.T) {
	p := status.Build(passing(strings.Repeat("a", 40)), "probaci/pre-push")
	c := status.Client{BaseURL: "http://127.0.0.1:9"} // refused before any request, so no token
	for _, tc := range [][2]string{
		{"acme/app?x=1", "abc123"},
		{"acme/../orgs/x", "abc123"},
		{"acme", "abc123"},
		{"acme/..", "abc123"},
		{"acme/.", "abc123"},
		{"acme/app", "abc123/../../x"},
		{"acme/app", "not-a-sha"},
	} {
		if _, err := c.Send(context.Background(), tc[0], tc[1], p); err == nil || !strings.Contains(err.Error(), "not a") {
			t.Errorf("Send(%q, %q) must be refused before any request, got %v", tc[0], tc[1], err)
		}
	}
}

func TestSendAcceptsADotRepository(t *testing.T) {
	testutil.RequireListen(t)
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	p := status.Build(passing(strings.Repeat("a", 40)), "probaci/pre-push")
	if _, err := (status.Client{BaseURL: srv.URL}).Send(context.Background(), "acme/.github", "abc123", p); err != nil || path != "/repos/acme/.github/statuses/abc123" {
		t.Fatalf("acme/.github is a real repository name: %v %s", err, path)
	}
}
