package ghimport

import (
	"strings"
	"testing"
)

// Every key of a workflow is either used or listed; none disappears.
func TestEveryIgnoredWorkflowKeyIsListed(t *testing.T) {
	res := importFile(t, `name: ci
on: push
permissions: {contents: read}
concurrency: {group: x}
defaults: {run: {shell: bash, working-directory: sub}}
jobs:
  a:
    name: Build
    runs-on: ubuntu-latest
    permissions: {contents: read}
    concurrency: one
    environment: prod
    continue-on-error: true
    outputs: {v: x}
    strategy: {fail-fast: false, max-parallel: 1, matrix: {v: [1]}}
    services: {db: {image: "postgres:17", ports: ["5432:5432"], options: --health-cmd x}}
    steps:
      - {uses: actions/checkout@v5, with: {ref: main, submodules: true, fetch-depth: 0}}
      - {id: one, run: echo hi}
`)
	got := map[string]bool{}
	for _, u := range res.Unmapped {
		got[u.Reason] = true
	}
	for _, want := range []string{
		"permissions", "concurrency", "a: permissions", "a: concurrency", "a: environment", "a: continue-on-error", "a: outputs",
		"a: strategy.max-parallel", "a: service db: ports", "a: service db: options", "a: checkout ref", "a: checkout submodules",
	} {
		found := false
		for _, u := range res.Unmapped {
			line := u.Reason
			if u.Job != "" {
				line = u.Job + ": " + line
			}
			found = found || strings.HasPrefix(line, want)
		}
		if !found {
			t.Errorf("%q is dropped without a word:\n%+v", want, got)
		}
	}
	for _, quiet := range []string{"fetch-depth", "fail-fast", "runs-on", "defaults", "name", "id"} {
		for r := range got {
			if strings.HasPrefix(r, quiet) {
				t.Errorf("%s changes nothing here and must not be listed: %s", quiet, r)
			}
		}
	}
	if len(res.Jobs) != 1 || res.Jobs[0].Dir != "sub" || !strings.Contains(res.Jobs[0].Run, "-eo pipefail") {
		t.Errorf("the workflow's own defaults: %+v", res.Jobs)
	}
}
