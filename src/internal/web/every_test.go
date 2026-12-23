package web

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestOneRunOverEveryProject(t *testing.T) {
	testutil.Isolate(t)
	good := project(t, strings.Replace(conf, "exit 1", "exit 0", 1))
	bad := project(t, conf)
	broken := project(t, "version: 1\njobs: 3\n")
	s := newServer(t, false, good, bad, broken)
	b := signIn(t, s)
	if page := b.get("/").Body.String(); !strings.Contains(page, `name="every"`) || !strings.Contains(page, `name="parallel"`) {
		t.Error("the form does not offer every project")
	}
	for name, form := range map[string]url.Values{
		"none at once":     {"parallel": {"0"}},
		"too many at once": {"parallel": {"17"}},
		"not a number":     {"parallel": {"two"}},
		"jobs of one":      {"job": {"good"}},
	} {
		form.Set("tier", "pre-push")
		form.Set("every", "1")
		if w := b.post("/runs", form); w.Code != 400 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if w := b.post("/runs", url.Values{"tier": {"pre-push"}, "every": {"1"}, "parallel": {"2"}}); w.Code != 303 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	s.live.wg.Wait()
	w := b.get("/runs/current")
	page := w.Body.String()
	if w.Code != 200 || !strings.Contains(page, "The run is over") || !strings.Contains(page, "3 projects") || strings.Contains(page, "Run in progress") {
		t.Fatalf("%d %s", w.Code, page)
	}
	ids := regexp.MustCompile(`<a href="/runs/([0-9]{8}T[^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(ids) != 2 {
		t.Fatalf("two projects have a record to open, the page links to %d", len(ids))
	}
	if a, c := recordIn(t, good, ids[0][1]), recordIn(t, bad, ids[1][1]); a.Status != "pass" || c.Status != "fail" {
		t.Errorf("records: %s, %s", a.Status, c.Status)
	}
	run, _, _ := s.live.get(0)
	if run.Each[2].Status != "error" || run.Each[2].Err == "" {
		t.Errorf("the project without a usable configuration: %+v", run.Each[2])
	}
	names := map[string]bool{}
	for _, j := range run.Jobs {
		names[j.Job] = true
	}
	if len(names) != len(run.Jobs) || !names[run.Each[0].Name+" · good"] || !names[run.Each[1].Name+" · good"] {
		t.Errorf("jobs of two projects are mixed up: %v", names)
	}
	// With one project there is nothing to choose.
	if page := signIn(t, newServer(t, false, good)).get("/").Body.String(); strings.Contains(page, `name="every"`) {
		t.Error("one project, yet the form offers every one")
	}
}

func TestARunOverEveryProjectIsListedAndCancelled(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, slowConf), project(t, slowConf))
	b := signIn(t, s)
	b.post("/runs", url.Values{"tier": {"pre-push"}, "every": {"1"}, "parallel": {"2"}})
	waitFor(t, "output of both", func() bool {
		r, _, _ := s.live.get(0)
		n := 0
		for _, l := range r.Lines {
			n += strings.Count(l.Text, "began")
		}
		return n == 2
	})
	if n := strings.Count(b.get("/runs").Body.String(), `<td><a href="/runs/current">`); n != 2 {
		t.Errorf("%d of the two runs in progress lead to their page", n)
	}
	if w := b.post("/runs", url.Values{"tier": {"pre-push"}, "every": {"1"}}); w.Code != 409 {
		t.Errorf("a second run: %d", w.Code)
	}
	b.post("/runs/current/cancel", nil)
	s.live.wg.Wait()
	run, _, _ := s.live.get(0)
	for _, p := range run.Each {
		if rec := recordIn(t, p.Root, p.RunID); rec.ExitName != "cancelled" {
			t.Errorf("%s: %s", p.Name, rec.ExitName)
		}
	}
}

func recordIn(t *testing.T, root, id string) *report.Record {
	t.Helper()
	rec, err := app.LastRecord(root, id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}
