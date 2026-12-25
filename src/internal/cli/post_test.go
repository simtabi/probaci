package cli_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

// git runs the pre-push hook before it sends the commit, so GitHub does not have it
// yet. The hook must say what is left to do.
func TestAStatusForACommitGitHubLacks(t *testing.T) {
	testutil.RequireListen(t)
	testutil.Isolate(t)
	t.Setenv("GH_ENTERPRISE_TOKEN", testutil.Hex(t, 20))
	var mu sync.Mutex // the server answers on another goroutine
	answer, body := http.StatusUnprocessableEntity, `{"message":"No commit found for SHA: x"}`
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(answer)
		_, _ = w.Write([]byte(body))
	}))
	defer api.Close()
	host := strings.TrimPrefix(api.URL, "http://")
	dir := testutil.Repo(t, map[string]string{
		".probaci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: a, kind: custom, tiers: [pre-push], run: 'true'}\n",
		".gitignore":   ".probaci/\n",
	})
	testutil.Git(t, dir, "remote", "add", "origin", "http://"+host+"/acme/app.git")
	if out, code := pbc(t, dir, "run", "--tier", "pre-push", "--json"); code != 0 {
		t.Fatal(out)
	}
	post := func(want int, text string, args ...string) {
		t.Helper()
		out, code := pbc(t, dir, append([]string{"status", "post", "--json", "--api-url", api.URL + "/api/v3"}, args...)...)
		if code != want || !strings.Contains(out, text) {
			t.Errorf("%v: exit %d, want %d with %q\n%s", args, code, want, text, out)
		}
	}
	post(0, "when the push is through, run `probaci status post`", "--if-configured")
	set := func(code int, text string) {
		mu.Lock()
		defer mu.Unlock()
		answer, body = code, text
	}
	post(4, "GitHub does not have this commit yet")
	set(http.StatusUnprocessableEntity, `{"message":"Validation Failed"}`)
	post(4, "Validation Failed", "--if-configured")
	set(http.StatusCreated, "{}")
	post(0, "probaci/pre-push", "--if-configured")
}
