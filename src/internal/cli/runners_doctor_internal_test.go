package cli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestTheRunnerAndTheClockAreJudged(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	days := func(n int) time.Time { return now.AddDate(0, 0, n) }
	for what, c := range map[string]struct {
		u    fleet.Upstream
		err  error
		want []string // the status of each check
	}{
		"newest":     {fleet.Upstream{Clock: now}, nil, []string{"ok", "ok"}},
		"behind":     {fleet.Upstream{Clock: now, Deadline: days(30)}, nil, []string{"ok", "ok"}},
		"soon":       {fleet.Upstream{Clock: now, Deadline: days(3)}, nil, []string{"ok", "warn"}},
		"refused":    {fleet.Upstream{Clock: now, Deadline: days(-1)}, nil, []string{"ok", "fail"}},
		"changed":    {fleet.Upstream{Clock: now, Wrong: []string{"x"}}, nil, []string{"ok", "fail"}},
		"own image":  {fleet.Upstream{Clock: now, Deadline: days(-1)}, nil, []string{"ok", "ok"}},
		"no clock":   {fleet.Upstream{}, nil, []string{"ok", "ok"}},
		"a bit off":  {fleet.Upstream{Clock: now.Add(2 * time.Minute)}, nil, []string{"warn", "ok"}},
		"far off":    {fleet.Upstream{Clock: now.Add(-time.Hour)}, nil, []string{"fail", "ok"}},
		"no network": {fleet.Upstream{}, errors.New("away"), []string{"warn"}},
	} {
		got := upstreamChecks(c.u, c.err, now, what != "own image")
		if len(got) != len(c.want) {
			t.Errorf("%s: %+v", what, got)
			continue
		}
		for i, one := range got {
			if one.Status != c.want[i] || (one.Status != "ok") != (one.Fix != "") {
				t.Errorf("%s: %+v, want %s", what, one, c.want[i])
			}
		}
	}
	if spaceCheck(50<<30).Status != "ok" || spaceCheck(3<<30).Status != "warn" {
		t.Error("the space is not judged")
	}
}

func TestTheLastDayOfTheRunnerIsGitHubs(t *testing.T) {
	testutil.RequireListen(t)
	estimate := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	t.Setenv("PROBACI_TEST_TOKEN", testutil.Hex(t, 20))
	code, body := http.StatusOK, ""
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := "/repos/acme/app/actions/runners/deprecations/" + fleet.Pins()[0].Version; r.URL.Path != want {
			t.Errorf("asked %s, want %s", r.URL.Path, want)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	defer api.Close()
	conn := fleet.Connection{Name: "x", Platform: "github", Repo: "acme/app", API: api.URL, Token: "env:PROBACI_TEST_TOKEN"}
	for _, c := range []struct {
		code       int
		body, want string
	}{
		{http.StatusOK, `{"registration_deprecates_at":"2027-01-02T00:00:00Z","runtime_deprecates_at":"2027-02-03T00:00:00Z"}`, "2027-02-03"},
		{http.StatusOK, `{"registration_deprecates_at":null,"runtime_deprecates_at":null}`, "0001-01-01"},
		{http.StatusNotFound, `{}`, "2027-01-10"}, // a server that does not know the question
	} {
		code, body = c.code, c.body
		if got := lastDay(context.Background(), conn, estimate).Format(time.DateOnly); got != c.want {
			t.Errorf("%d %s: %s, want %s", c.code, c.body, got, c.want)
		}
	}
	version := upstreamChecks(fleet.Upstream{Latest: "9.0.0"}, nil, estimate, true)[1]
	if version.Status != "ok" || !strings.Contains(version.Detail, "9.0.0 is newer") {
		t.Errorf("%+v", version)
	}
}
