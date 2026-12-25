package cli_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestCleanUsesTheConfiguredRuntime(t *testing.T) {
	testutil.Isolate(t)
	bin := t.TempDir()
	for _, name := range []string{"docker", "podman"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho "+name+" >>\"$CALLS\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		testutil.Write(t, bin, map[string]string{name + ".bat": "@echo " + name + ">>\"%CALLS%\"\r\n"}) // for Windows
	}
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CALLS", calls)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".probaci.yml": strings.Replace(oneJob, "{isolation: host}", "{isolation: container, runtime: podman}", 1)})
	if out, code := pbc(t, dir, "clean", "--containers", "--json"); code != 0 {
		t.Fatalf("clean: exit %d %s", code, out)
	}
	b, _ := os.ReadFile(calls)
	if s := string(b); !strings.Contains(s, "podman") || strings.Contains(s, "docker") {
		t.Errorf("programs called: %q", s)
	}
}

// --force replaces a file someone may have edited by hand, so the old text is kept.
func TestForceKeepsWhatItReplaces(t *testing.T) {
	testutil.Isolate(t)
	for name, args := range map[string][]string{"init": {"init", "--force"}, "migrate": {"config", "migrate", "--force"}} {
		dir := t.TempDir()
		testutil.Write(t, dir, map[string]string{".probaci.yml": oneJob + "# mine\n", "probaci.json": "{}", "go.mod": "module x\n"})
		for i := range 2 { // the second time must not lose the first copy
			out, code := pbc(t, dir, append(args, "--json")...)
			if code != 0 {
				t.Fatalf("%s: exit %d %s", name, code, out)
			}
			if _, said := oneJSON(t, out)["backups"]; said != (i == 0) {
				t.Errorf("%s, time %d: backups named %v in %s", name, i+1, said, out)
			}
		}
		kept, _ := filepath.Glob(filepath.Join(dir, ".probaci", "backups", "*", ".probaci.yml"))
		if len(kept) != 1 {
			t.Fatalf("%s: copies %v", name, kept)
		}
		if b, _ := os.ReadFile(kept[0]); !strings.HasSuffix(string(b), "# mine\n") {
			t.Errorf("%s: the copy has %q", name, b)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); !strings.Contains(string(b), "/.probaci/backups/") {
			t.Errorf("%s: the copies are not ignored by git:\n%s", name, b)
		}
	}
}

// A project set up before the backups existed gets the missing line once.
func TestAnOldGitignoreBlockIsCompleted(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"go.mod": "module x\n", ".gitignore": "a\n# probaci run state (x)\n/.probaci/runs/\nz\n"})
	for range 2 {
		if out, code := pbc(t, dir, "init", "--json"); code != 0 {
			t.Fatalf("exit %d %s", code, out)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if s := string(b); strings.Count(s, "/.probaci/backups/\n") != 1 || !strings.HasPrefix(s, "a\n") || !strings.Contains(s, "\nz\n") {
		t.Errorf("%s", s)
	}
}

// Logs hold a project's code and output; other users of the machine cannot read them.
func TestRunsArePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // Windows has no such permission bits
	}
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".probaci.yml": oneJob, ".probaci/runs/old/jobs/a/log.txt": "x"})
	checkRun(t, dir)
	logs, _ := filepath.Glob(filepath.Join(dir, ".probaci", "runs", "2*", "jobs", "*", "log.txt"))
	if len(logs) == 0 {
		t.Fatal("no log was written")
	}
	folders, _ := filepath.Glob(filepath.Join(dir, ".probaci", "runs", "2*"))
	for _, p := range append(append(logs, folders...), filepath.Join(dir, ".probaci", "runs")) { // the last one covers older runs
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is %v", p, fi.Mode().Perm())
		}
	}
}

func TestTheIgnoreFileIsCompletedWhateverItsLineEnds(t *testing.T) {
	for _, text := range []string{"a\r\n# probaci run state (x)\r\n/.probaci/runs/\r\nz\r\n", "# probaci run state (x)\n/.probaci/runs/"} {
		dir := t.TempDir()
		testutil.Write(t, dir, map[string]string{"go.mod": "module x\n", ".gitignore": text})
		for range 2 {
			if out, code := pbc(t, dir, "init", "--force"); code != 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
		}
		b, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
		got := strings.Fields(string(b))
		if n := strings.Count(string(b), "/.probaci/backups/"); n != 1 || !slices.Contains(got, "/.probaci/backups/") || !slices.Contains(got, "/.probaci/runs/") || strings.Contains(text, "\r") != strings.Contains(string(b), "backups/\r\n") {
			t.Errorf("%q", b)
		}
	}
}

func TestRemoteLogsMaskTheRestOfADotenvFile(t *testing.T) {
	testutil.RequireListen(t)
	declared, other, token := testutil.Hex(t, 12), testutil.Hex(t, 12), testutil.Hex(t, 12)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			fmt.Fprintf(w, "declared %s other %s\n", declared, other)
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			fmt.Fprint(w, `{"total_count":1,"jobs":[{"id":7,"name":"test","conclusion":"failure"}]}`)
		default:
			fmt.Fprint(w, `{"total_count":1,"workflow_runs":[{"id":1,"name":"CI","status":"completed","conclusion":"failure"}]}`)
		}
	}))
	defer srv.Close()
	t.Setenv("GH_ENTERPRISE_TOKEN", token)
	host := strings.TrimPrefix(srv.URL, "http://")
	name, _, _ := strings.Cut(host, ":")
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nsecrets: {A_TOKEN: {from: dotenv}}\njobs: [{name: a, kind: custom, tiers: [full], run: 'true'}]\n", ".env": "A_TOKEN=" + declared + "\nOTHER_SECRET=" + other + "\n"})
	testutil.Git(t, dir, "remote", "add", "origin", "https://"+name+"/acme/app.git")
	out, code := pbc(t, dir, "remote", "logs", "--api-url", srv.URL)
	if code != 0 && code != 1 || !strings.Contains(out, "declared ***") || strings.Contains(out, other) || strings.Contains(out, declared) {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// A configuration that cannot be read names no secret to mask, and that is said.
func TestRemoteLogsSayWhenTheConfigurationCannotNameSecrets(t *testing.T) {
	testutil.RequireListen(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"total_count":0,"workflow_runs":[]}`)
	}))
	defer srv.Close()
	t.Setenv("GH_ENTERPRISE_TOKEN", testutil.Hex(t, 12))
	name, _, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	for config, want := range map[string]bool{
		"version: 1\nsecrets: {A_TOKEN: {from: env, key: X}}\n":                                                      true,
		"version: 1\nsecrets: {A_TOKEN: {from: env}}\njobs: [{name: a, kind: custom, tiers: [full], run: 'true'}]\n": false,
		"": false, // no configuration declares nothing
	} {
		files := map[string]string{"a.txt": "a\n"}
		if config != "" {
			files[".probaci.yml"] = config
		}
		dir := testutil.Repo(t, files)
		testutil.Git(t, dir, "remote", "add", "origin", "https://"+name+"/acme/app.git")
		cmd := exec.Command(bin, "remote", "logs", "--api-url", srv.URL)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := strings.Contains(string(out), "masked only by shape, because it cannot be read"); got != want {
			t.Errorf("%q: said %v, want %v\n%s", config, got, want, out)
		}
	}
}
