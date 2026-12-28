package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/aiproxy"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const oneInstall = "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], timeout: 5s, install: \"INSTALL\", run: 'true'}\n"

func TestAnInstallThatCannotWorkIsNotAFailedCheck(t *testing.T) {
	t.Parallel()
	for install, want := range map[string]struct {
		status string
		code   exitcode.Code
	}{
		"sleep 60": {report.StatusTimeout, exitcode.Timeout},
		"echo 'npm error code ENOTFOUND getaddrinfo ENOTFOUND registry.npmjs.org' >&2; exit 1": {report.StatusError, exitcode.Environment},
		"echo 'no such package' >&2; exit 1":                                                   {report.StatusFail, exitcode.CheckFailed},
	} {
		r, err := runWith(t, nil, map[string]string{config.FileName: head + strings.Replace(oneInstall, "INSTALL", install, 1)})
		if err != nil {
			t.Fatal(err)
		}
		if j := jobNamed(t, r, "t"); j.Status != want.status || r.Code != want.code {
			t.Errorf("%s: %s, exit %s, %+v", install, j.Status, r.Code.Name(), j.Failures)
		}
	}
}

func TestACancelledInstallIsACancelledRun(t *testing.T) {
	t.Parallel()
	dir := testutil.Repo(t, map[string]string{config.FileName: head + strings.Replace(strings.Replace(oneInstall, "timeout: 5s", "timeout: 1m", 1), "INSTALL", "echo begun; sleep 20", 1)})
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	begun := func(e Event) {
		if e.Text == "begun" {
			cancel()
		}
	}
	r, err := Run(ctx, Options{Events: begun, Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "t"); j.Status != report.StatusCancelled || r.Code != exitcode.Cancelled {
		t.Errorf("%s, exit %s", j.Status, r.Code.Name())
	}
}

func TestInstallsThatStartAlikeKeepTheirOwnLogs(t *testing.T) {
	t.Parallel()
	r, err := runWith(t, nil, map[string]string{config.FileName: strings.Replace(head, "isolation: host", "isolation: host, parallel: 1", 1) +
		"jobs:\n  - {name: a, kind: test, tiers: [pre-commit], install: 'echo first broke; exit 1', run: 'true'}\n  - {name: b, kind: test, tiers: [pre-commit], install: 'echo second worked', run: 'true'}\n"})
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`\(log: (.+)\)`).FindStringSubmatch(jobNamed(t, r, "a").Failures[0].Message)
	if named == nil {
		t.Fatal("the failure names no log")
	}
	if b, _ := os.ReadFile(named[1]); !strings.Contains(string(b), "first broke") || strings.Contains(string(b), "second") {
		t.Errorf("the log it names holds %q", b)
	}
}

func TestWhatAnEvalWritesIsMasked(t *testing.T) {
	testutil.RequireListen(t)
	value := testutil.Hex(t, 16)
	t.Setenv("PBC_TEST_EVAL", value)
	r, err := runWith(t, nil, map[string]string{
		"eval.sh":       "env > \"$PROBACI_OUT/debug.txt\"\n",
		config.FileName: head + "secrets: {K: {from: env, ref: PBC_TEST_EVAL}}\nai: {eval: {enabled: true, run: sh eval.sh, secrets: [K], max_usd: 1, max_requests: 1, timeout: 1m, price_per_mtok_in: 3, price_per_mtok_out: 15}}\njobs:\n  - {name: e, kind: eval, tiers: [pre-commit], builtin: eval}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	j := jobNamed(t, r, "e")
	b, err := os.ReadFile(filepath.Join(j.OutDir, "debug.txt"))
	if err != nil || !strings.Contains(string(b), "K="+secrets.Mask) || strings.Contains(string(b), value) {
		t.Errorf("%s, %v: masked=%v", j.Status, err, !strings.Contains(string(b), value))
	}
}

func TestARetryIsJudgedByItsOwnReports(t *testing.T) {
	t.Parallel()
	report1 := `<testsuite><testcase name="a"><failure message="no"/></testcase></testsuite>`
	report2 := `<testsuite><testcase name="a"/></testsuite>`
	for name, c := range map[string]struct{ second, want string }{
		"another file":  {"cp good.xml reports/two.xml", report.StatusFlaky},
		"no file":       {"true", report.StatusFail},
		"the same file": {"cp good.xml reports/one.xml", report.StatusFlaky},
	} {
		r, err := runWith(t, nil, map[string]string{
			"bad.xml": report1, "good.xml": report2, "reports/keep": "",
			"t.sh":          "if test -e tried; then " + c.second + "; exit 0; fi\ntouch tried\ncp bad.xml reports/one.xml\nexit 1\n",
			config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], retries: 1, junit: 'reports/*.xml', run: sh t.sh}\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		if j := jobNamed(t, r, "t"); j.Status != c.want {
			t.Errorf("%s: %s %s", name, j.Status, j.Reason)
		}
	}
}

// Each member of an npm workspace names an install in the root, which one is enough for.
func TestMembersThatInstallFromTheirRootDoSoOnce(t *testing.T) {
	t.Parallel()
	r, err := runWith(t, nil, map[string]string{"a/keep": "", "b/keep": "", config.FileName: head + "jobs:\n" +
		"  - {name: a, kind: test, tiers: [pre-commit], dir: a, install: 'cd .. && echo once >> installs', run: 'test \"$(cat ../installs)\" = once'}\n" +
		"  - {name: b, kind: test, tiers: [pre-commit], dir: b, install: 'cd .. && echo once >> installs', run: 'test \"$(cat ../installs)\" = once'}\n"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if j := jobNamed(t, r, name); j.Status != report.StatusPass {
			t.Errorf("%s: %s %s", name, j.Status, j.Reason)
		}
	}
}

// A build tool does not repeat the part that had passed, nor report it again.
func TestARetryKeepsWhatHadPassed(t *testing.T) {
	t.Parallel()
	r, err := runWith(t, nil, map[string]string{
		"bad.xml": `<testsuite><testcase name="y"><failure message="no"/></testcase></testsuite>`, "y.xml": `<testsuite><testcase name="y"/></testsuite>`,
		"x.xml": `<testsuite><testcase name="x"/></testsuite>`, "reports/keep": "",
		"t.sh":          "if test -e reports/x.xml; then cp y.xml reports/y.xml; exit 0; fi\ncp x.xml reports/x.xml\ncp bad.xml reports/y.xml\nexit 1\n",
		config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], retries: 1, junit: 'reports/*.xml', run: sh t.sh}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "t"); j.Status != report.StatusFlaky || len(j.Tests) != 2 {
		t.Errorf("%s %s %+v", j.Status, j.Reason, j.Tests)
	}
}

func TestWhatHadPassedCountsOnceAfterARetry(t *testing.T) {
	t.Parallel()
	const x, y, bad = `<testcase name="x"/>`, `<testcase name="y"/>`, `<testcase name="y"><failure message="no"/></testcase>`
	for name, c := range map[string]struct {
		junit, first, second, want string
		tests                      int
	}{
		"another name each time":  {"reports/*.xml", "cp x.xml reports/x-0.xml; cp bad.xml reports/y.xml", "cp x.xml reports/x-2.xml; cp y.xml reports/y.xml", report.StatusFlaky, 2},
		"in part":                 {"reports/*.xml", "cp xz.xml reports/a-0.xml; cp bad.xml reports/y.xml", "cp x.xml reports/a-2.xml; cp y.xml reports/y.xml", report.StatusFlaky, 3},
		"a name in each package":  {"reports/*.xml", "cp xz.xml reports/a.xml; cp x.xml reports/b.xml; cp xbad.xml reports/c.xml", "cp xy.xml reports/c.xml", report.StatusFlaky, 5},
		"the output folder":       {"$PROBACI_OUT/*.xml", "cp x.xml $PROBACI_OUT/x.xml; cp bad.xml $PROBACI_OUT/y.xml", "cp y.xml $PROBACI_OUT/y.xml", report.StatusFlaky, 2},
		"nothing left to do":      {"reports/*.xml", "cp x.xml reports/x.xml", "true", report.StatusFlaky, 1},
		"a failure not run again": {"reports/*.xml", "cp x.xml reports/x.xml; cp bad.xml reports/y.xml", "true", report.StatusFail, 0},
	} {
		suite := func(tests string) string { return "<testsuite>" + tests + "</testsuite>" }
		r, err := runWith(t, nil, map[string]string{
			"x.xml": suite(x), "y.xml": suite(y), "xz.xml": suite(x + `<testcase name="z"/>`), "bad.xml": suite(bad), "xy.xml": suite(x + y), "xbad.xml": suite(x + bad), "reports/keep": "",
			"t.sh":          "if test -e tried; then " + c.second + "; exit 0; fi\ntouch tried\n" + c.first + "\nexit 1\n",
			config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], retries: 1, junit: '" + c.junit + "', run: sh t.sh}\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		if j := jobNamed(t, r, "t"); j.Status != c.want || c.want == report.StatusFlaky && len(j.Tests) != c.tests {
			t.Errorf("%s: %s %s %+v", name, j.Status, j.Reason, j.Tests)
		}
	}
}

func TestAnInstallAboveAFolderWithADot(t *testing.T) {
	t.Parallel()
	r, err := runWith(t, nil, map[string]string{".ci/a/keep": "", config.FileName: head +
		"jobs:\n  - {name: t, kind: test, tiers: [pre-commit], dir: .ci/a, install: 'cd .. && touch installed', run: test -e ../installed}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if j := jobNamed(t, r, "t"); j.Status != report.StatusPass {
		t.Errorf("%s %s", j.Status, j.Reason)
	}
}

func TestGoldensInSubfoldersAreCompared(t *testing.T) {
	t.Parallel()
	for out, want := range map[string]string{"right": report.StatusPass, "wrong": report.StatusFail} {
		r, err := runWith(t, nil, map[string]string{
			"goldens/a.txt": "right", "goldens/sub/b.txt": "right",
			config.FileName: head + "ai: {goldens: {outputs: outputs, expect: goldens}}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], run: 'mkdir -p outputs/sub; printf right > outputs/a.txt; printf " + out + " > outputs/sub/b.txt'}\n  - {name: g, kind: golden, tiers: [pre-commit], builtin: golden}\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		if j := jobNamed(t, r, "g"); j.Status != want || len(j.Tests) != 2 {
			t.Errorf("%s: %s %+v", out, j.Status, j.Tests)
		}
	}
}

func TestServicesAreAskedWhetherTheyAreReady(t *testing.T) {
	t.Parallel()
	f := &fakeCLI{}
	r, err := runWith(t, f.executor(), map[string]string{config.FileName: head + "services: {own: {image: 'own:1'}}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], services: [postgres, rabbitmq, elasticsearch, own], run: 'true'}\n"})
	if err != nil {
		t.Fatal(err)
	}
	for _, probe := range []string{"pg_isready -h 127.0.0.1", "nc -z 127.0.0.1 5672", "http://127.0.0.1:9200/"} {
		if len(f.with("exec ", probe)) == 0 {
			t.Errorf("no probe %q in %q", probe, f.with("exec "))
		}
	}
	if b, _ := os.ReadFile(jobNamed(t, r, "t").LogPath); strings.Count(string(b), "no way to see when it is ready") != 1 {
		t.Errorf("the log does not say that own was not checked: %s", b)
	}
}

func TestEveryBuiltInServiceHasAProbe(t *testing.T) {
	for name := range config.ServiceImages {
		if len(config.ServiceImages[name].Ready) == 0 {
			t.Errorf("%s has none", name)
		}
	}
}

func TestAServiceIsStartedWithItsCommand(t *testing.T) {
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	fake := "#!/bin/sh\ncase \"$1\" in run) printf '%s\\n' \"$*\" >> '" + seen + "';; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := runWith(t, Container{Bin: "docker"}, map[string]string{config.FileName: head + "services:\n  own: {image: 'own:1', command: [serve, --quiet]}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], services: [mosquitto, own], run: 'true'}\n"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(seen)
	for _, want := range []string{" own:1 serve --quiet\n", " " + config.ServiceImages["mosquitto"].Image + " mosquitto -c /mosquitto-no-auth.conf\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%q is not in %s", want, b)
		}
	}
}

func TestALicenceIsForTheUserToAccept(t *testing.T) {
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	fake := "#!/bin/sh\ncase \"$1\" in run) printf '%s\\n' \"$*\" >> '" + seen + "';; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	jobs := "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], services: [mssql], run: 'true'}\n"
	res, err := runWith(t, Container{Bin: "docker"}, map[string]string{config.FileName: head + jobs})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(seen)
	if strings.Contains(string(b), "mssql") || res.Code != exitcode.Environment || !strings.Contains(fmt.Sprintf("%+v", res.Record.Jobs), "ACCEPT_EULA: 'Y'") {
		t.Errorf("exit %d after %q: %+v", res.Code, b, res.Record.Jobs)
	}
	accepted := "services:\n  mssql: {image: 'mcr.microsoft.com/mssql/server:2022-latest', platform: linux/amd64, env: {ACCEPT_EULA: 'Y'}}\n"
	if _, err := runWith(t, Container{Bin: "docker"}, map[string]string{config.FileName: head + accepted + jobs}); err != nil {
		t.Fatal(err)
	}
	if b, _ = os.ReadFile(seen); !strings.Contains(string(b), "--platform linux/amd64 -e ACCEPT_EULA=Y mcr.microsoft.com/mssql/server:2022-latest\n") {
		t.Errorf("%q", b)
	}
}

func TestAServicesPasswordIsNotOnACommandLine(t *testing.T) {
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	fake := "#!/bin/sh\ncase \"$1\" in run) printf '%s\\n' \"$*\" >> '" + seen + "'; printf 'password=%s\\n' \"$POSTGRES_PASSWORD\" >> '" + seen + "';; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := runWith(t, Container{Bin: "docker"}, map[string]string{config.FileName: head + "jobs:\n  - {name: t, kind: test, tiers: [pre-commit], services: [postgres], run: 'true'}\n"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(seen)
	lines := strings.Split(string(b), "\n")
	if len(lines) < 2 || !strings.Contains(lines[0], "-e POSTGRES_PASSWORD ") || !strings.Contains(lines[0], "-e POSTGRES_DB=app") {
		t.Fatalf("the service was started with %q", lines)
	}
	pass := strings.TrimPrefix(lines[1], "password=")
	if len(pass) < 16 || strings.Contains(lines[0], pass) {
		t.Error("the password is missing, or on the command line")
	}
}

func TestAnEgressCheckThatSawNothingSaysSo(t *testing.T) {
	for unseen, want := range map[string]int{"": 0, "listen tcp: not permitted": 1} {
		e := &engine{cfg: &config.Config{}, unseen: unseen}
		r := &report.JobResult{Status: report.StatusPass}
		e.egressCheck(r, &bytes.Buffer{})
		if len(r.Warnings) != want || r.Status != report.StatusPass {
			t.Errorf("%q: %s %v", unseen, r.Status, r.Warnings)
		}
	}
}

func TestAnAnswerThatCannotBeRecordedFailsTheEgressCheck(t *testing.T) {
	testutil.RequireListen(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") }))
	defer up.Close()
	old := aiproxy.Providers[0].Upstream
	aiproxy.Providers[0].Upstream = up.URL
	defer func() { aiproxy.Providers[0].Upstream = old }()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{t.TempDir(): report.StatusPass, file: report.StatusError} {
		s, err := aiproxy.Start("127.0.0.1:0", aiproxy.Options{Mode: "offline", Record: true, Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get(s.Env("127.0.0.1")["OPENAI_BASE_URL"] + "/models")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		e := &engine{cfg: &config.Config{}, ai: s}
		r := &report.JobResult{Status: report.StatusPass}
		if e.egressCheck(r, &bytes.Buffer{}); r.Status != want {
			t.Errorf("%s: %s %+v", dir, r.Status, r.Failures)
		}
		_ = s.Close()
	}
}

func TestTheNodeImageHasItsPackageManagers(t *testing.T) {
	b, err := os.ReadFile("../../../image/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	_, node, _ := strings.Cut(string(b), " AS node\n")
	node, _, _ = strings.Cut(node, "\nFROM ")
	if len(node) < 200 {
		t.Fatalf("the node stage was not found: %q", node)
	}
	if strings.Contains(node, "corepack") || !strings.Contains(node, pnpmPackage+" ") || !strings.Contains(node, yarn1Package+" ") {
		t.Errorf("Node's images have no corepack, so the stage installs %s and %s:\n%s", pnpmPackage, yarn1Package, node)
	}
}

// A model that answers slowly must not hold up the end of a job.
func TestStoppingARelayDoesNotWaitForAnAnswer(t *testing.T) {
	testutil.RequireListen(t)
	asked, release := make(chan struct{}), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(asked)
		<-release
	}))
	defer slow.Close()
	defer close(release)
	target := strings.TrimPrefix(slow.URL, "http://")
	c := Container{Bin: "docker",
		Run: func(context.Context, io.Writer, string, ...string) (int, error) { return 0, nil },
		Attach: func(ctx context.Context, _ io.Reader, out io.Writer, _ string, _ ...string) error {
			_, _ = io.WriteString(out, "{\"ready\":true}\n{\"id\":1,\"method\":\"GET\",\"uri\":\"/x\"}\n")
			<-ctx.Done()
			return errors.New("ended")
		}}
	stop, err := c.startRelay(t.Context(), c.Run, &Spec{RunID: "r", Job: "j", Network: "none", Replay: target})
	if err != nil {
		t.Fatal(err)
	}
	<-asked
	ended := make(chan struct{})
	go func() { stop(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("stop waits for the answer")
	}
}

func TestAFirstReportIsNotWrittenThroughALink(t *testing.T) {
	work, out, outside := t.TempDir(), filepath.Join(t.TempDir(), "out"), t.TempDir()
	if err := os.Symlink(outside, out); err != nil {
		t.Fatal(err)
	}
	first := firstReports{passed: []passedReport{{filepath.Join(out, "x.xml"), []byte("x"), []report.TestCase{{Name: "x"}}}}}
	if _, err := first.keep(work, out, config.Job{JUnit: "$PROBACI_OUT/*.xml"}); err != nil {
		t.Error(err)
	}
	if left, err := os.ReadDir(outside); err != nil || len(left) != 0 {
		t.Errorf("written outside: %v %v", left, err)
	}
}
