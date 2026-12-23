package runner_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/plan"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// startedWith runs one job under the runner settings and returns the command lines
// of its containers.
func startedWith(t *testing.T, bin, rules, job string) (string, *report.Record) {
	t.Helper()
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{
		config.FileName: "version: 1\nproject: demo\nrunner: {" + rules + "}\njobs:\n  - {name: a, kind: test, tiers: [pre-commit], image: golang, network: registry, run: 'true'" + job + "}\n",
		".gitignore":    ignored,
	})
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	fake := func(_ context.Context, _ io.Writer, _ string, args ...string) (int, error) {
		if args[0] == "run" {
			lines = append(lines, strings.Join(args, " "))
		}
		return 0, nil
	}
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}, Executor: runner.Container{Bin: bin, Run: fake}})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n"), res.Record
}

func TestHowAContainerIsStarted(t *testing.T) {
	for name, c := range map[string]struct{ bin, rules, job, has, hasNot string }{
		"default":           {"docker", "parallel: 1", "", "/tmp:rw,exec,", "--pull"},
		"pull":              {"docker", "pull: always", "", "--pull always", ""},
		"gvisor":            {"docker", "oci_runtime: runsc", "", "--runtime runsc", ""},
		"apparmor":          {"podman", "apparmor: mine", "", "--security-opt apparmor=mine", ""},
		"hardened":          {"docker", "profile: hardened", "", "--network none", "HTTPS_PROXY"},
		"hardened names it": {"docker", "profile: hardened", "", "apparmor=docker-default", ""},
		"hardened podman":   {"podman", "profile: hardened", "", "--network none", "apparmor"},
		"hardened, network": {"docker", "profile: hardened, allow_network: true", "", "HTTPS_PROXY", "--network none"},
		"no programs":       {"docker", "tmp_noexec: true", "", "/tmp:rw,noexec,", ""},
		"socket":            {"docker", "allow_socket_mount: true", ", socket: true", "/var/run/docker.sock:/var/run/docker.sock --group-add ", ""},
		"socket allowed":    {"docker", "allow_socket_mount: true", "", "--rm", "docker.sock"},
	} {
		t.Run(name, func(t *testing.T) {
			line, _ := startedWith(t, c.bin, c.rules, c.job)
			if !strings.Contains(line, c.has) || c.hasNot != "" && strings.Contains(line, c.hasNot) {
				t.Errorf("want %q and not %q in\n%s", c.has, c.hasNot, line)
			}
		})
	}
	if _, err := config.Parse([]byte("version: 1\njobs:\n  - {name: a, kind: test, tiers: [full], run: 'true', socket: true}\n"), "x"); err == nil || !strings.Contains(err.Error(), "allow_socket_mount") {
		t.Errorf("a socket nobody allowed: %v", err)
	}
}

func TestAnAdvisorySignatureIsAWarning(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "cosign"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil || runtime.GOOS == "windows" {
		return
	}
	_, rec := startedWith(t, "docker", "image_signer: {identity: a, issuer: b, advice: true}", "")
	if j := job(rec, "a"); j.Status != report.StatusPass || len(j.Warnings) != 1 || !strings.Contains(j.Warnings[0], "sign") {
		t.Errorf("%+v", j)
	}
}

func TestNoJobRunsLongerThanTheMost(t *testing.T) {
	c, err := config.Parse([]byte("version: 1\nrunner: {max_timeout: 5m}\njobs:\n  - {name: a, kind: test, tiers: [full], run: 'true', timeout: 30m}\n  - {name: b, kind: test, tiers: [full], run: 'true', timeout: 1m}\n  - {name: c, kind: test, tiers: [full], run: 'true'}\n"), "x")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []float64{5, 1, 5} {
		if got := c.JobTimeout(c.Jobs[i]).Minutes(); got != want {
			t.Errorf("%s: %v minutes, want %v", c.Jobs[i].Name, got, want)
		}
	}
}

func TestAJobWithoutARuntimeCanBeLeftOut(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	cfg := cfgFor(t, dir, "version: 1\nrunner: {runtime: nerdctl}\njobs:\n  - {name: a, kind: lint, tiers: [pre-commit], run: 'true'}\n")
	t.Setenv("PATH", t.TempDir())
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, SkipUnavailable: true, Request: plan.Request{Tier: "pre-commit", Relaxed: []string{"--skip-unavailable"}}})
	if err != nil {
		t.Fatal(err)
	}
	if j := job(res.Record, "a"); res.Code != exitcode.Pass || j.Status != report.StatusSkipped || len(j.Warnings) == 0 || !res.Record.Selection.Partial {
		t.Errorf("exit %s, %+v, %+v", res.Code.Name(), j, res.Record.Selection)
	}
}

func TestJobsCanWorkInTheCheckout(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	cfg := cfgFor(t, dir, "version: 1\nrunner: {isolation: host, workspace: checkout}\njobs:\n  - {name: a, kind: custom, tiers: [pre-commit], install: 'echo i > installed', run: 'cat installed > written'}\n")
	res, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit", Relaxed: []string{"checkout"}}})
	if err != nil || res.Code != exitcode.Pass {
		t.Fatal(err, res)
	}
	for _, f := range []string{"a", "installed", "written"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err) // the run removes its own copy, never the project
		}
	}
}

func TestPruneTakesEverythingOnlyWhenAsked(t *testing.T) {
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	gone, here := strconv.Itoa(ended.Process.Pid), strconv.Itoa(os.Getpid())
	for _, all := range []bool{false, true} {
		var removed string
		run := func(_ context.Context, args ...string) (string, error) {
			line := strings.Join(args, " ")
			switch {
			case args[0] == "ps" && strings.Contains(line, "owner="):
				return "ended going\n", nil
			case args[0] == "ps":
				return "ended going theirs\n", nil
			case args[0] == "inspect":
				return "ended " + gone + "\ngoing " + here + "\ntheirs\n", nil
			case args[0] == "rm":
				removed = line
			}
			return "", nil
		}
		n, _ := runner.PruneContainers(context.Background(), run, false, all)
		want := map[bool]string{false: "rm -f -v ended", true: "rm -f -v ended going theirs"}[all]
		if removed != want || n != len(strings.Fields(want))-3 {
			t.Errorf("all %v: %d, %q, want %q", all, n, removed, want)
		}
	}
}

func TestLeftoversGoBeforeTheRun(t *testing.T) {
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	if runtime.GOOS == "windows" {
		return // the stand-in runtime is a shell script
	}
	testutil.Isolate(t)
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte("#!/bin/sh\necho \"$1\" >> '"+log+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	cfg := cfgFor(t, dir, "version: 1\nrunner: {runtime: nerdctl, clean_leftovers: true}\njobs:\n  - {name: a, kind: custom, tiers: [pre-commit], image: golang, run: 'true'}\n")
	if _, err := runner.Run(context.Background(), runner.Options{Root: dir, Config: cfg, Request: plan.Request{Tier: "pre-commit"}}); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(log)
	if !strings.HasPrefix(string(calls), "ps\nps\nnetwork\nnetwork\n") || !strings.Contains(string(calls), "\nrun\n") {
		t.Errorf("calls %q", calls)
	}
}

// Their databases take more than the 1 GiB a container's /tmp has.
func TestScannersKeepTheirDatabaseInTheCache(t *testing.T) {
	args := strings.Join(runner.Container{Bin: "docker"}.Args(runner.Spec{RunID: "r", Job: "a", Image: "x", Work: t.TempDir(), Out: t.TempDir(), Caches: t.TempDir()}), " ")
	for _, want := range []string{"TRIVY_CACHE_DIR=/cache/trivy", "GRYPE_DB_CACHE_DIR=/cache/grype"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %s in %s", want, args)
		}
	}
	for _, name := range config.Extras() {
		var c config.Config
		if !c.AddExtra(name) {
			t.Fatal(name)
		}
		for _, j := range c.Jobs {
			if strings.Contains(j.Run, "/tmp") {
				t.Errorf("%s writes to /tmp: %s", j.Name, j.Run)
			}
		}
	}
}

// Python's requests, and so pip and semgrep, signs in to a proxy only when its address
// has a password as well as a name.
func TestTheAddressOfTheProxyHasAPassword(t *testing.T) {
	lines, _ := startedWith(t, "docker", "parallel: 1", ", install: 'true'")
	if n := strings.Count(lines, "run --rm"); n != 2 {
		t.Fatalf("%d containers, want one for the install and one for the job:\n%s", n, lines)
	}
	if n := len(regexp.MustCompile(`HTTPS_PROXY=http://\w+:\w+@`).FindAllString(lines, -1)); n != 2 {
		t.Errorf("%d of 2 have a password:\n%s", n, lines)
	}
}
