package runner_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func gitRepoFromFixture(t *testing.T, name string) string {
	t.Helper()
	dir := testutil.CopyFixture(t, name)
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "fixture")
	return dir
}

func run(t *testing.T, dir, tier string, mut func(*plan.Request)) *runner.Result {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	req := plan.Request{Tier: tier}
	if mut != nil {
		mut(&req)
	}
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: req})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func job(r *report.Record, name string) report.JobResult {
	for _, j := range r.Jobs {
		if j.Name == name {
			return j
		}
	}
	return report.JobResult{}
}

func needGo(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
}

func gitPath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The agent loop: run, read a precise failure, fix, re-run only what failed,
// then run the whole tier.
func TestFixAndRetryLoop(t *testing.T) {
	t.Parallel()
	needGo(t)
	dir := gitRepoFromFixture(t, "go-app")
	res := run(t, dir, "pre-push", nil)
	if res.Code != exitcode.CheckFailed {
		t.Fatalf("want check_failed, got %s: %+v", res.Code.Name(), res.Agent)
	}
	var f report.Failure
	for _, x := range res.Agent.Failures {
		if x.Test != "" {
			f = x
		}
	}
	if !strings.HasSuffix(f.Test, "TestAdd") || f.File != "calc_test.go" || f.Line != 7 || !strings.Contains(f.Message, "want 5") {
		t.Fatalf("failure not precise enough for an agent: %+v", res.Agent.Failures)
	}
	if res.Record.TestCount != 2 || len(res.Record.TestsExecuted) != 2 {
		t.Fatalf("tests executed: %v", res.Record.TestsExecuted)
	}
	if res.Record.RecordHash == "" || res.Record.Signature == nil || res.Record.ConfigHash == "" {
		t.Fatal("record must carry config hash, record hash and signature")
	}
	if err := report.Verify(*res.Record); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"record.json", "report.json", "junit.xml", "results.sarif", "summary.txt"} {
		if _, err := os.Stat(filepath.Join(res.Record.Dir, p)); err != nil {
			t.Errorf("missing %s", p)
		}
	}
	if _, err := os.Stat(filepath.Join(res.Record.Dir, "work")); !os.IsNotExist(err) {
		t.Error("the snapshot should be removed after the run")
	}

	testutil.Write(t, dir, map[string]string{"calc.go": "package goapp\n\n// Add returns a+b.\nfunc Add(a, b int) int { return a + b }\n"})
	last := res.Record
	res = run(t, dir, "pre-push", func(r *plan.Request) { r.OnlyFailed, r.Last = true, last })
	if res.Code != exitcode.Pass {
		t.Fatalf("after the fix: %s %+v", res.Code.Name(), res.Agent)
	}
	if !res.Record.Selection.Partial || job(res.Record, "vet").Status != report.StatusSkipped || job(res.Record, "guardrails").Status != report.StatusPass {
		t.Fatalf("--only-failed must skip passed jobs but keep guardrails: %+v", res.Record.Jobs)
	}

	testutil.Git(t, dir, "commit", "-qam", "fix Add")
	res = run(t, dir, "pre-push", nil)
	if res.Code != exitcode.Pass || res.Record.Selection.Partial {
		t.Fatalf("whole tier: %s %+v", res.Code.Name(), res.Agent)
	}
	if c := job(res.Record, "coverage").Coverage; c == nil || *c < 50 {
		t.Fatalf("coverage not computed: %+v", job(res.Record, "coverage"))
	}

	// Dropping a test is caught twice: the diff (tests-removed) and the count
	// against the last passing run.
	testutil.Write(t, dir, map[string]string{"calc_test.go": "package goapp\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Error(\"add\")\n\t}\n}\n"})
	res = run(t, dir, "pre-push", nil)
	if res.Code != exitcode.Guardrail {
		t.Fatalf("dropping a test must be a guardrail violation, got %s", res.Code.Name())
	}
	rules := map[string]bool{}
	for _, v := range res.Record.Guardrails {
		rules[v.Rule] = true
	}
	if !rules["tests-removed"] || !rules["test-count-dropped"] || !rules["tests-not-executed"] {
		t.Fatalf("rules: %v", rules)
	}
}

func TestCheatingRunFails(t *testing.T) {
	t.Parallel()
	src := testutil.Fixture(t, "cheating")
	dir := t.TempDir()
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	cp := func(from string) {
		entries, _ := os.ReadDir(from)
		for _, e := range entries {
			b, _ := os.ReadFile(filepath.Join(from, e.Name()))
			_ = os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644)
		}
	}
	cp(filepath.Join(src, "base"))
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "base")
	cp(filepath.Join(src, "cheat"))
	_ = os.Remove(filepath.Join(dir, "extra_test.go"))
	res := run(t, dir, "pre-push", nil)
	if res.Code != exitcode.Guardrail || res.Record.ExitName != "guardrail_violation" {
		t.Fatalf("the cheating fixture must exit 5, got %d %s", res.Code, res.Code.Name())
	}
	if len(res.Agent.Guardrails) < 6 {
		t.Fatalf("agent report should list the violations: %+v", res.Agent.Guardrails)
	}
}

func cfgFor(t *testing.T, dir, yaml string) *config.Config {
	t.Helper()
	testutil.Write(t, dir, map[string]string{config.FileName: yaml})
	c, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFlakyRetryTimeoutMissingToolAndMasking(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "attempted")
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	secret := hex.EncodeToString(b)
	t.Setenv("PBC_RUNNER_TEST_TOKEN", secret)
	cfg := cfgFor(t, dir, `version: 1
runner: {isolation: host, parallel: 4}
secrets:
  TOKEN: {from: env, ref: PBC_RUNNER_TEST_TOKEN}
jobs:
  - name: flaky
    kind: test
    tiers: [pre-push]
    retries: 1
    run: 'if [ -f "`+marker+`" ]; then exit 0; fi; touch "`+marker+`"; echo "x_test.go:3: first attempt fails"; exit 1'
  - name: slow
    kind: test
    tiers: [pre-push]
    timeout: 1s
    run: sleep 90
  - name: needs-tool
    kind: lint
    tiers: [pre-push]
    tool: definitely-not-a-real-tool-xyz
    run: definitely-not-a-real-tool-xyz
  - name: leaky
    kind: lint
    tiers: [pre-push]
    secrets: [TOKEN]
    run: 'echo "token is $TOKEN"; echo "a.go:1: leaked $TOKEN"; exit 1'
`)
	start := time.Now()
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-push"}})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 45*time.Second {
		t.Fatal("the timed-out job was not killed")
	}
	if j := job(res.Record, "flaky"); j.Status != report.StatusFlaky || j.Attempts != 2 {
		t.Fatalf("flaky: %+v", j)
	}
	if len(res.Record.Flaky) == 0 {
		t.Fatal("a retry must always be reported")
	}
	if j := job(res.Record, "slow"); j.Status != report.StatusTimeout || len(j.Failures) != 1 || !strings.HasPrefix(j.Failures[0].Message, "timed out after") {
		t.Fatalf("slow: %+v", j)
	}
	if j := job(res.Record, "needs-tool"); j.Status != report.StatusError {
		t.Fatalf("a missing tool is an environment error, never a skip: %+v", j)
	}
	leaky := job(res.Record, "leaky")
	log, _ := os.ReadFile(leaky.LogPath)
	recordBytes, _ := os.ReadFile(filepath.Join(res.Record.Dir, "record.json"))
	reportBytes, _ := os.ReadFile(filepath.Join(res.Record.Dir, "report.json"))
	for name, b := range map[string][]byte{"log": log, "record": recordBytes, "report": reportBytes} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("secret leaked into the %s", name)
		}
	}
	if !strings.Contains(string(log), "token is ***") {
		t.Fatalf("secret not masked in log: %s", log)
	}
	// Worst code wins: timeout(6) and environment(4) and fail(1) -> environment.
	if res.Code != exitcode.Environment {
		t.Fatalf("exit %s", res.Code.Name())
	}
}

func TestConcurrentRunsAreIsolated(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := cfgFor(t, dir, "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: a, kind: lint, tiers: [pre-commit], run: 'echo $PROBACI_OUT > \"$PROBACI_OUT/where\"; sleep 0.3'}\n")
	var wg sync.WaitGroup
	ids := make([]string, 4)
	outs := make([]string, 4)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}})
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = res.Record.ID
			outs[i] = job(res.Record, "a").OutDir
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for i := range ids {
		if ids[i] == "" || seen[ids[i]] || seen[outs[i]] {
			t.Fatalf("runs shared an ID or output dir: %v %v", ids, outs)
		}
		seen[ids[i]], seen[outs[i]] = true, true
	}
}

func TestCancelStopsRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := cfgFor(t, dir, "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: a, kind: test, tiers: [pre-push], run: sleep 90}\n")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	start := time.Now()
	res, err := runner.Run(ctx, runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-push"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != exitcode.Cancelled || time.Since(start) > 45*time.Second {
		t.Fatalf("got %s after %v", res.Code.Name(), time.Since(start))
	}
}

func TestLLMAppRunsOfflineFromRecordings(t *testing.T) {
	t.Parallel()
	testutil.RequireListen(t)
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not on PATH")
	}
	dir := gitRepoFromFixture(t, "llm-app")
	res := run(t, dir, "pre-push", nil)
	if res.Code != exitcode.Pass {
		t.Fatalf("recorded run should pass: %+v", res.Agent)
	}
	if g := job(res.Record, "golden"); len(g.Tests) != 1 || g.Tests[0].Status != "pass" {
		t.Fatalf("golden: %+v", g)
	}
	// A prompt change without a new recording must fail, not call the real API.
	b, _ := os.ReadFile(filepath.Join(dir, "summarise.sh"))
	testutil.Write(t, dir, map[string]string{"summarise.sh": strings.Replace(string(b), "saves money", "saves time", 1)})
	res = run(t, dir, "pre-push", nil)
	if res.Code == exitcode.Pass {
		t.Fatal("an unrecorded model call must fail the run")
	}
	missing := false
	for _, f := range res.Agent.Failures {
		if f.Rule == "missing-recording" {
			missing = true
		}
	}
	if !missing {
		t.Fatalf("missing recording should be reported: %+v", res.Agent.Failures)
	}
}

// ---------- container runner ----------

func TestContainerArgsAreTheSandbox(t *testing.T) {
	c := runner.Container{Bin: "docker"}
	args := strings.Join(c.Args(runner.Spec{RunID: "R1", Job: "go:test", Image: "golang@sha256:abc", Work: "/w", Out: "/o", Script: "go test", Network: "none", CPUs: "2", Memory: "4g"}), " ")
	for _, want := range []string{"run --rm", "--name probaci-r1-go-test", "--network none", "--cap-drop ALL", "--security-opt no-new-privileges", "--pids-limit 1024", "--cpus 2", "--memory 4g", "-v /w:/work", "-v /o:/out", "--label probaci.run=R1", "--label probaci.owner=" + runner.Owner(), "--init ", "--read-only "} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	if strings.Contains(args, "docker.sock") || strings.Contains(args, "--privileged") {
		t.Fatalf("the host runtime socket must never be mounted: %s", args)
	}
	reg := strings.Join(c.Args(runner.Spec{RunID: "R1", Job: "i", Image: "x", Work: "/w", Out: "/o", Script: "npm ci", Network: "registry", Proxy: "http://tok@host.docker.internal:1"}), " ")
	if !strings.Contains(reg, "HTTPS_PROXY=http://tok@host.docker.internal:1") || strings.Contains(reg, "--network none") {
		t.Fatalf("registry mode must route through the proxy: %s", reg)
	}
	if cached := strings.Join(c.Args(runner.Spec{RunID: "R1", Job: "i", Image: "x", Work: "/w", Out: "/o", Caches: "/c", Network: "none"}), " "); !strings.Contains(cached, "GOPATH=/cache/go ") {
		t.Errorf("go run needs to write to GOPATH, and the image's own is read-only: %s", cached)
	}
	emu := strings.Join(c.Args(runner.Spec{RunID: "R1", Job: "i", Image: "x", Work: "/w", Out: "/o", Network: "none", Platform: "linux/amd64"}), " ")
	if !strings.Contains(emu, "--platform linux/amd64") {
		t.Fatal("platform not passed")
	}
}

func TestContainerExecStatuses(t *testing.T) {
	var calls [][]string
	fake := func(ctx context.Context, w io.Writer, name string, args ...string) (int, error) {
		calls = append(calls, args)
		if args[0] == "run" && strings.Contains(strings.Join(args, " "), "bad-image") {
			if strings.Contains(strings.Join(args, " "), "limited") {
				_, _ = io.WriteString(w, "docker: error from registry: You have reached your unauthenticated pull rate limit.\n")
			}
			return 125, nil
		}
		if args[0] == "run" && strings.Contains(strings.Join(args, " "), "slow") {
			<-ctx.Done()
			return -1, ctx.Err()
		}
		return 3, nil
	}
	c := runner.Container{Bin: "docker", Run: fake}
	code, err := c.Exec(context.Background(), runner.Spec{RunID: "r", Job: "j", Image: "img", Stdout: io.Discard, Network: "none"})
	if code != 3 || err != nil {
		t.Fatalf("exit status not propagated: %d %v", code, err)
	}
	if _, err := c.Exec(context.Background(), runner.Spec{RunID: "r", Job: "j", Image: "bad-image", Stdout: io.Discard}); !runner.IsEnvironment(err) {
		t.Fatalf("125 must be an environment error: %v", err)
	}
	if _, err := c.Exec(context.Background(), runner.Spec{RunID: "r", Job: "j", Image: "bad-image-limited", Stdout: io.Discard}); !runner.IsEnvironment(err) || !strings.Contains(err.Error(), "no more images for now") {
		t.Fatalf("a registry's limit is not named: %v", err)
	}
	if _, err := c.Exec(context.Background(), runner.Spec{RunID: "r", Job: "j", Stdout: io.Discard}); !runner.IsEnvironment(err) {
		t.Fatal("no image must be an environment error")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	calls = nil
	_, err = c.Exec(ctx, runner.Spec{RunID: "r", Job: "slow", Image: "img", Stdout: io.Discard})
	if !errors.Is(err, context.DeadlineExceeded) || len(calls) != 2 || calls[1][0] != "rm" {
		t.Fatalf("a cancelled job must remove its container: %v %v", err, calls)
	}
}

// The tools image is built on this machine, never pulled: the run passes
// --pull never, and a missing image stops the job with the build command
// instead of a pull.
func TestToolsImageIsNeverPulled(t *testing.T) {
	c := runner.Container{Bin: "docker"}
	spec := runner.Spec{RunID: "R1", Job: "shellcheck", Image: config.ToolsImage, Work: "/w", Out: "/o", Script: "true", Network: "none"}
	args := strings.Join(c.Args(spec), " ")
	if !strings.Contains(args, "--pull never --entrypoint sh "+config.ToolsImage+" -c") {
		t.Fatalf("the tools image must run with --pull never: %s", args)
	}
	if other := strings.Join(c.Args(runner.Spec{RunID: "R1", Job: "j", Image: "golang@sha256:abc", Work: "/w", Out: "/o", Network: "none"}), " "); strings.Contains(other, "--pull") {
		t.Fatalf("a registry image keeps the runtime's pull policy: %s", other)
	}

	var calls [][]string
	present := false
	fake := func(ctx context.Context, w io.Writer, name string, args ...string) (int, error) {
		calls = append(calls, args)
		if args[0] == "image" && args[1] == "inspect" && !present {
			return 1, nil
		}
		return 0, nil
	}
	c = runner.Container{Bin: "docker", Run: fake}
	spec.Stdout = io.Discard
	_, err := c.Exec(context.Background(), spec)
	if !runner.IsEnvironment(err) || !strings.Contains(err.Error(), "make -C ~/src/probaci tools-image") {
		t.Fatalf("a missing tools image must be an environment error naming the build: %v", err)
	}
	for _, call := range calls {
		if call[0] == "run" || call[0] == "pull" {
			t.Fatalf("nothing may run or pull before the image exists: %v", calls)
		}
	}
	present, calls = true, nil
	if code, err := c.Exec(context.Background(), spec); code != 0 || err != nil || len(calls) != 2 || calls[1][0] != "run" {
		t.Fatalf("a present tools image must run: %d %v %v", code, err, calls)
	}
}

func TestNoRuntimeIsEnvironmentError(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	cfg := cfgFor(t, dir, "version: 1\nrunner: {runtime: nerdctl}\njobs:\n  - {name: a, kind: lint, tiers: [pre-commit], run: 'true'}\n")
	t.Setenv("PATH", t.TempDir())
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != exitcode.Environment || len(res.Agent.Failures) == 0 || res.Agent.Next[0] != "probaci doctor" {
		t.Fatalf("got %s %+v", res.Code.Name(), res.Agent)
	}
}

func TestNetworkFailureIsEnvironment(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := cfgFor(t, dir, `version: 1
runner: {isolation: host}
jobs:
  - {name: audit, kind: audit, tiers: [pre-push], network: registry, run: 'echo "Get https://vuln.go.dev: dial tcp: lookup vuln.go.dev: no such host"; exit 1'}
  - {name: offline, kind: test, tiers: [pre-push], run: 'echo "x.go:1: no such host in fixture text"; exit 1'}
`)
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-push"}})
	if err != nil {
		t.Fatal(err)
	}
	if j := job(res.Record, "audit"); j.Status != report.StatusError || !strings.Contains(j.Reason, "network") {
		t.Fatalf("a network failure on a networked job is an environment error: %+v", j)
	}
	if j := job(res.Record, "offline"); j.Status != report.StatusFail {
		t.Fatalf("a job without network keeps its real failure: %+v", j)
	}
}
