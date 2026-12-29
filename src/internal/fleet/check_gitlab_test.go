package fleet_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func gitLab(t *testing.T, files map[string]string, pools ...fleet.Pool) *fleet.Report {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, files)
	got, err := fleet.CheckGitLab(dir, pools)
	must(t, err)
	return got
}

// jobs lists the jobs with a finding of this kind, as file:line job.
func jobs(r *fleet.Report, kind string) []string {
	out := []string{}
	for _, f := range r.Findings {
		if f.Kind == kind {
			out = append(out, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Job))
		}
	}
	return out
}

func TestAForkAtGitLabCannotReachARunnerUnseen(t *testing.T) {
	const mr, same = `$CI_PIPELINE_SOURCE == "merge_request_event"`, `$CI_MERGE_REQUEST_SOURCE_PROJECT_ID == $CI_PROJECT_ID`
	never := func(c string) string { return "  - {if: '" + c + "', when: never}\n" }
	on := func(c string) string { return "  - if: '" + c + "'\n" }
	for _, c := range []struct {
		name, workflow, job string
		safe                bool
	}{
		{"no rules is for branches and tags", "", "", true},
		{"no rules, but the pipeline has some", on(mr), "", false},
		{"the rule of the snippet", "", "  rules:\n" + never(fleet.GitLabFork) + on(mr), true},
		{"the rule of the snippet for the whole pipeline", never(fleet.GitLabFork) + on(mr), "", true},
		{"any merge request", "", "  rules:\n" + on(mr), false},
		{"no condition", "", "  rules:\n  - when: always\n", false},
		{"only from the project", "", "  rules:\n" + on(mr+" && "+same), true},
		{"or from the project", "", "  rules:\n" + on(mr+" || "+same), false},
		{"never too late", "", "  rules:\n" + on(mr) + never(fleet.GitLabFork), false},
		{"never for some files only", "", "  rules:\n  - {if: '" + mr + "', when: never, changes: [a]}\n" + on(mr), false},
		{"never for something else", "", "  rules:\n" + never(mr+" && $X") + on(mr), false},
		{"branches", "", "  rules:\n" + on("$CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH") + on("$CI_COMMIT_TAG") + on("$CI_COMMIT_BRANCH =~ /^release/"), true},
		{"no branch", "", "  rules:\n" + on("$CI_COMMIT_BRANCH == null"), false},
		{"an empty branch", "", "  rules:\n" + on(`$CI_COMMIT_BRANCH == ""`), false},
		{"a push", "", "  rules:\n" + on(`$CI_PIPELINE_SOURCE == "push"`), true},
		{"not a merge request", "", "  rules:\n" + on(`$CI_PIPELINE_SOURCE != "merge_request_event"`), true},
		{"a variable", "", "  rules:\n" + on("$DEPLOY"), false},
		{"an operator in a pattern", "", "  rules:\n" + on(`$T =~ /a && $CI_COMMIT_TAG && b/`), false},
		{"only merge requests", "", "  only: [merge_requests]\n", false},
		{"only main", "", "  only: [main]\n", true},
		{"only some files", "", "  only: {changes: [a]}\n", false},
		{"except merge requests", on(mr), "  except: [merge_requests]\n", true},
	} {
		text := ""
		if c.workflow != "" {
			text = "workflow:\n  rules:\n" + strings.ReplaceAll(c.workflow, "  - ", "    - ")
		}
		got := gitLab(t, map[string]string{".gitlab-ci.yml": text + "test:\n  tags: [office]\n  timeout: 5 minutes\n  script: [make]\n" + c.job})
		if got.Files != 1 || got.Jobs != 1 {
			t.Fatalf("%s: looked at %d files and %d jobs", c.name, got.Files, got.Jobs)
		}
		if unsafe := has(got, "fork"); unsafe == c.safe {
			t.Errorf("%s: safe is %v, want %v", c.name, !unsafe, c.safe)
		}
	}
}

func TestWhichJobsAPoolAtGitLabTakes(t *testing.T) {
	files := map[string]string{
		".gitlab-ci.yml": `include:
  - local: /ci/base.yml
  - ci/more/*.yml
  - project: acme/shared
    file: x.yml
default:
  tags: [office]
  timeout: 10 minutes
variables: {ARCH: arm64, KIND: {value: linux}}
.gpu: {tags: [office, gpu]}
.list: {tags: [linux]}
plain: {script: [a]}
own: {script: [a], tags: [linux]}
capital: {script: [a], tags: [Linux]}
untagged: {script: [a], tags: []}
lent: {script: [a], tags: [saas-linux-small-amd64]}
extends: {script: [a], extends: [.base, .gpu]}
variable: {script: [a], tags: [$KIND, "${ARCH}"]}
unknown: {script: [a], tags: [$ELSEWHERE]}
refers: {script: [a], tags: [!reference [.list, tags], arm64]}
matrix:
  script: [a]
  parallel: {matrix: [{OS: [linux, windows], N: 1}, {OS: saas-macos-medium-m1}]}
  tags: [$OS]
alone: {script: [a], inherit: {default: false}}
absent: {script: [a], extends: .shared}
start: {trigger: {project: a/b}}
`,
		"ci/base.yml":        ".base: {tags: [base], timeout: 5 minutes}\nfrom-base: {script: [a], extends: .base}\n",
		"ci/more/one.yml":    "from-glob: {script: [a], tags: [gpu]}\n",
		"ci/other/three.yml": "not-included: {script: [a], tags: [gpu]}\n",
	}
	linux, office := fleet.Pool{Name: "l", Labels: []string{"linux", "arm64"}}, fleet.Pool{Name: "o", Labels: []string{"office"}}
	got := gitLab(t, files, linux, office)
	want := []string{"ci/base.yml:2 from-base", "ci/more/one.yml:1 from-glob"}
	for i, line := range strings.Split(files[".gitlab-ci.yml"], "\n") {
		for _, name := range []string{"capital", "extends", "matrix"} {
			if strings.HasPrefix(line, name+":") {
				want = append(want, fmt.Sprintf(".gitlab-ci.yml:%d %s", i+1, name))
			}
		}
	}
	waits := jobs(got, "labels")
	slices.Sort(waits)
	slices.Sort(want)
	if !slices.Equal(waits, want) {
		t.Errorf("without a pool:\n%q, want\n%q", waits, want)
	}
	// All but untagged, lent, alone and start; not-included is in no pipeline.
	if got.Files != 3 || got.Jobs != 11 {
		t.Errorf("%d files and %d jobs", got.Files, got.Jobs)
	}
	if limit := jobs(got, "timeout"); len(limit) != 0 {
		t.Errorf("a default time limit was not seen: %q", limit)
	}
	if away := jobs(got, "called"); !slices.Equal(away, []string{".gitlab-ci.yml:1 include", ".gitlab-ci.yml:26 absent"}) {
		t.Errorf("what is not in the project: %q", away)
	}
	// A pool without labels is for jobs without tags.
	if got := gitLab(t, files, linux, office, fleet.Pool{Name: "any"}); got.Jobs != 13 {
		t.Errorf("with a pool for jobs without tags: %d jobs", got.Jobs)
	}
}

func TestAChildPipelineIsAsOpenAsTheJobThatStartsIt(t *testing.T) {
	child := "deploy:\n  tags: [office]\n  timeout: 5m\n  script: [a]\n  rules: [{if: '$CI_PIPELINE_SOURCE == \"parent_pipeline\"'}]\ndeeper:\n  trigger: {include: {local: grand.yml}}\n"
	for guard, open := range map[string]bool{"": true, "    - if: '" + fleet.GitLabFork + "'\n      when: never\n": false} {
		got := gitLab(t, map[string]string{
			".gitlab-ci.yml": "start:\n  rules:\n" + guard + "    - when: always\n  trigger:\n    include: child.yml\n",
			"child.yml":      child,
			"grand.yml":      "last: {tags: [office], script: [a], timeout: 5m}\nagain: {trigger: {include: child.yml}}\n",
		})
		want := []string{}
		if open {
			want = []string{"child.yml:1 deploy", "grand.yml:1 last"}
		}
		if forks := jobs(got, "fork"); got.Files != 3 || got.Jobs != 2 || !slices.Equal(forks, want) {
			t.Errorf("guard %q: %d files, %d jobs, %q", guard, got.Files, got.Jobs, forks)
		}
	}
}

func TestHostileGitLabFilesEnd(t *testing.T) {
	outside := t.TempDir()
	testutil.Write(t, outside, map[string]string{"x.yml": "secret-job: {script: [a], tags: [office]}\n"})
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".gitlab-ci.yml": `include: [loop.yml, ../x.yml, link.yml]
.a: {extends: .b, tags: [!reference [.a, tags], !reference [.a, tags], !reference [.a, tags], !reference [.a, tags]]}
.b: {extends: .a}
job: {extends: .a, script: [a]}
`, "loop.yml": "include: .gitlab-ci.yml\n"})
	if err := os.Symlink(filepath.Join(outside, "x.yml"), filepath.Join(dir, "link.yml")); err != nil {
		t.Fatal(err)
	}
	got, err := fleet.CheckGitLab(dir, nil)
	must(t, err)
	for _, f := range got.Findings {
		if f.Job == "secret-job" {
			t.Errorf("a file outside the project was read: %+v", f)
		}
	}
	if len(jobs(got, "called")) != 2 {
		t.Errorf("%+v", got.Findings)
	}
}

func TestBothKindsOfPipelinesAreChecked(t *testing.T) {
	setup := &fleet.Setup{
		Connections: []fleet.Connection{{Name: "hub", Platform: "github"}, {Name: "lab", Platform: "gitlab"}},
		Pools:       []fleet.Pool{{Name: "a", On: "hub", Labels: []string{"self-hosted"}}, {Name: "b", On: "lab", Labels: []string{"office"}, Timeout: "30m"}},
	}
	dir := t.TempDir()
	if _, err := setup.Check(dir); err == nil || !strings.Contains(err.Error(), ".gitlab-ci.yml") {
		t.Errorf("a folder without either: %v", err)
	}
	testutil.Write(t, dir, map[string]string{".gitlab-ci.yml": "spec: {inputs: {}}\n---\n" + fleet.Snippet(setup.Pools[1], setup.Connections[1])})
	got, err := setup.Check(dir)
	must(t, err)
	if got.Files != 1 || got.Jobs != 1 || len(got.Findings) != 0 { // what probaci hands out passes its own check
		t.Errorf("%+v", got)
	}
	testutil.Write(t, dir, map[string]string{".github/workflows/ci.yml": "on: push\njobs:\n  a: {runs-on: office, timeout-minutes: 5}\n"})
	got, err = setup.Check(dir)
	must(t, err)
	if got.Files != 2 || got.Jobs != 2 || len(got.Findings) != 1 || got.Findings[0].File != ".github/workflows/ci.yml" {
		t.Errorf("a pool of GitLab's was offered to GitHub: %+v", got)
	}
}
