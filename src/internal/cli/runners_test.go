package cli_test

import (
	"encoding/json"
	"fmt"
	"github.com/simtabi/probaci/src/internal/fleet"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestRunnersFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	file := filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "runners.yml")
	secret := testutil.Hex(t, 20)
	t.Setenv("PBC_TEST_RUNNERS", secret)

	out, code := pbc(t, dir, "runners", "connections", "--json")
	if code != 0 || len(oneJSON(t, out)["connections"].([]any)) != 0 {
		t.Fatalf("%d %s", code, out)
	}
	// Nothing answers there, so nothing may be kept.
	out, code = pbc(t, dir, "runners", "connect", "github", "acme/widgets", "--token-from", "env:PBC_TEST_RUNNERS", "--api-url", "https://127.0.0.1:1/api/v3", "--json")
	if code != 4 || strings.Contains(out, secret) {
		t.Errorf("%d %s", code, out)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a connection that failed was kept")
	}
	if out, code = pbc(t, dir, "runners", "connect", "github", "acme/widgets", "--token-from", secret, "--json"); code != 2 || strings.Contains(out, secret) {
		t.Errorf("a token on the command line: %d, shown again: %v", code, strings.Contains(out, secret))
	}

	testutil.Write(t, filepath.Dir(file), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\n"})
	add := []string{"runners", "pool", "add", "fast", "--on", "widgets", "--max", "1", "--cpus", "1", "--labels", "linux"}
	if out, code = pbc(t, dir, append(add, "--backend", "host")...); code != 2 {
		t.Errorf("jobs directly on this computer without the second flag: %d %s", code, out)
	}
	if out, code = pbc(t, dir, append(add, "--backend", "container", "--dry-run")...); code != 0 {
		t.Errorf("%d %s", code, out)
	}
	if out, _ = pbc(t, dir, "runners", "pools", "--json"); len(oneJSON(t, out)["pools"].([]any)) != 0 {
		t.Errorf("--dry-run kept the pool: %s", out)
	}
	if out, code = pbc(t, dir, append(add, "--backend", "container")...); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "disconnect", "widgets"); code != 2 {
		t.Errorf("a connection in use was removed: %d %s", code, out)
	}

	out, code = pbc(t, dir, "runners", "snippet", "fast")
	if code != 0 || !strings.Contains(out, "runs-on: [self-hosted, linux]") {
		t.Fatalf("%d %s", code, out)
	}
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: pull_request\n" + out})
	if out, code = pbc(t, dir, "runners", "check"); code != 0 {
		t.Errorf("the snippet does not pass: %d %s", code, out)
	}
	testutil.Write(t, dir, map[string]string{".github/workflows/bad.yml": "on: pull_request\njobs: {a: {runs-on: [self-hosted, linux], timeout-minutes: 5}}\n"})
	out, code = pbc(t, dir, "runners", "check", "--json")
	doc := oneJSON(t, out)
	if code != 1 || doc["files"] != 2.0 || len(doc["findings"].([]any)) != 1 {
		t.Errorf("%d %s", code, out)
	}
}

func TestGiteaAndForgejoFromTheCommandLine(t *testing.T) {
	for platform, site := range map[string]string{"gitea": "Gitea", "forgejo": "Forgejo"} {
		testutil.Isolate(t)
		dir, secret := t.TempDir(), testutil.Hex(t, 20)
		file := filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "runners.yml")
		t.Setenv("PBC_TEST_RUNNERS", secret)
		connect := []string{"runners", "connect", platform, "acme", "--org", "--json", "--token-from", "env:PBC_TEST_RUNNERS"}
		if out, code := pbc(t, dir, connect...); code != 2 || !strings.Contains(out, "api-url") {
			t.Errorf("without its address: %d %s", code, out)
		}
		if out, code := pbc(t, dir, append(connect, "--api-url", "https://127.0.0.1:1/api/v1")...); code != 4 || !strings.Contains(out, site+" cannot be reached") || strings.Contains(out, secret) {
			t.Errorf("%d %s", code, out)
		}
		if _, err := os.Stat(file); err == nil {
			t.Error("a connection that failed was kept")
		}
		testutil.Write(t, filepath.Dir(file), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: " + platform + ", org: acme, api: 'https://127.0.0.1:1/api/v1', token: 'env:PBC_TEST_RUNNERS'}\n"})
		add := []string{"runners", "pool", "add", "fast", "--on", "widgets", "--cpus", "1", "--memory", "1g", "--json", "--backend"}
		for want, more := range map[string][]string{"in VMs only": {"container", "--labels", "linux"}, "asks for a label": {"vm"}} {
			if out, code := pbc(t, dir, append(add, more...)...); code != 2 || !strings.Contains(out, want) {
				t.Errorf("%v: %d %s", more, code, out)
			}
		}
		if out, code := pbc(t, dir, append(add, "vm", "--labels", "linux")...); code != 0 {
			t.Fatalf("%d %s", code, out)
		}
		if out, code := pbc(t, dir, "runners", "snippet", "fast"); code != 0 || !strings.Contains(out, "runs-on: [linux]") {
			t.Errorf("%d %s", code, out)
		}
		if out, _ := pbc(t, dir, "runners", "doctor"); !strings.Contains(out, site+" cannot be reached") || strings.Contains(out, "runner version") {
			t.Errorf("doctor: %s", out)
		}
	}
}

func TestWoodpeckerFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir, secret := t.TempDir(), testutil.Hex(t, 20)
	file := filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "runners.yml")
	t.Setenv("PBC_TEST_RUNNERS", secret)
	connect := []string{"runners", "connect", "woodpecker", "acme", "--org", "--json", "--token-from", "env:PBC_TEST_RUNNERS"}
	for want, more := range map[string][]string{
		"api-url":       {"--agent-address", "127.0.0.1:1"},
		"agent-address": {"--api-url", "https://127.0.0.1:1/api"},
	} {
		if out, code := pbc(t, dir, append(slices.Clone(connect), more...)...); code != 2 || !strings.Contains(out, want) {
			t.Errorf("without %s: %d %s", want, code, out)
		}
	}
	if out, code := pbc(t, dir, append(slices.Clone(connect), "--api-url", "https://127.0.0.1:1/api", "--agent-address", "127.0.0.1:1")...); code != 4 || !strings.Contains(out, "Woodpecker cannot be reached") || strings.Contains(out, secret) {
		t.Errorf("%d %s", code, out)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a connection that failed was kept")
	}
	testutil.Write(t, filepath.Dir(file), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: woodpecker, org: acme, api: 'https://127.0.0.1:1/api', agent: '127.0.0.1:1', token: 'env:PBC_TEST_RUNNERS'}\n"})
	add := []string{"runners", "pool", "add", "fast", "--on", "widgets", "--cpus", "1", "--memory", "1g", "--json", "--backend"}
	for want, more := range map[string][]string{"in VMs only": {"container"}, "like KEY=VALUE": {"vm", "--labels", "linux"}} {
		if out, code := pbc(t, dir, append(slices.Clone(add), more...)...); code != 2 || !strings.Contains(out, want) {
			t.Errorf("%v: %d %s", more, code, out)
		}
	}
	if out, code := pbc(t, dir, append(add, "vm", "--labels", "size=small")...); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "snippet", "fast"); code != 0 || !strings.Contains(out, `size: "small"`) {
		t.Errorf("%d %s", code, out)
	}
	if out, _ := pbc(t, dir, "runners", "doctor"); !strings.Contains(out, "Woodpecker cannot be reached") || strings.Contains(out, "runner version") {
		t.Errorf("doctor: %s", out)
	}
}

func TestGitLabFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	file := filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "runners.yml")
	secret := testutil.Hex(t, 20)
	t.Setenv("PBC_TEST_RUNNERS", secret)
	connect := []string{"runners", "connect", "gitlab", "acme/apps/widgets", "--json"}
	for code, args := range map[int][]string{
		2: append(connect, "--token-from", "gh"),
		4: append(connect, "--token-from", "env:PBC_TEST_RUNNERS", "--api-url", "https://127.0.0.1:1/api/v4"),
	} {
		if out, got := pbc(t, dir, args...); got != code || strings.Contains(out, secret) {
			t.Errorf("%v: %d %s", args, got, out)
		}
	}
	if out, code := pbc(t, dir, connect...); code != 2 {
		t.Errorf("without saying where the token is: %d %s", code, out)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a connection that failed was kept")
	}
	testutil.Write(t, filepath.Dir(file), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: gitlab, org: acme/apps, api: 'https://127.0.0.1:1/api/v4', token: 'env:PBC_TEST_RUNNERS'}\n"})
	add := []string{"runners", "pool", "add", "fast", "--on", "widgets", "--cpus", "1", "--memory", "1g", "--json", "--backend"}
	if out, code := pbc(t, dir, append(add, "container")...); code != 2 || !strings.Contains(out, "in VMs only") {
		t.Errorf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, append(add, "vm")...); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "snippet", "fast"); code != 0 || !strings.Contains(out, "rules:") || strings.Contains(out, "tags:") {
		t.Errorf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "connections"); code != 1 || !strings.Contains(out, "GitLab cannot be reached") || strings.Contains(out, secret) {
		t.Errorf("%d %s", code, out)
	}
	out, _ := pbc(t, dir, "runners", "doctor")
	if !strings.Contains(out, "GitLab cannot be reached") || strings.Contains(out, "runner version") {
		t.Errorf("doctor: %s", out)
	}
	// A pool on GitLab says nothing about workflows of GitHub.
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: pull_request\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps: [{run: 'true'}]\n"})
	if out, code := pbc(t, dir, "runners", "check"); code != 0 {
		t.Errorf("%d %s", code, out)
	}
}

func TestRunnersUpWithoutAPool(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	// Every program probaci looks for is one that ends well.
	testutil.Write(t, dir, map[string]string{"bin/docker": "#!/bin/sh\n", "bin/docker.bat": "@exit /b 0\n"})
	if err := os.Chmod(filepath.Join(dir, "bin", "docker"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, code := pbc(t, dir, "runners", "up"); code != 2 {
		t.Errorf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "logs", "postgres"); code != 2 {
		t.Errorf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "events", "--last", "0"); code != 2 {
		t.Errorf("%d %s", code, out)
	}
	out, code := pbc(t, dir, "runners", "events", "--json")
	if code != 0 || len(oneJSON(t, out)["events"].([]any)) != 0 {
		t.Errorf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "clean", "--dry-run", "--json"); code != 0 || oneJSON(t, out)["left"] != 0.0 {
		t.Errorf("%d %s", code, out)
	}
}

func TestPoolsArePausedAndResizedFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: container, labels: [self-hosted], min: 0, max: 1, limit: 2, cpus: 1, memory: 2g, timeout: 30m}\n"})
	pool := func(args ...string) map[string]any {
		t.Helper()
		out, code := pbc(t, dir, append([]string{"runners"}, append(args, "--json")...)...)
		if code != 0 {
			t.Fatalf("%v: %d %s", args, code, out)
		}
		return oneJSON(t, out)["pool"].(map[string]any)
	}
	if pool("pause", "fast")["paused"] != true || pool("resume", "fast")["paused"] != false {
		t.Error("not paused, or not resumed")
	}
	if p := pool("scale", "fast", "--min", "1"); p["min"] != 1.0 || p["max"] != 1.0 || p["limit"] != 2.0 {
		t.Errorf("--min alone changed more: %v", p)
	}
	if p := pool("scale", "fast", "--max", "2"); p["min"] != 1.0 || p["max"] != 2.0 || p["limit"] != nil {
		t.Errorf("%v", p)
	}
	for _, args := range [][]string{{"scale", "fast"}, {"scale", "fast", "--max", "0"}, {"scale", "other", "--max", "1"}, {"pause", "other"}} {
		if out, code := pbc(t, dir, append([]string{"runners"}, args...)...); code != 2 {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	if out, code := pbc(t, dir, "runners", "status", "--json"); code != 0 || oneJSON(t, out)["running"] != false {
		t.Errorf("%d %s", code, out)
	}
}

// status names each runner the supervisor last saw, and what it could not do.
func TestStatusNamesTheRunnersAndTheProblems(t *testing.T) {
	testutil.Isolate(t)
	dir, err := fleet.Dir()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	// This test's own process stands in for a running supervisor.
	raw, err := json.Marshal(fleet.Status{
		PID: os.Getpid(), Started: now, Time: now,
		Runners: []fleet.Seen{{Name: "probaci-fast-1", Stage: "busy", Pool: "fast"}}, Problems: map[string]string{"fast": "no space left"},
	})
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{"status.json": string(raw)})
	out, code := pbc(t, t.TempDir(), "runners", "status")
	for _, want := range []string{"running since", "probaci-fast-1", "busy", "problem  fast: no space left"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("%q is missing: %d %s", want, code, out)
		}
	}
}

func TestRunnersDoctorNamesEveryFault(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("HOME", t.TempDir()) // where a service would be
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"bin/docker": "#!/bin/sh\necho no daemon here\nexit 1\n", "bin/docker.bat": "@echo no daemon here\r\n@exit /b 1\r\n", "bin/vmpal": "#!/bin/sh\necho no such VM >&2\nexit 1\n", "bin/vmpal.bat": "@exit /b 1\r\n"})
	for _, f := range []string{"docker", "vmpal"} {
		if err := os.Chmod(filepath.Join(dir, "bin", f), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	secret := testutil.Hex(t, 20)
	t.Setenv("PBC_TEST_RUNNERS", secret)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1") // so GitHub is never asked
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, api: 'https://127.0.0.1:1/api/v3', token: 'env:PBC_TEST_RUNNERS'}\npools:\n" +
		"  - {name: fast, on: widgets, backend: container, labels: [self-hosted], min: 0, max: 1, cpus: 1, memory: 2g, timeout: 30m, paused: true}\n" +
		"  - {name: big, on: widgets, backend: vm, labels: [self-hosted], min: 0, max: 1, cpus: 1, memory: 2g, timeout: 30m}\n"})
	out, code := pbc(t, dir, "runners", "doctor", "--json")
	got := map[string]string{}
	for _, c := range oneJSON(t, out)["checks"].([]any) {
		c := c.(map[string]any)
		got[c["name"].(string)] = c["status"].(string)
		if c["fix"] == nil && c["status"] != "ok" {
			t.Errorf("%v has no fix", c)
		}
	}
	want := map[string]string{"container runtime": "fail", "connection widgets": "fail", "pool fast": "warn", "pool big": "ok", "VM probaci-base": "fail", "supervisor": "warn", "service": "ok", "runner version": "warn"}
	delete(got, "disk") // as full as this machine is, and not looked at on Windows
	if code != 4 || !maps.Equal(got, want) || strings.Contains(out, secret) || !strings.Contains(out, "no daemon here") {
		t.Errorf("%d %s", code, out)
	}
}

func TestManagingRunnersNeedsAPrivateServer(t *testing.T) {
	for _, with := range []string{"--read-only", "--allow-remote"} {
		if out, code := pbc(t, t.TempDir(), "serve", "--manage-runners", with, "--no-open", "--port", "70000", "--json"); code != 2 || !strings.Contains(out, "--manage-runners") {
			t.Errorf("%s: %d %s", with, code, out)
		}
	}
}

func TestAPoolOfVMsNeedsNoContainerRuntime(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir) // neither a runtime nor vmpal
	where := os.Getenv("PROBACI_CONFIG_DIR")
	const place = "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\n"
	testutil.Write(t, where, map[string]string{"runners.yml": place})
	add := []string{"runners", "pool", "add", "big", "--on", "widgets", "--cpus", "1", "--vm", "my ubuntu", "--json", "--backend"}
	if out, code := pbc(t, dir, append(add, "container")...); code != 2 {
		t.Errorf("--vm with a container: %d %s", code, out)
	}
	out, code := pbc(t, dir, append(add, "vm")...)
	if code != 0 || !strings.Contains(out, `"vm": "my ubuntu"`) {
		t.Fatalf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "up", "--json"); code != 4 || !strings.Contains(out, "VMPal") {
		t.Errorf("up: %d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "vm", "prepare", "--json"); code != 4 || !strings.Contains(out, "VMPal") {
		t.Errorf("prepare: %d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "vm", "prepare", "--show"); code != 0 || !strings.HasPrefix(out, "#!/bin/bash") {
		t.Errorf("--show: %d %s", code, out)
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	if out, _ = pbc(t, dir, "runners", "doctor", "--json"); strings.Contains(out, "container runtime") || !strings.Contains(out, "VM my ubuntu") {
		t.Errorf("doctor: %s", out)
	}
}

func TestTheSettingsOfCIVMAreImported(t *testing.T) {
	testutil.Isolate(t)
	dir, theirs := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", theirs)
	t.Setenv("PBC_TEST_RUNNERS", testutil.Hex(t, 20))
	testutil.Write(t, theirs, map[string]string{"ci-vm/config": "cpus = 1\nmemory = 2\nlabels = linux,ci-vm\n"})
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\n"})

	if out, code := pbc(t, dir, "runners", "import", "ci-vm"); code != 2 {
		t.Errorf("no place was named: %d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "import", "ci-vm", "--on", "widgets", "--org", "acme"); code != 2 {
		t.Errorf("two places were named: %d %s", code, out)
	}
	pools := func() []any {
		out, _ := pbc(t, dir, "runners", "pools", "--json")
		return oneJSON(t, out)["pools"].([]any)
	}
	if out, code := pbc(t, dir, "runners", "import", "ci-vm", "--on", "widgets", "--dry-run"); code != 0 || !strings.Contains(out, "would add pool ci-vm") || len(pools()) != 0 {
		t.Errorf("--dry-run: %d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "import", "ci-vm", "--on", "widgets"); code != 0 || !strings.Contains(out, "ci-vm service uninstall") || !strings.Contains(out, "runners vm prepare") {
		t.Fatalf("%d %s", code, out)
	}
	got := pools()
	if len(got) != 1 {
		t.Fatal(got)
	}
	if p := got[0].(map[string]any); p["on"] != "widgets" || p["backend"] != "vm" || p["cpus"] != 1.0 || p["memory"] != "2g" || p["vm"] != "ci-runner-golden" {
		t.Errorf("%v", p)
	}
	if out, code := pbc(t, dir, "runners", "import", "ci-vm", "--on", "widgets"); code != 2 {
		t.Errorf("a second pool of the same name: %d %s", code, out)
	}
}

const onePlace = "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: container, labels: [self-hosted, linux], min: 0, max: 1, limit: 2, cpus: 1, memory: 2g, timeout: 30m}\n"

func TestAPoolsScriptsAreSetAndTakenAwayFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir, where := t.TempDir(), os.Getenv("PROBACI_CONFIG_DIR")
	testutil.Write(t, where, map[string]string{"runners.yml": strings.Replace(onePlace, "backend: container", "backend: vm", 1)})
	testutil.Write(t, dir, map[string]string{"end.sh": "true\n"})
	edit := func(args ...string) (string, int) {
		return pbc(t, dir, append([]string{"runners", "pool", "edit", "fast", "--json"}, args...)...)
	}
	out, code := edit("--on-end", "end.sh") // from where the command runs
	hooks, _ := oneJSON(t, out)["pool"].(map[string]any)["hooks"].(map[string]any)
	if file, _ := hooks["on_end"].(string); code != 0 || !filepath.IsAbs(file) || filepath.Base(file) != "end.sh" {
		t.Errorf("%d %s", code, out)
	}
	if out, code := edit("--before-job", "nowhere.sh"); code != 2 || !strings.Contains(out, "nowhere.sh") {
		t.Errorf("a script that is not there: %d %s", code, out)
	}
	if out, code := edit("--on-end", ""); code != 0 || strings.Contains(out, "hooks") {
		t.Errorf("not taken away: %d %s", code, out)
	}
}

func TestAPoolIsEditedFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir, where := t.TempDir(), os.Getenv("PROBACI_CONFIG_DIR")
	testutil.Write(t, where, map[string]string{"runners.yml": onePlace})
	kept := func() string {
		raw, err := os.ReadFile(filepath.Join(where, "runners.yml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	out, code := pbc(t, dir, "runners", "pool", "edit", "fast", "--memory", "3g", "--labels", "gpu", "--dry-run", "--json")
	if p := oneJSON(t, out)["pool"].(map[string]any); code != 0 || p["memory"] != "3g" || p["cpus"] != 1.0 || kept() != onePlace {
		t.Errorf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "pool", "edit", "fast", "--memory", "3g"); code != 0 || !strings.Contains(kept(), "memory: 3g") || !strings.Contains(kept(), "timeout: 30m") || !strings.Contains(kept(), "limit: 2") {
		t.Errorf("%d %s\n%s", code, out, kept())
	}
	// At once, so within the same second as the last one.
	if out, code = pbc(t, dir, "runners", "pool", "edit", "fast", "--timeout", "40m"); code != 0 || !strings.Contains(kept(), "timeout: 40m") {
		t.Errorf("%d %s\n%s", code, out, kept())
	}
	before := kept()
	for _, args := range [][]string{{"fast"}, {"fast", "--memory", "3g"}, {"other", "--cpus", "1"}, {"fast", "--backend", "host"}, {"fast", "--on", "elsewhere"}, {"fast", "--labels", "ubuntu-latest"}} {
		if out, code := pbc(t, dir, append([]string{"runners", "pool", "edit"}, args...)...); code != 2 {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	if kept() != before {
		t.Error("a refused change was kept")
	}
}

func TestDryRunsOfRunnersChangeNothing(t *testing.T) {
	testutil.Isolate(t)
	dir, where := t.TempDir(), os.Getenv("PROBACI_CONFIG_DIR")
	lone := onePlace[:strings.Index(onePlace, "pools:")]
	for _, c := range []struct {
		setup string
		args  []string
	}{
		{lone, []string{"disconnect", "widgets"}},
		{onePlace, []string{"pool", "remove", "fast"}},
		{onePlace, []string{"pause", "fast"}},
		{onePlace, []string{"drain", "fast"}},
		{onePlace, []string{"resume", "fast"}},
		{onePlace, []string{"scale", "fast", "--max", "2"}},
		{onePlace, []string{"down"}},
	} {
		testutil.Write(t, where, map[string]string{"runners.yml": c.setup})
		out, code := pbc(t, dir, append(append([]string{"runners"}, c.args...), "--dry-run", "--json")...)
		raw, err := os.ReadFile(filepath.Join(where, "runners.yml"))
		if err != nil || code != 0 || oneJSON(t, out)["dry_run"] != true || string(raw) != c.setup {
			t.Errorf("%v: %d %s %v", c.args, code, out, err)
		}
		if out, code = pbc(t, dir, append([]string{"runners"}, c.args...)...); code != 0 || strings.Contains(out, "would") {
			t.Errorf("%v: %d %s", c.args, code, out)
		}
	}
	for _, args := range [][]string{{"disconnect", "nobody"}, {"pool", "remove", "nobody"}} {
		if _, code := pbc(t, dir, append(append([]string{"runners"}, args...), "--dry-run")...); code != 2 {
			t.Errorf("%v would work: %d", args, code)
		}
	}
}

func TestUsageSaysHowLongJobsWaited(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339)
	job := func(pool, waited string) string {
		return fmt.Sprintf(`{"runner":"x","pool":%q,"began":%q,"ended":%q%s}`+"\n", pool, now, now, waited)
	}
	testutil.Write(t, filepath.Join(os.Getenv("PROBACI_LOG_DIR"), "runners"), map[string]string{
		"jobs.jsonl": job("fast", `,"waited_seconds":10`) + job("fast", `,"waited_seconds":80`) + job("slow", ""),
	})
	out, code := pbc(t, dir, "runners", "usage")
	if code != 0 || !regexp.MustCompile(`(?m)^fast +2 .* 45s +1m20s +-$`).MatchString(out) || !regexp.MustCompile(`(?m)^slow +1 .* - +- +-$`).MatchString(out) || !strings.Contains(out, "known for 2 of the jobs") {
		t.Errorf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "usage", "--json"); code != 0 || oneJSON(t, out)["total"].(map[string]any)["longest_wait_seconds"] != 80.0 {
		t.Errorf("%d %s", code, out)
	}
}

func TestOneRunnerFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	const busy, idle, gone = "probaci-fast-0a1b2c3d-4e5f60", "probaci-fast-0a1b2c3d-4e5f61", "probaci-fast-0a1b2c3d-4e5f62"
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": onePlace})
	logs := filepath.Join(os.Getenv("PROBACI_LOG_DIR"), "runners")
	now := time.Now().UTC().Format(time.RFC3339)
	testutil.Write(t, logs, map[string]string{
		"status.json":  fmt.Sprintf(`{"time":%q,"started":%q,"pid":%d,"runners":[{"name":%q,"pool":"fast","stage":"busy","started":%q},{"name":%q,"pool":"fast","stage":"idle","started":%q}]}`, now, now, os.Getpid(), busy, now, idle, now),
		gone + ".log":  "2026-12-24 10:00:00Z: Running job: build\n2026-12-24 10:01:00Z: Job build completed with result: Failed\n",
		"events.jsonl": fmt.Sprintf(`{"time":"2026-12-24T10:02:00Z","kind":"ended","pool":"fast","runner":%q,"text":"x"}`+"\n", gone),
	})
	ask := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(logs, "ask-"+name))
		return string(raw)
	}
	for _, args := range [][]string{{"remove", busy}, {"remove", busy, "--force"}, {"remove", gone}, {"drain", gone}, {"drain", "nobody"}, {"remove", "../x"}, {"show", "postgres"}, {"show", "probaci-fast-0a1b2c3d-000000"}, {"logs", gone, "--follow", "--json"}} {
		if out, code := pbc(t, dir, append([]string{"runners"}, args...)...); code != 2 {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	if out, code := pbc(t, dir, "runners", "remove", idle, "--dry-run"); code != 0 || ask(busy)+ask(idle) != "" {
		t.Errorf("%d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "remove", idle, "--json"); code != 0 || oneJSON(t, out)["state"] != "asked" || ask(idle) != "when idle" {
		t.Errorf("%d %s %q", code, out, ask(idle))
	}
	if out, code := pbc(t, dir, "runners", "drain", busy); code != 0 || ask(busy) != "when idle" {
		t.Errorf("%d %s %q", code, out, ask(busy))
	}
	if out, code := pbc(t, dir, "runners", "remove", busy, "--force", "--yes"); code != 0 || ask(busy) != "at once" {
		t.Errorf("%d %s %q", code, out, ask(busy))
	}
	testutil.Write(t, logs, map[string]string{"status.json": fmt.Sprintf(`{"time":%q,"started":%q,"pid":%d,"only":"slow","runners":[]}`, now, now, os.Getpid())})
	if out, code := pbc(t, dir, "runners", "remove", idle, "--json"); code != 2 || !strings.Contains(out, "serves only the pool slow") {
		t.Errorf("%d %s", code, out)
	}
	testutil.Write(t, logs, map[string]string{"status.json": fmt.Sprintf(`{"time":%q,"started":%q,"pid":%d,"runners":[{"name":%q,"pool":"fast","stage":"busy","started":%q}]}`, now, now, os.Getpid(), busy, now)})
	out, code := pbc(t, dir, "runners", "show", gone, "--json")
	if r := oneJSON(t, out); code != 0 || r["stage"] != "ended" || r["job"] != "build" || r["result"] != "Failed" || r["place"] != "acme/widgets" || len(r["events"].([]any)) != 1 {
		t.Errorf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "show", busy); code != 0 || !strings.Contains(out, "busy") {
		t.Errorf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "logs", gone, "--follow"); code != 0 || !strings.Contains(out, "Running job: build") {
		t.Errorf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "pins", "--json"); code != 0 || len(oneJSON(t, out)["pins"].([]any)) != 89 { // the container image; for arm64 and x64 17 and 17 items for Linux, 18 and 19 for Windows; 17 for macOS
		t.Errorf("%d %s", code, out)
	}
}

func TestImagesFromTheCommandLine(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	t.Setenv("PATH", "/usr/bin:/bin") // no VMPal
	out, code := pbc(t, dir, "runners", "image", "list", "--json")
	if got := oneJSON(t, out); code != 0 || len(got["images"].([]any)) != 0 || got["working"] != false {
		t.Errorf("%d %s", code, out)
	}
	testutil.Write(t, filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "images"), map[string]string{"lab.json": `{"name":"lab","vm":"ID-1","system":"ubuntu","processor":"x64","made":true,"only":["gitlab"],"languages":false,"parts":[{"kind":"runner","id":"gitlab","version":"1.0.0"}],"built":"2026-12-25T10:00:00Z","by":"dev"}`})
	if out, code = pbc(t, dir, "runners", "image", "list"); code != 0 || !strings.Contains(out, "lab") || !strings.Contains(out, "not asked") {
		t.Errorf("%d %s", code, out)
	}
	if out, code = pbc(t, dir, "runners", "image", "show", "lab"); code != 0 || !strings.Contains(out, "gitlab 1.0.0") || !strings.Contains(out, "GitLab 1.0.0, now ") {
		t.Errorf("%d %s", code, out)
	}
	for want, args := range map[string][]string{
		"knows no image":   {"show", "other"},
		"needs an answer":  {"remove", "lab"},
		"no runner":        {"build", "one", "--only", "jenkins"},
		"cannot make":      {"build", "one", "--processor", "riscv"},
		"cannot be the na": {"build", "../one"},
	} {
		if out, code = pbc(t, dir, append([]string{"--json", "runners", "image"}, args...)...); code != 2 || !strings.Contains(out, want) {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	for _, args := range [][]string{{"check"}, {"refresh", "lab"}, {"remove", "lab", "--yes"}} {
		if out, code = pbc(t, dir, append([]string{"--json", "runners", "image"}, args...)...); code != 4 || !strings.Contains(out, "VMPal") {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	if out, code = pbc(t, dir, "runners", "vm", "prepare", "--show", "--only", "gitlab"); code != 0 || strings.Contains(out, "add runner github") || !strings.Contains(out, "add runner gitlab") {
		t.Errorf("%d", code)
	}
}

func TestDryRunsOfImagesAskAboutTheVMAndNoMore(t *testing.T) {
	testutil.Isolate(t)
	dir, bin := t.TempDir(), t.TempDir()
	called, images := filepath.Join(bin, "called"), filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "images")
	if err := os.WriteFile(filepath.Join(bin, "vmpal"), []byte("#!/bin/sh\necho \"$1\" >>"+called+"\necho '{\"id\":\"ID-1\",\"guest\":\"linux\",\"state\":\"stopped\"}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	note := `{"name":"lab","vm":"ID-1","system":"ubuntu","processor":"arm64","made":true,"only":["gitlab"],"parts":[{"kind":"runner","id":"gitlab","version":"1.0.0"}]}`
	testutil.Write(t, images, map[string]string{"lab.json": note})
	for _, args := range [][]string{{"vm", "prepare", "lab", "--only", "gitlab"}, {"image", "refresh", "lab"}, {"image", "remove", "lab"}} {
		out, code := pbc(t, dir, append(append([]string{"--json", "runners"}, args...), "--dry-run")...)
		if code != 0 || oneJSON(t, out)["dry_run"] != true {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(images, "lab.json")); err != nil || string(raw) != note {
		t.Errorf("the note changed: %s %v", raw, err)
	}
	asked, err := os.ReadFile(called)
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range strings.Fields(string(asked)) {
		if verb != "info" {
			t.Errorf("a dry run ran vmpal %s", verb)
		}
	}
	// A VM that probaci did not make is refused by a dry run as by the real thing.
	testutil.Write(t, images, map[string]string{"lab.json": strings.Replace(note, `"made":true`, `"made":false`, 1)})
	if out, code := pbc(t, dir, "--json", "runners", "image", "remove", "lab", "--dry-run"); code != 2 || !strings.Contains(out, "did not make") {
		t.Errorf("%d %s", code, out)
	}
}

func TestDoctorSaysWhatIsInAnImage(t *testing.T) {
	testutil.Isolate(t)
	dir, bin := t.TempDir(), t.TempDir()
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: fast, on: widgets, backend: vm, vm: my lab, labels: [self-hosted], min: 0, max: 1, cpus: 1, memory: 1g, timeout: 30m}\n"})
	if err := os.WriteFile(filepath.Join(bin, "vmpal"), []byte("#!/bin/sh\necho '{\"id\":\"ID-1\",\"guest\":\"linux\",\"state\":\"stopped\"}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	says := func(want ...string) {
		t.Helper()
		out, _ := pbc(t, dir, "runners", "doctor")
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%q is missing: %s", w, out)
			}
		}
	}
	says("no note of what is in it", `probaci runners vm prepare "my lab"`)
	testutil.Write(t, filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "images"), map[string]string{"my lab.json": `{"name":"my lab","vm":"ID-1","processor":"arm64","made":true,"only":["github"],"parts":[{"kind":"runner","id":"github","version":"1.0.0"}]}`})
	says("GitHub Actions 1.0.0, now ", `probaci runners image refresh "my lab"`)
	// The pool was there before its image, which turns out to want more.
	testutil.Write(t, filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "images"), map[string]string{"my lab.json": `{"name":"my lab","vm":"ID-1","guest":"windows","processor":"arm64"}`})
	says("a VM with windows needs 4g", "probaci runners pool edit NAME")
}
