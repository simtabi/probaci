package app

import (
	"testing"

	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// An MCP client may leave the tier out. That is pre-push, which must not pass when no
// job is in it.
func TestARunWithoutATierIsPrePush(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: slow, kind: custom, tiers: [full], run: 'true'}\n"})
	for _, tier := range []string{"", "pre-push"} {
		_, _, err := Run(t.Context(), RunInput{Path: dir, Tier: tier}, nil)
		if exitcode.Of(err) != exitcode.ConfigError {
			t.Errorf("tier %q: %v", tier, err)
		}
	}
}

func TestARetryOfNothingInAnEmptyTierIsNoPass(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: slow, kind: custom, tiers: [full], run: 'true'}\n"})
	if _, code, err := Run(t.Context(), RunInput{Path: dir, Jobs: []string{"slow"}}, nil); err != nil || code != exitcode.Pass {
		t.Fatal(code, err)
	}
	if _, _, err := Run(t.Context(), RunInput{Path: dir, OnlyFailed: true}, nil); exitcode.Of(err) != exitcode.ConfigError {
		t.Error(err)
	}
}

func TestABuiltInCheckOfAnotherTierRunsByName(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: scan, kind: secrets, builtin: secret-scan, tiers: [full]}\n"})
	if _, code, err := Run(t.Context(), RunInput{Path: dir, Jobs: []string{"scan"}}, nil); err != nil || code != exitcode.Pass {
		t.Error(code, err)
	}
}

// As in the job's own tier: no file of it changed, so there is nothing to check.
func TestANamedJobWithoutChangesIsNoMistakeInTheConfiguration(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": "version: 1\nrunner: {isolation: host}\njobs:\n  - {name: slow, kind: custom, tiers: [full], paths: ['a/**'], run: 'false'}\n"})
	if _, code, err := Run(t.Context(), RunInput{Path: dir, Jobs: []string{"slow"}, ChangedOnly: true}, nil); err != nil || code != exitcode.Pass {
		t.Error(code, err)
	}
}
