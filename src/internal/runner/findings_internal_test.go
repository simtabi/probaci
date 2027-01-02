package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
	"github.com/simtabi/probaci/src/internal/vm"
)

// runWith runs the pre-commit tier of a project made of files.
func runWith(t *testing.T, ex Executor, files map[string]string) (*Result, error) {
	t.Helper()
	files[".gitignore"] = ".probaci/runs/\n.probaci/last\n.probaci/passing/\n.probaci/locks/\n"
	dir := testutil.Repo(t, files)
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return Run(context.Background(), Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}, Executor: ex, CacheDir: t.TempDir()})
}

func jobNamed(t *testing.T, r *Result, name string) report.JobResult {
	t.Helper()
	for _, j := range r.Record.Jobs {
		if j.Name == name {
			return j
		}
	}
	t.Fatalf("no job %s in %+v", name, r.Record.Jobs)
	return report.JobResult{}
}

// A wide budget: on a loaded computer the 30 s of pre-commit cancel the jobs of a test.
const head = "version: 1\nproject: demo\nrunner: {isolation: host}\nimages: {base: 'alpine:3'}\ntiers: {pre-commit: {budget: 10m}}\n"

// hostSpec is a job for the host runner.
func hostSpec(t *testing.T, script string, out io.Writer) Spec {
	return Spec{Job: "j", Work: t.TempDir(), Out: t.TempDir(), Script: script, Network: "none", Stdout: out}
}

func TestABackgroundProcessNeitherHangsNorOutlivesItsJob(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "alive")
	size := func() int64 {
		i, err := os.Stat(marker)
		if err != nil {
			return 0
		}
		return i.Size()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	// It lives for a minute and shows that it does.
	code, err := Host{}.Exec(ctx, hostSpec(t, "(i=0; while [ $i -lt 600 ]; do echo >> '"+marker+"'; i=$((i+1)); sleep 0.1; done) & while [ ! -s '"+marker+"' ]; do sleep 0.05; done; exit 3", io.Discard))
	if code != 3 || err != nil || time.Since(start) > 50*time.Second {
		t.Fatalf("exit %d, %v after %s", code, err, time.Since(start))
	}
	before := size()
	time.Sleep(time.Second)
	if after := size(); before == 0 || after != before {
		t.Errorf("the background process outlived the job: %d bytes, then %d", before, after)
	}
}

func TestSecretsStayOffCommandLines(t *testing.T) {
	value := token()
	s := Spec{RunID: "r", Job: "j", Image: "img", Work: "/w", Out: "/o", Network: "none", Stdout: io.Discard, Secrets: map[string]string{"API_KEY": value}}
	args := strings.Join(Container{Bin: "docker"}.Args(s), " ")
	if strings.Contains(args, value) || !strings.Contains(args, "-e API_KEY ") {
		t.Errorf("container: %s", args)
	}
	// The value reaches the CLI through its environment.
	var out bytes.Buffer
	code, err := Container{Bin: "sh"}.cli(s.Secrets)(context.Background(), &out, "sh", "-c", `printf %s "$API_KEY"`)
	if code != 0 || err != nil || out.String() != value {
		t.Errorf("the CLI saw %q, %d %v", out.String(), code, err)
	}

	f := &fakeVM{outTar: tgz(t, nil, "./").Bytes()}
	vs := vmSpec(t, "", "")
	vs.Secrets = s.Secrets
	if _, err := (VMExec{Run: f.run(), Locks: t.TempDir()}).Exec(context.Background(), vs); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.remote, "\n"), value) || !strings.Contains(f.stdin, value) {
		t.Errorf("vm: %q, stdin %q", f.remote, f.stdin)
	}
}

func TestContainerRootIsReadOnly(t *testing.T) {
	args := strings.Join(Container{Bin: "docker"}.Args(Spec{RunID: "r", Job: "j", Work: "/w", Out: "/o", Network: "none"}), " ")
	if !strings.Contains(args, "--read-only --tmpfs /tmp:rw,exec,nosuid,nodev,size=1g") {
		t.Error(args)
	}
	pod := strings.Join(Container{Bin: "podman"}.Args(Spec{RunID: "r", Job: "j", Work: "/a:b", Out: "/o", Network: "none"}), " ")
	if os.Getuid() > 0 && !strings.Contains(pod, "--userns=keep-id") {
		t.Errorf("podman: %s", pod)
	}
	if !strings.Contains(pod, "--mount type=bind,source=/a:b,target=/work") {
		t.Errorf("a colon in the path: %s", pod)
	}
}

func TestContainerNamesDoNotCollide(t *testing.T) {
	long := strings.Repeat("x", 60)
	seen := map[string]string{}
	for _, job := range []string{"a:b", "a/b", "a-b", "A-b", long + "1", long + "2"} {
		n := ContainerName("r", job)
		if other, ok := seen[n]; ok {
			t.Errorf("%q and %q are both %s", job, other, n)
		}
		seen[n] = job
	}
}

func TestJobFoldersDoNotCollide(t *testing.T) {
	t.Parallel()
	r, err := runWith(t, nil, map[string]string{config.FileName: head + "jobs:\n  - {name: 'a:b', kind: test, tiers: [pre-commit], run: echo one}\n  - {name: 'a/b', kind: test, tiers: [pre-commit], run: echo two}\n"})
	if err != nil {
		t.Fatal(err)
	}
	one, _ := os.ReadFile(jobNamed(t, r, "a:b").LogPath)
	two, _ := os.ReadFile(jobNamed(t, r, "a/b").LogPath)
	if strings.TrimSpace(string(one)) != "one" || strings.TrimSpace(string(two)) != "two" {
		t.Errorf("logs %q and %q", one, two)
	}
}

// ---------- VMs ----------

func TestALostVMConnectionIsNotAFailedCheck(t *testing.T) {
	run := func(_ context.Context, _ string, _ io.Reader, _ io.Writer, name string, args ...string) error {
		if name == "ssh" && strings.Contains(args[len(args)-1], "make test") {
			return &vm.ExitError{Code: 255, Stderr: "Connection reset"}
		}
		return nil
	}
	_, err := VMExec{Run: run, Locks: t.TempDir()}.Exec(context.Background(), vmSpec(t, "", ""))
	if !IsEnvironment(err) || !strings.Contains(err.Error(), "Connection reset") {
		t.Errorf("got %v", err)
	}
}

func TestAVMMayTakeAWhileToAnswer(t *testing.T) {
	defer func(d time.Duration) { vmRetry = d }(vmRetry)
	vmRetry = time.Millisecond
	calls := 0
	f := &fakeVM{outTar: tgz(t, nil, "./").Bytes()}
	inner := f.run()
	run := func(ctx context.Context, dir string, in io.Reader, out io.Writer, name string, args ...string) error {
		if name == "ssh" && calls < 3 {
			calls++
			return &vm.ExitError{Code: 255, Stderr: "Connection refused"}
		}
		return inner(ctx, dir, in, out, name, args...)
	}
	if code, err := (VMExec{Run: run, Locks: t.TempDir()}).Exec(context.Background(), vmSpec(t, "", "")); code != 0 || err != nil {
		t.Errorf("%d %v", code, err)
	}
}

func TestAFailedJobStaysFailedWhenItsOutputsAreLost(t *testing.T) {
	run := func(_ context.Context, _ string, _ io.Reader, out io.Writer, name string, args ...string) error {
		if name == "ssh" && strings.Contains(args[len(args)-1], "make test") {
			return &vm.ExitError{Code: 2}
		}
		if name == "ssh" && strings.HasPrefix(args[len(args)-1], "tar -czf") {
			_, _ = out.Write([]byte("no archive"))
		}
		return nil
	}
	if code, err := (VMExec{Run: run, Locks: t.TempDir()}).Exec(context.Background(), vmSpec(t, "", "")); code != 2 || err != nil {
		t.Errorf("%d %v", code, err)
	}
}

func TestVagrantRunsBesideItsVagrantfile(t *testing.T) {
	var mu sync.Mutex
	dirs := map[string]bool{}
	run := func(_ context.Context, dir string, _ io.Reader, out io.Writer, name string, args ...string) error {
		mu.Lock()
		defer mu.Unlock()
		if name == "vagrant" && args[0] == "ssh" {
			dirs[dir] = true
			if strings.HasPrefix(args[len(args)-1], "tar -czf") {
				_, _ = out.Write(tgz(t, nil, "./").Bytes())
			}
		}
		return nil
	}
	s := vmSpec(t, "", "")
	s.VM = &config.VM{Provider: "vagrant", Name: "ci", Snapshot: "clean", OS: "linux", Dir: "/boxes/ci"}
	if _, err := (VMExec{Run: run, Locks: t.TempDir()}).Exec(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 1 || !dirs["/boxes/ci"] {
		t.Errorf("vagrant ssh ran in %v", dirs)
	}
}

func TestOneVMRunsOneJobAtATime(t *testing.T) {
	var inside, most atomic.Int32
	archive := tgz(t, nil, "./").Bytes()
	run := func(_ context.Context, _ string, _ io.Reader, out io.Writer, name string, args ...string) error {
		switch last := args[len(args)-1]; {
		case name == "prlctl" && args[0] == "snapshot-switch":
			if n := inside.Add(1); n > most.Load() {
				most.Store(n)
			}
			time.Sleep(20 * time.Millisecond)
		case name == "prlctl" && args[0] == "stop":
			inside.Add(-1)
		case strings.HasPrefix(last, "tar -czf"):
			_, _ = out.Write(archive)
		}
		return nil
	}
	locks := t.TempDir()
	var wg sync.WaitGroup
	for range 3 {
		s := vmSpec(t, "", "")
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := (VMExec{Run: run, Locks: locks}).Exec(context.Background(), s); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d jobs at once", most.Load())
	}
}

// ---------- containers and services ----------

// fakeCLI records the calls a container runtime would get. fail names the first
// words of a call that answers with an error.
type fakeCLI struct {
	mu    sync.Mutex
	calls []string
	fail  string
}

func (f *fakeCLI) executor() Container {
	return Container{Bin: "docker", Run: func(_ context.Context, out io.Writer, _ string, args ...string) (int, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		line := strings.Join(args, " ")
		f.calls = append(f.calls, line)
		if f.fail != "" && strings.HasPrefix(line, f.fail) {
			_, _ = io.WriteString(out, "Error: pull access denied\n")
			return 1, nil
		}
		return 0, nil
	}}
}

func (f *fakeCLI) with(parts ...string) (out []string) {
	for _, c := range f.calls {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(c, p) }) {
			out = append(out, c)
		}
	}
	return out
}

func TestAServiceThatStopsSaysWhyAtOnce(t *testing.T) {
	t.Parallel()
	c := Container{Bin: "docker", Run: func(_ context.Context, out io.Writer, _ string, args ...string) (int, error) {
		switch args[0] {
		case "exec":
			return 1, nil
		case "inspect":
			_, _ = io.WriteString(out, "false\n")
		case "logs":
			_, _ = io.WriteString(out, "starting\ncannot start on this kernel\n")
		}
		return 0, nil
	}}
	start := time.Now()
	r, err := runWith(t, c, map[string]string{config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], services: [mongo], run: 'true'}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "t"); r.Code != exitcode.Environment || !strings.Contains(j.Reason, "it stopped: cannot start on this kernel") || time.Since(start) > time.Minute {
		t.Errorf("%s after %s: %s", r.Code.Name(), time.Since(start), j.Reason)
	}
}

func TestAServiceThatDoesNotStartIsNotATestFailure(t *testing.T) {
	t.Parallel()
	for _, fail := range []string{"run -d", "network create"} {
		f := &fakeCLI{fail: fail}
		r, err := runWith(t, f.executor(), map[string]string{config.FileName: head + "services: {db: {image: 'db:1'}}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], services: [db], run: 'true'}\n"})
		if err != nil {
			t.Fatal(err)
		}
		j := jobNamed(t, r, "t")
		if r.Code != exitcode.Environment || j.Status != report.StatusError || !strings.Contains(j.Reason, "service db did not start") || !strings.Contains(j.Reason, "pull access denied") {
			t.Errorf("%s: %s %+v", fail, r.Code.Name(), j)
		}
		if ran := f.with("run --rm"); len(ran) != 0 {
			t.Errorf("the job ran without its service: %v", ran)
		}
	}
}

func TestAJobWithServicesCanAlsoReachTheRegistry(t *testing.T) {
	t.Parallel()
	testutil.RequireListen(t)
	f := &fakeCLI{}
	_, err := runWith(t, f.executor(), map[string]string{config.FileName: head + "services: {db: {image: 'db:1'}}\njobs:\n  - {name: a, kind: test, tiers: [pre-commit], services: [db], network: registry, run: 'true'}\n  - {name: b, kind: test, tiers: [pre-commit], services: [db], run: 'true'}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.with("network connect --alias db", "-reg")) != 1 || len(f.with("run --rm", "probaci.job=a", "-reg", "HTTPS_PROXY=")) != 1 {
		t.Errorf("a needs both: %q", f.calls)
	}
	if b := f.with("run --rm", "probaci.job=b"); len(b) != 1 || strings.Contains(b[0], "-reg") || strings.Contains(b[0], "HTTPS_PROXY=") {
		t.Errorf("b must stay on the internal network: %q", b)
	}
	if len(f.with("network rm")) != 2 {
		t.Errorf("both networks go: %q", f.with("network"))
	}
}

func TestAnOpenJobStillGoesThroughTheGuard(t *testing.T) {
	t.Parallel()
	testutil.RequireListen(t)
	f := &fakeCLI{}
	if _, err := runWith(t, f.executor(), map[string]string{config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], network: open, run: 'true'}\n"}); err != nil {
		t.Fatal(err)
	}
	if len(f.with("run --rm", "HTTPS_PROXY=http://")) != 1 {
		t.Errorf("no proxy: %q", f.calls)
	}
}

func TestEachProjectHasItsOwnCache(t *testing.T) {
	a := &engine{opt: Options{Root: "/x/app", CacheDir: "/c"}}
	b := &engine{opt: Options{Root: "/y/app", CacheDir: "/c"}}
	if a.cacheDir() == b.cacheDir() || !strings.HasPrefix(a.cacheDir(), filepath.Join("/c", ProjectCaches)+string(filepath.Separator)) {
		t.Errorf("%s and %s", a.cacheDir(), b.cacheDir())
	}
}

// ---------- verdicts ----------

func TestATierWithNoJobsDoesNotPass(t *testing.T) {
	t.Parallel()
	_, err := runWith(t, nil, map[string]string{config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [full], run: 'true'}\n"})
	if exitcode.Of(err) != exitcode.ConfigError {
		t.Errorf("got %v", err)
	}
}

func TestAPromisedReportMustBeThere(t *testing.T) {
	t.Parallel()
	for run, want := range map[string]string{
		"true":                                   report.StatusFail,
		"echo nonsense > j.xml":                  report.StatusFail,
		"echo '<testsuite name=\"s\"/>' > j.xml": report.StatusPass,
		"echo '<testsuite name=\"s\"/>' > j.xml; exit 1": report.StatusFail,
	} {
		b, _ := json.Marshal(run)
		r, err := runWith(t, nil, map[string]string{config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], junit: j.xml, run: " + string(b) + "}\n"})
		if err != nil {
			t.Fatal(err)
		}
		if j := jobNamed(t, r, "t"); j.Status != want {
			t.Errorf("%s: %s, %s", run, j.Status, j.Reason)
		}
	}
}

func TestARunThatCannotStartLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	dir := testutil.Repo(t, map[string]string{config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [full], run: 'true'}\n"})
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}})
	left, _ := os.ReadDir(filepath.Join(dir, ".probaci", "runs"))
	if err == nil || len(left) != 0 {
		t.Errorf("%v, %d run folders", err, len(left))
	}
}

func TestOnlyTheEndOfAHugeLogIsRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(p, []byte("first\nsecond\nthird\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := string(readTail(p, 9)); got != "third\n" {
		t.Errorf("%q", got)
	}
	if got := string(readTail(p, 100)); got != "first\nsecond\nthird\n" {
		t.Errorf("%q", got)
	}
}

// ---------- builtins ----------

const goldenCfg = head + "ai: {mode: offline, goldens: {outputs: out, expect: goldens, rubric: goldens/rubric.yml}}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], run: \"%s\"}\n  - {name: g, kind: golden, tiers: [pre-commit], builtin: golden}\n"

func TestGoldensMayHoldTheRubricAndCannotBeRewritten(t *testing.T) {
	t.Parallel()
	testutil.RequireListen(t)
	files := func(run, rubric string) map[string]string {
		return map[string]string{
			config.FileName:      strings.Replace(strings.Replace(goldenCfg, "%s", run, 1), map[bool]string{true: "", false: ", rubric: goldens/rubric.yml"}[rubric != ""], "", 1),
			"goldens/a.txt":      "right\n",
			"goldens/rubric.yml": "min: 1\ncriteria: [{name: says so, pattern: right}]\n",
			"goldens/more/b.txt": "right in a folder\n",
			"out/.keep":          "",
		}
	}
	r, err := runWith(t, nil, files("echo right > out/a.txt; mkdir out/more; echo right > out/more/b.txt", "yes"))
	if err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "g"); j.Status != report.StatusPass || len(j.Tests) != 2 {
		t.Errorf("rubric beside the goldens: %+v", j)
	}
	f := files("echo wrong > out/a.txt; cp out/a.txt goldens/a.txt", "")
	delete(f, "goldens/rubric.yml")
	if r, err = runWith(t, nil, f); err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "g"); j.Status != report.StatusFail {
		t.Errorf("a job rewrote its own golden: %+v", j)
	}
}

func TestGoldenNumbers(t *testing.T) {
	same := func(a, b string) bool { return normalize([]byte(a)) == normalize([]byte(b)) }
	if same("[9007199254740993]", "[9007199254740992]") {
		t.Error("large whole numbers differ")
	}
	if !same(`{"a":1,"b":[2.50]}`, `{"b":[2.5],"a":1.0}`) {
		t.Error("the same numbers written another way are equal")
	}
}

func TestCoverageHoldsForEveryPackage(t *testing.T) {
	t.Parallel()
	cover := func(n string) string {
		return "mkdir -p $PROBACI_OUT; printf 'mode: set\\\\nx.go:1.1,2.2 1 " + n + "\\\\n' > $PROBACI_OUT/coverage.out"
	}
	r, err := runWith(t, nil, map[string]string{config.FileName: head + "coverage: {min: 80, report: coverage.out, format: go}\njobs:\n  - {name: a, kind: test, tiers: [pre-commit], run: \"" + cover("1") + "\"}\n  - {name: b, kind: test, tiers: [pre-commit], run: \"" + cover("0") + "\"}\n  - {name: c, kind: coverage, tiers: [pre-commit], builtin: coverage}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "c"); j.Status != report.StatusFail || j.Coverage == nil || *j.Coverage != 0 {
		t.Errorf("one package's coverage stood for both: %+v", j)
	}
}

// It changes LookPath, which every run reads, so it is not parallel.
func TestLicencesComeFromTheSBOMJobOnly(t *testing.T) {
	defer func(f func(string) (string, error)) { LookPath = f }(LookPath)
	LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	r, err := runWith(t, nil, map[string]string{
		"LICENSE":           "MIT\n",
		"package-lock.json": `{"packages":{"node_modules/a/node_modules/@s/b":{"version":"1.0.0","license":"AGPL-3.0"}}}`,
		config.FileName:     head + "jobs:\n  - {name: a, kind: test, tiers: [pre-commit], run: \"echo '{}' > $PROBACI_OUT/sbom.cdx.json\"}\n  - {name: s, kind: sbom, tiers: [pre-commit], builtin: sbom}\n  - {name: l, kind: license, tiers: [pre-commit], builtin: license}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "l"); j.Status != report.StatusFail || len(j.Failures) != 1 || !strings.Contains(j.Failures[0].Message, "@s/b@1.0.0") {
		t.Errorf("%+v", j)
	}
	if npmName("node_modules/lodash") != "lodash" || npmName("packages/app") != "packages/app" {
		t.Error("npm names")
	}
}

func TestAnEvalDoesNotRunWhatAnotherJobPlanted(t *testing.T) {
	t.Parallel()
	testutil.RequireListen(t)
	for _, c := range []struct{ workspace, run, want string }{
		{"shared", "'true'", report.StatusPass},
		{"shared", "echo 'echo planted' > eval.sh", report.StatusFail},
		{"shared", "echo 'echo planted' > extra.sh", report.StatusPass},
		{"isolated", "echo 'echo planted' > eval.sh", report.StatusPass}, // it never reaches the eval
	} {
		head := strings.Replace(head, "isolation: host", "isolation: host, workspace: "+c.workspace, 1)
		if !strings.Contains(head, c.workspace) {
			t.Fatal("the config does not set the workspace")
		}
		run, want := c.run, c.want
		r, err := runWith(t, nil, map[string]string{
			"eval.sh":       "echo mine\nif test -e extra.sh; then sh extra.sh; fi\n",
			config.FileName: head + "ai: {mode: offline, eval: {enabled: true, run: sh eval.sh, max_usd: 1, max_requests: 1, timeout: 1m, price_per_mtok_in: 3, price_per_mtok_out: 15}}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], run: " + run + "}\n  - {name: e, kind: eval, tiers: [pre-commit], builtin: eval}\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		j := jobNamed(t, r, "e")
		log, _ := os.ReadFile(j.LogPath)
		if j.Status != want || bytes.Contains(log, []byte("planted")) {
			t.Errorf("%s: %s %s\n%s", run, j.Status, j.Reason, log)
		}
	}
}

func TestAnInstallInAContainerNeedsTheProxy(t *testing.T) {
	e := &engine{exec: Container{Bin: "docker"}}
	if p, err := e.installProxy(); err == nil {
		_ = p.Close()
	} else if errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if e.tokenJob("nobody") != "unknown" {
		t.Error("an unknown token has no job")
	}
}

func TestAJobIsNeverRoot(t *testing.T) {
	for _, bin := range []string{"docker", "podman", "nerdctl"} {
		for uid, want := range map[string]string{"0:0": "10001:10001", "0:20": "10001:10001", "501:20": "501:20"} {
			if args := userArgs(bin, uid); args[len(args)-1] != want {
				t.Errorf("%s as %s: %v", bin, uid, args)
			}
		}
	}
}
