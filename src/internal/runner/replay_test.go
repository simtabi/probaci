package runner_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/relay"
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

// Jobs with no route at all still replay: the stand-in runtime runs the relay
// itself, on a free port that plays the job's own loopback.
func TestAJobWithNoNetworkReachesOnlyTheReplayServer(t *testing.T) {
	testutil.RequireListen(t)
	for _, tc := range []struct {
		name, job, network string
		image              bool
	}{
		{"no network", "network: none, ", "none", true},
		{"services", "services: [db], ", "lci-", true},
		{"no tools image", "network: none, ", "none", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.Isolate(t)
			dir := testutil.Repo(t, map[string]string{
				config.FileName: "version: 1\nproject: demo\nimages: {base: 'alpine:3'}\nservices: {db: {image: 'postgres:17'}}\nai: {mode: offline}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], " + tc.job + "run: 'true'}\n",
				".gitignore":    ignored,
			})
			cfg, err := config.Load(filepath.Join(dir, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var relayArgs, jobArgs, removed, answer, inside string
			c := runner.Container{Bin: "docker"}
			c.Attach = func(_ context.Context, in io.Reader, out io.Writer, _ string, args ...string) error {
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					return err
				}
				mu.Lock()
				relayArgs, inside = strings.Join(args, " "), ln.Addr().String()
				mu.Unlock()
				return relay.Serve(ln, in, out)
			}
			c.Run = func(_ context.Context, _ io.Writer, _ string, args ...string) (int, error) {
				mu.Lock()
				defer mu.Unlock()
				line := strings.Join(args, " ")
				switch {
				case strings.HasPrefix(line, "image inspect "+config.ToolsImage) && !tc.image:
					return 1, nil
				case strings.HasPrefix(line, "rm -f"):
					removed += line + "\n"
				}
				if !strings.Contains(line, "OPENAI_BASE_URL=") {
					return 0, nil
				}
				jobArgs = line
				if inside == "" {
					return 0, nil
				}
				_, base, _ := strings.Cut(line, "OPENAI_BASE_URL=http://")
				base, _, _ = strings.Cut(base, " ")
				_, path, _ := strings.Cut(base, "/")
				resp, err := http.Get("http://" + inside + "/" + path + "/models")
				if err != nil {
					return 1, err
				}
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				answer = fmt.Sprintf("%d %s", resp.StatusCode, b)
				return 0, nil
			}
			res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}, Executor: c})
			if err != nil {
				t.Fatal(err)
			}
			j := job(res.Record, "t")
			if j.Status != report.StatusPass {
				t.Fatalf("%+v", j)
			}
			if !strings.Contains(jobArgs, "OPENAI_BASE_URL=http://127.0.0.1:") || strings.Contains(jobArgs, "host-gateway") || strings.Contains(jobArgs, "HTTP_PROXY") {
				t.Errorf("job: %s", jobArgs)
			}
			if !tc.image {
				log, _ := os.ReadFile(j.LogPath)
				if relayArgs != "" || !strings.Contains(jobArgs, "--network none") || !strings.Contains(string(log), "tools-image") {
					t.Errorf("relay %q, job %s, log %s", relayArgs, jobArgs, log)
				}
				return
			}
			if !strings.Contains(answer, "501") || !strings.Contains(answer, "no recording") {
				t.Errorf("the replay server did not answer: %q", answer)
			}
			if !strings.Contains(relayArgs, "--network "+tc.network) || !strings.Contains(relayArgs, "--cap-drop ALL --read-only") {
				t.Errorf("relay: %s", relayArgs)
			}
			_, name, _ := strings.Cut(relayArgs, "--name ")
			name, _, _ = strings.Cut(name, " ")
			if !strings.Contains(jobArgs, "--network container:"+name+" ") || !strings.Contains(removed, name) {
				t.Errorf("relay %s\njob %s\nremoved %s", name, jobArgs, removed)
			}
		})
	}
}
