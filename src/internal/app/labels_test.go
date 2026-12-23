package app_test

import (
	"testing"

	"github.com/simtabi/local-ci/src/internal/app"
)

func TestProjectsOfOneNameGetANumber(t *testing.T) {
	got := app.Labels([]string{"/a/api", "/b/web", "/b/api", "/a/api"})
	if len(got) != 3 || got["/a/api"] != "api" || got["/b/web"] != "web" || got["/b/api"] != "api (2)" {
		t.Errorf("%v", got)
	}
}
