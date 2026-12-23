package doctor_test

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/doctor"
)

func TestEveryUnpinnedImageIsListed(t *testing.T) {
	pinned := "x@sha256:" + strings.Repeat("a", 64)
	cfg := &config.Config{
		Images:   map[string]string{"node": "node:24", "go": pinned},
		Services: map[string]config.Service{"db": {Image: "postgres:17"}, "ok": {Image: pinned}},
		Jobs:     []config.Job{{Name: "a", Image: "alpine:3"}, {Name: "b", Image: "node"}, {Name: "c", Image: pinned}, {Name: "d", Image: "alpine:3"}},
	}
	var got []string
	for _, c := range doctor.Run(t.TempDir(), cfg, nil).Checks {
		if strings.Contains(c.Detail, "not pinned") {
			got = append(got, c.Name+" "+strings.Fields(c.Detail)[0])
		}
	}
	if want := "image:node node:24, job-image:a alpine:3, job-image:d alpine:3, service-image:db postgres:17"; strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
}
