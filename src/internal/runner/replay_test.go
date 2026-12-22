package runner_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// A stand-in runtime makes the request an SDK in the container would make, through
// the proxy variables on the command line.
func TestAContainerJobReachesTheReplayServerThroughTheProxy(t *testing.T) {
	testutil.RequireListen(t)
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{
		config.FileName: "version: 1\nproject: demo\nimages: {base: 'alpine:3'}\nai: {mode: offline}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], network: registry, run: 'true'}\n",
		".gitignore":    ignored,
	})
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	answers := map[string]string{}
	fake := func(_ context.Context, out io.Writer, _ string, args ...string) (int, error) {
		env := map[string]string{}
		for i, a := range args {
			if k, v, ok := strings.Cut(a, "="); ok && i > 0 && args[i-1] == "-e" {
				env[k] = v
			}
		}
		base := env["OPENAI_BASE_URL"]
		if base == "" {
			return 0, nil
		}
		proxy, err := url.Parse(strings.Replace(env["HTTP_PROXY"], "host.docker.internal", "127.0.0.1", 1))
		if err != nil {
			return 1, err
		}
		client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
		u, err := url.Parse(base)
		if err != nil {
			return 1, err
		}
		for name, target := range map[string]string{"replay": base + "/models", "another port": "http://" + u.Hostname() + ":1/"} {
			resp, err := client.Get(target)
			if err != nil {
				return 1, err
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			answers[name] = fmt.Sprintf("%d %s", resp.StatusCode, b)
		}
		return 0, nil
	}
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}, Executor: runner.Container{Bin: "docker", Run: fake}})
	if err != nil {
		t.Fatal(err)
	}
	if a := answers["replay"]; a == "" || strings.Contains(a, "egress") {
		t.Errorf("the replay server did not answer: %q", a)
	}
	if a := answers["another port"]; !strings.HasPrefix(a, "403") || !strings.Contains(a, "egress blocked") {
		t.Errorf("only the replay address may be reached on the host: %q", a)
	}
	if j := job(res.Record, "t"); j.Status != report.StatusPass {
		t.Errorf("%+v", j)
	}
}
