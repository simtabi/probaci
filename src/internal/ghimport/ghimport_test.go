package ghimport_test

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/ghimport"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestImport(t *testing.T) {
	res, err := ghimport.Import(testutil.Fixture(t, "gha"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Jobs) != 2 {
		t.Fatalf("want 2 translated jobs, got %d: %+v", len(res.Jobs), res.Jobs)
	}
	j := res.Jobs[0]
	if j.Name != "gha:ci:test:ubuntu-latest-22" || j.Image != "node:22-slim" || !strings.Contains(j.Run, "npm ci") || !strings.Contains(j.Run, "npm test") {
		t.Fatalf("bad translation: %+v", j)
	}
	if strings.Contains(j.Run, "${{") {
		t.Fatalf("expressions left in run: %s", j.Run)
	}
	if len(j.Services) != 1 || j.Services[0] != "postgres" || res.Services["postgres"].Image != "postgres:17" {
		t.Fatalf("service not mapped: %+v %+v", j.Services, res.Services)
	}
	if strings.Join(res.Secrets, ",") != "API_KEY,DB_PASSWORD" {
		t.Fatalf("secrets: %v", res.Secrets)
	}
	reasons := ""
	for _, u := range res.Unmapped {
		reasons += u.Job + ":" + u.Reason + "\n"
	}
	for _, want := range []string{"reusable workflow", "codecov/codecov-action", "macos", "expressions"} {
		if !strings.Contains(reasons, want) {
			t.Errorf("unmapped list should mention %q:\n%s", want, reasons)
		}
	}
}

func TestImportNoWorkflows(t *testing.T) {
	res, err := ghimport.Import(t.TempDir())
	if err != nil || len(res.Jobs) != 0 {
		t.Fatalf("got %+v %v", res, err)
	}
}
