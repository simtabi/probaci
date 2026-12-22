package detect_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

const goodWorkflow = "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n"

func TestEveryCIPlatformIsFoundAndLinted(t *testing.T) {
	cases := []struct{ name, file, lint, tool string }{
		{"github", ".github/workflows/ci.yaml", "actionlint", "actionlint"},
		{"gitea", ".gitea/workflows/ci.yml", "actionlint", "actionlint"},
		{"forgejo", ".forgejo/workflows/ci.yml", "actionlint", "actionlint"},
		{"gitlab", ".gitlab-ci.yml", "syntax", "yamllint"},
		{"circleci", ".circleci/config.yml", "syntax", "yamllint"},
		{"drone", ".drone.yml", "syntax", "yamllint"},
		{"woodpecker", ".woodpecker/build.yaml", "syntax", "yamllint"},
		{"travis", ".travis.yml", "syntax", "yamllint"},
		{"azure", "azure-pipelines.yml", "syntax", "yamllint"},
		{"bitbucket", "bitbucket-pipelines.yml", "syntax", "yamllint"},
		{"buildkite", ".buildkite/pipeline.yml", "syntax", "yamllint"},
		{"jenkins", "Jenkinsfile", "none", ""},
	}
	if len(cases) != 12 {
		t.Fatalf("%d platforms covered, want 12", len(cases))
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			testutil.Write(t, dir, map[string]string{c.file: goodWorkflow})
			res, err := detect.Run(dir, detect.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.CIPlatforms) != 1 || res.CIPlatforms[0].Name != c.name || res.CIPlatforms[0].Lint != c.lint || !has(res.CIPlatforms[0].Files, c.file) {
				t.Fatalf("platforms: %+v", res.CIPlatforms)
			}
			var lint *config.Job
			for _, j := range config.Generate(res).Jobs {
				if j.Name == "workflow-lint-"+c.name {
					lint = &j
				}
			}
			if c.tool == "" {
				if lint != nil {
					t.Errorf("%s is only detected, but has a check: %+v", c.name, lint)
				}
				return
			}
			if lint == nil || lint.Tool != c.tool || lint.Network != "none" {
				t.Errorf("check: %+v", lint)
			}
		})
	}
}

// The command is what init writes, so it is run here as a job would run it.
func TestABrokenGiteaWorkflowFails(t *testing.T) {
	if _, err := exec.LookPath("actionlint"); err != nil {
		t.Log("actionlint is not installed; only the command's text is checked")
	}
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".gitea/workflows/ci.yml": strings.Replace(goodWorkflow, "echo hi", "echo ${{ nope.x }}", 1)})
	res, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	run := find(t, res, ".", "repo").Checks[0].Run
	if run != "actionlint -oneline .gitea/workflows/*.y*ml" {
		t.Fatalf("actionlint reads only .github on its own; the files must be named: %s", run)
	}
	if _, err := exec.LookPath("actionlint"); err == nil {
		cmd := exec.Command("sh", "-c", run)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), ".gitea/workflows/ci.yml:6") {
			t.Errorf("a broken workflow passed: %v %s", err, out)
		}
	}
}

func TestOptionalChecksNeedTheProjectsOwnConfig(t *testing.T) {
	for file, check := range map[string]string{
		".yamllint": "yaml-lint", ".commitlintrc.yml": "commitlint", ".semgrep.yml": "sast", ".semgrep/rules.yml": "sast",
	} {
		dir := t.TempDir()
		testutil.Write(t, dir, map[string]string{"a.yml": "a: 1\n"})
		names := func() string {
			res, err := detect.Run(dir, detect.Options{})
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, p := range res.Packages {
				for _, c := range p.Checks {
					out = append(out, c.Name)
				}
			}
			return " " + strings.Join(out, " ") + " "
		}
		if n := names(); strings.Contains(n, " "+check+" ") {
			t.Errorf("%s without %s: %s", check, file, n)
		}
		testutil.Write(t, dir, map[string]string{file: "rules: {}\n"})
		if n := names(); !strings.Contains(n, " "+check+" ") {
			t.Errorf("no %s with %s: %s", check, file, n)
		}
	}
}

func TestVersionMismatches(t *testing.T) {
	step := func(with string) string {
		return "on: push\njobs:\n  a:\n    strategy:\n      matrix:\n        go: ['1.25', '1.27']\n        old: ['1.20']\n        include:\n          - {node: 20}\n    steps:\n      - uses: x\n        with: {" + with + "}\n"
	}
	project := map[string]string{
		"go.mod": "module x\n\ngo 1.27\n", ".nvmrc": "v22.1.0\n",
		"package.json": `{"name":"x"}`, "api/composer.json": `{"name":"a/b","require":{"php":"^8.3"}}`,
	}
	for with, want := range map[string]string{
		"go-version: '1.27'": "", "go-version: 1.27.5": "", "go-version: '1.26.x'": "go.mod says 1.27",
		"go-version: stable": "", "php-version: '99999999999999999999999'": "", "go-version: '${{ matrix.go }}'": "", "go-version: '${{ matrix.old }}'": "sets go-version to 1.20",
		"go-version: '${{ env.GO }}'": "", "node-version: 22": "", "node-version: '20'": ".nvmrc says v22.1.0",
		"node-version: '${{ matrix.node }}'": ".nvmrc says v22.1.0",
		"php-version: '8.4'":                 "", "php-version: '8.2'": "api/composer.json says ^8.3", "php-version: '9.0'": "api/composer.json says ^8.3", "python-version: '3.9'": "",
	} {
		dir := t.TempDir()
		testutil.Write(t, dir, project)
		testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": step(with)})
		res, err := detect.Run(dir, detect.Options{})
		if err != nil {
			t.Fatal(err)
		}
		got := detect.VersionMismatches(res)
		if (want == "") != (len(got) == 0) || want != "" && !strings.Contains(got[0], want) {
			t.Errorf("%s: %q, want %q", with, got, want)
		}
	}
}
