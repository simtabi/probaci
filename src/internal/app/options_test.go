package app

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// An MCP client may leave the tier out. That is pre-push, which must not pass when no
// job is in it.
func TestARunWithoutATierIsPrePush(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: slow, kind: custom, tiers: [full], run: 'true'}\n"})
	for _, tier := range []string{"", "pre-push"} {
		_, _, err := Run(t.Context(), RunInput{Path: dir, Tier: tier}, nil)
		if exitcode.Of(err) != exitcode.ConfigError {
			t.Errorf("tier %q: %v", tier, err)
		}
	}
}

func TestARetryOfNothingInAnEmptyTierIsNoPass(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: slow, kind: custom, tiers: [full], run: 'true'}\n"})
	if _, code, err := Run(t.Context(), RunInput{Path: dir, Jobs: []string{"slow"}}, nil); err != nil || code != exitcode.Pass {
		t.Fatal(code, err)
	}
	if _, _, err := Run(t.Context(), RunInput{Path: dir, OnlyFailed: true}, nil); exitcode.Of(err) != exitcode.ConfigError {
		t.Error(err)
	}
}

func TestABuiltInCheckOfAnotherTierRunsByName(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: scan, kind: secrets, builtin: secret-scan, tiers: [full]}\n"})
	if _, code, err := Run(t.Context(), RunInput{Path: dir, Jobs: []string{"scan"}}, nil); err != nil || code != exitcode.Pass {
		t.Error(code, err)
	}
}

// As in the job's own tier: no file of it changed, so there is nothing to check.
func TestANamedJobWithoutChangesIsNoMistakeInTheConfiguration(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: slow, kind: custom, tiers: [full], paths: ['a/**'], run: 'false'}\n"})
	if _, code, err := Run(t.Context(), RunInput{Path: dir, Jobs: []string{"slow"}, ChangedOnly: true}, nil); err != nil || code != exitcode.Pass {
		t.Error(code, err)
	}
}

// The test jobs found in a project count on the user and the database of its own service.
func TestAWorkflowsServiceDoesNotReplaceTheProjects(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{
		"composer.json":            `{"require":{"laravel/framework":"^12"},"require-dev":{"phpunit/phpunit":"^12"}}`,
		".env.example":             "DB_CONNECTION=pgsql\n",
		".github/workflows/ci.yml": "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    services:\n      postgres: {image: 'postgres:12'}\n      extra: {image: 'redis:7'}\n    steps: [{run: make}]\n",
	})
	det, err := Detect(DetectInput{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Propose(det)
	if got := cfg.Services["postgres"]; got.Image == "postgres:12" || got.Image == "" {
		t.Errorf("the project's postgres is now %+v", got)
	}
	if cfg.Services["extra"].Image != "redis:7" {
		t.Errorf("%+v", cfg.Services)
	}
	if n := len(det.Workflows.Unmapped); n == 0 || !strings.Contains(det.Workflows.Unmapped[n-1].Reason, "service postgres") {
		t.Errorf("not said: %+v", det.Workflows.Unmapped)
	}
}
