package status_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// server answers for one project; pages after the first are empty.
func server(t *testing.T, answers func(path string) (string, bool)) (status.GitLab, *int) {
	t.Helper()
	testutil.RequireListen(t)
	asked := new(int)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked++
		body, ok := answers(strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4/projects/a%2Fb"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(api.Close)
	return status.GitLab{BaseURL: api.URL + "/api/v4", Token: randomHex(t)}, asked
}

func bridge(name string, child int, state string, project int) string {
	return fmt.Sprintf(`{"name":"%s","stage":"s","status":"success","pipeline":{"project_id":7},"downstream_pipeline":{"id":%d,"project_id":%d,"status":%q,"source":"parent_pipeline","web_url":"https://gl.example/%d"}}`, name, child, project, state, child)
}

func TestChildPipelinesAreFollowed(t *testing.T) {
	secret := randomHex(t)
	server, _ := server(t, func(path string) (string, bool) {
		body, ok := map[string]string{
			// GitLab calls a parent passed whose child failed, unless it waits for it.
			"/pipelines":            `[{"id":1,"status":"success","source":"push"}]`,
			"/pipelines/1/bridges":  "[" + bridge("child \\u001b[31m"+secret, 2, "failed", 7) + "," + bridge("other", 9, "failed", 8) + "," + bridge("going", 5, "running", 7) + `,{"name":"broken","stage":"s","status":"failed","failure_reason":"downstream_pipeline_creation_failed"}]`,
			"/pipelines/2/bridges":  "[" + bridge("grand", 3, "failed", 7) + "," + bridge("back", 1, "failed", 7) + "]",
			"/pipelines/3/bridges":  "[]",
			"/pipelines/5/bridges":  "[]",
			"/pipelines/1/jobs":     "[]",
			"/pipelines/2/jobs":     `[{"id":20,"name":"unit","stage":"test","status":"failed","failure_reason":"script_failure"}]`,
			"/pipelines/3/jobs":     `[{"id":30,"name":"deep","stage":"test","status":"failed"}]`,
			"/jobs/20/trace":        "one\nkey " + secret[:9] + "\x1b[0m" + secret[9:] + "\n",
			"/jobs/30/trace":        "deep\n",
			"/pipelines/9/bridges":  "never asked",
			"/pipelines/9/jobs":     "never asked",
			"/projects/8/pipelines": "never asked",
		}[path]
		return body, ok
	})
	var mask secrets.Masker
	mask.Add(secret)
	res, err := server.FailedLogs(context.Background(), "a/b", "abc123", 0, 50, mask.String)
	if err != nil {
		t.Fatal(err)
	}
	if res.Runs != 4 || res.Unfinished != 1 || len(res.Failed) != 3 || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "https://gl.example/9") {
		t.Fatalf("%+v", res)
	}
	parent, child, grand := res.Failed[0], res.Failed[1], res.Failed[2]
	if parent.ID != 1 || len(parent.Jobs) != 1 || !strings.Contains(parent.Jobs[0].Note, "downstream_pipeline_creation_failed") {
		t.Errorf("a job that started nothing: %+v", parent)
	}
	if child.Name != "pipeline push > child "+secrets.Mask || len(child.Jobs) != 1 || strings.Join(child.Jobs[0].Log, "\n") != "one\nkey "+secrets.Mask {
		t.Errorf("the child: %+v", child)
	}
	if grand.ID != 3 || !strings.HasSuffix(grand.Name, " > grand") || grand.Jobs[0].Log[0] != "deep" {
		t.Errorf("the child's child: %+v", grand)
	}
}

func TestFollowingChildPipelinesEnds(t *testing.T) {
	next := 1
	deep, asked := server(t, func(path string) (string, bool) {
		if strings.HasSuffix(path, "/bridges") {
			next++
			return "[" + bridge("on", next, "success", 7) + "]", true
		}
		return `[{"id":1,"status":"success"}]`, true
	})
	res, err := deep.FailedLogs(context.Background(), "a/b", "abc123", 0, 5, strings.ToUpper)
	if err != nil || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "--run 5") || *asked > 6 {
		t.Errorf("deep: %v, %+v after %d questions", err, res, *asked)
	}
	wide, asked := server(t, func(path string) (string, bool) {
		if path == "/pipelines/1/bridges" {
			list := []string{}
			for i := range 80 {
				list = append(list, bridge("w", i+100, "success", 7))
			}
			return "[" + strings.Join(list, ",") + "]", true
		}
		if strings.HasSuffix(path, "/bridges") {
			return "[]", true
		}
		return `[{"id":1,"status":"success"}]`, true
	})
	res, err = wide.FailedLogs(context.Background(), "a/b", "abc123", 0, 5, strings.TrimSpace)
	if err != nil || res.Runs != 51 || len(res.Notes) != 30 || *asked > 54 {
		t.Errorf("wide: %v, %d runs, %d notes after %d questions", err, res.Runs, len(res.Notes), *asked)
	}
}
