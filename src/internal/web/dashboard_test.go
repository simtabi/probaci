package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// wrote puts lines into a file of the fleet, as the supervisor does.
func wrote[E any](t *testing.T, file string, all []E) {
	t.Helper()
	dir, err := fleet.Dir()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, one := range all {
		raw, _ := json.Marshal(one)
		b.Write(append(raw, '\n'))
	}
	testutil.Write(t, dir, map[string]string{file: b.String()})
}

func TestTheOldAddressOfAProjectLeadsToIt(t *testing.T) {
	testutil.Isolate(t)
	b := signIn(t, newServer(t, false, project(t, conf), project(t, conf)))
	w := b.get("/?project=1&next=//evil.example")
	if w.Code != 303 || w.Header().Get("Location") != "/project?project=1" {
		t.Errorf("%d %s", w.Code, w.Header().Get("Location"))
	}
}

func TestHomeSaysWhatNeedsALook(t *testing.T) {
	testutil.Isolate(t)
	b := signIn(t, newServer(t, false, project(t, conf)))
	if page := b.get("/").Body.String(); !strings.Contains(page, "no run yet") || !strings.Contains(page, "Nothing. ") {
		t.Error("a new project is not quiet")
	}
	id := b.run(url.Values{}) // one of its jobs fails
	setup(t, oneConnection+onePool)
	page := b.get("/").Body.String()
	for _, want := range []string{"The last run did not pass", `href="/runs/` + id + `"`, "No job is taken now", "runners service install"} {
		if !strings.Contains(page, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	b.run(url.Values{"job": {"good"}})
	st := running()
	st.Service = true
	saw(t, st)
	page = b.get("/").Body.String()
	if strings.Contains(page, "No job is taken now") || strings.Contains(page, "did not pass") || !strings.Contains(page, "started by this computer") {
		t.Error("home does not follow what changed")
	}
}

func TestActivityIsFilteredAndPaged(t *testing.T) {
	testutil.Isolate(t)
	b := signIn(t, newServer(t, false, project(t, conf)))
	var events []fleet.Event
	for i := range 120 {
		e := fleet.Event{Time: time.Now().UTC().Format(time.RFC3339), Kind: "started", Pool: "fast", Text: fmt.Sprintf("event %03d.", i)}
		if i%10 == 0 {
			e.Kind, e.Pool = "problem", "slow"
		}
		events = append(events, e)
	}
	wrote(t, "events.jsonl", events)
	for query, want := range map[string]struct {
		n           int
		first, last string
	}{
		"":                           {50, "event 119.", "event 070."},
		"?from=100":                  {20, "event 019.", "event 000."},
		"?from=-4":                   {50, "event 119.", "event 070."},
		"?from=900":                  {50, "event 119.", "event 070."},
		"?kind=problem":              {12, "event 110.", "event 000."},
		"?pool=slow&kind=started":    {0, "None of these", "None of these"},
		"?pool=%3Cb%3E&kind=%3Cb%3E": {50, "event 119.", "event 070."},
	} {
		page := b.get("/runners/activity" + query).Body.String()
		if n := strings.Count(page, "event "); n != want.n || !strings.Contains(page, want.first) || !strings.Contains(page, want.last) || strings.Contains(page, "<b>") {
			t.Errorf("%q shows %d events", query, n)
		}
	}
	if page := b.get("/runners/activity?pool=fast").Body.String(); !strings.Contains(page, `href="?from=50&amp;pool=fast">Older`) || strings.Contains(page, ">Newer<") {
		t.Error("the next page loses the filter")
	}
}

func TestUsageShowsWhatWasDone(t *testing.T) {
	testutil.Isolate(t)
	b := signIn(t, newServer(t, false, project(t, conf)))
	if page := b.get("/runners/usage").Body.String(); !strings.Contains(page, "No job in the last 30 days") {
		t.Error("an empty page says nothing")
	}
	waited := 75
	at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }
	wrote(t, "jobs.jsonl", []fleet.Done{
		{Runner: aRunner, Pool: "older", Site: "GitHub", Hosted: true, System: "linux", Processor: "arm64", Job: "old", Result: "Succeeded", Began: at(481 * time.Hour), Ended: at(480 * time.Hour)},
		{Runner: aRunner, Pool: "fast", Site: "GitHub", Place: "acme/widgets", Hosted: true, System: "macos", Job: "<i>build</i>", Result: "Failed", Began: at(100 * time.Minute), Ended: at(0), Waited: &waited},
	})
	page := b.get("/runners/usage?days=7").Body.String()
	for _, want := range []string{"$6.20", "&lt;i&gt;build&lt;/i&gt;", "acme/widgets at GitHub", fleet.RatesOf, "waited 1m15s on average", "longest 1m15s", "known for 1 of 1 job"} {
		if !strings.Contains(page, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	if strings.Contains(page, "not known") || strings.Count(b.get("/runners/usage?days=30").Body.String(), "not known") != 3 { // the older one, in each table
		t.Error("a wait that is not known is not said to be so")
	}
	if strings.Contains(page, "older") || !strings.Contains(b.get("/runners/usage?days=99").Body.String(), "older") {
		t.Error("the days are not kept to")
	}
}

func TestHealthAsksTheServersOnlyWhenTold(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	s := newServer(t, false, project(t, conf))
	var asked []bool
	s.opts.Health = func(_ context.Context, setup *fleet.Setup, ask bool) []doctor.Check {
		asked = append(asked, ask)
		return []doctor.Check{{Name: "one", Status: "ok"}, {Name: "two", Status: "fail", Detail: "gone", Fix: "<put> it back"}}
	}
	b := signIn(t, s)
	page := b.get("/runners/health").Body.String()
	b.get("/runners/health?ask=1")
	if fmt.Sprint(asked) != "[false true]" {
		t.Errorf("asked %v", asked)
	}
	if !strings.Contains(pane(t, page, "fix", "all"), "&lt;put&gt; it back") || strings.Contains(pane(t, page, "fix", "all"), ">one<") {
		t.Error("what is wrong does not come first")
	}
	if os.Getenv("PROBACI_CONFIG_DIR") == "" {
		t.Error("the test is not isolated")
	}
}
