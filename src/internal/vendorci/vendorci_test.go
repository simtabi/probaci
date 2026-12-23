package vendorci_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/testutil"
	"github.com/simtabi/local-ci/src/internal/vendorci"
)

// programs puts stand-ins on PATH that print their arguments and input.
func programs(t *testing.T, end map[string]string) {
	t.Helper()
	bin := t.TempDir()
	for name, last := range end {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho \"$(basename \"$0\") $*\"\ncat\n"+last+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
}

func TestEachPlatformGetsItsOwnProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // the stand-ins are shell scripts
	}
	testutil.Isolate(t)
	programs(t, map[string]string{"gitlab-ci-local": "", "circleci": "", "drone": "", "woodpecker-cli": "", "jenkins-cli": "", "travis": "", "act": ""})
	files := map[string]string{
		"gitlab": ".gitlab-ci.yml", "circleci": ".circleci/config.yml", "drone": ".drone.yml", "woodpecker": ".woodpecker/a.yml", "jenkins": "Jenkinsfile",
		"travis": ".travis.yml", "github": ".github/workflows/a.yml", "gitea": ".gitea/workflows/a.yml", "forgejo": ".forgejo/workflows/a.yml",
	}
	want := map[string][2]string{
		"gitlab": {"gitlab-ci-local --preview", "gitlab-ci-local"}, "circleci": {"circleci config validate", "circleci local execute"},
		"drone": {"drone lint .drone.yml", "drone exec"}, "woodpecker": {"woodpecker-cli lint .woodpecker/a.yml", "woodpecker-cli exec"},
		"jenkins": {"jenkins-cli declarative-linter\nthe Jenkinsfile", ""}, "travis": {"travis lint --no-interactive .travis.yml", ""},
		"github": {"", "act push"}, "gitea": {"", "act push -W .gitea/workflows"}, "forgejo": {"", "act push -W .forgejo/workflows"},
	}
	for platform, file := range files {
		dir := t.TempDir()
		testutil.Write(t, dir, map[string]string{file: "the " + file})
		for i, set := range []map[string]vendorci.Program{vendorci.Linters, vendorci.Runners} {
			var out bytes.Buffer
			all, err := vendorci.Run(t.Context(), dir, set, "", nil, &out)
			if err != nil || len(all) != 1 || all[0].Platform != platform {
				t.Fatalf("%s: %+v %v", platform, all, err)
			}
			if w := want[platform][i]; strings.TrimSpace(out.String()) != w || (all[0].Status == "none") != (w == "") {
				t.Errorf("%s: ran %q (%s), want %q", platform, out.String(), all[0].Status, w)
			}
		}
	}
}

func TestHowTheProgramsEnded(t *testing.T) {
	if runtime.GOOS == "windows" {
		return
	}
	testutil.Isolate(t)
	programs(t, map[string]string{"drone": "exit 3"})
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".drone.yml": "x", ".gitlab-ci.yml": "x", "azure-pipelines.yml": "x"})
	var out bytes.Buffer
	all, err := vendorci.Run(t.Context(), dir, vendorci.Linters, "", nil, &out)
	if err != nil || vendorci.Code(all) != exitcode.CheckFailed {
		t.Fatalf("%+v %v", all, err)
	}
	got := map[string]vendorci.Result{}
	for _, r := range all {
		got[r.Platform] = r
	}
	if got["drone"].ExitCode != 3 || got["gitlab"].Status != "missing" || !strings.Contains(got["gitlab"].Reason, "https://") || got["azure"].Status != "none" {
		t.Errorf("%+v", got)
	}
	if all, _ := vendorci.Run(t.Context(), dir, vendorci.Linters, "gitlab", nil, &out); vendorci.Code(all) != exitcode.Environment {
		t.Errorf("a program that is not installed: %+v", all)
	}
	out.Reset()
	if _, err := vendorci.Run(t.Context(), dir, vendorci.Runners, "drone", []string{"--trusted"}, &out); err != nil || !strings.HasPrefix(out.String(), "drone exec --trusted") {
		t.Errorf("%q %v", out.String(), err)
	}
	if _, err := vendorci.Run(t.Context(), t.TempDir(), vendorci.Linters, "", nil, &out); exitcode.Of(err) != exitcode.Usage {
		t.Errorf("nothing to check: %v", err)
	}
}
