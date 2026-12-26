package web

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/report"
)

// matter is something on the first page that a person should look at.
type matter struct{ Title, Text, Link, LinkText string }

type projectRow struct {
	Index int
	Root  string
	Last  *report.Record
}

type homeData struct {
	runnersData
	Matters  []matter
	Projects []projectRow
	Today    fleet.Sum
	Waiting  int
}

// home shows at a glance what needs a look, the projects and the runners. It asks nobody:
// all of it is written down already.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("project") { // its page was here before
		http.Redirect(w, r, "/project?"+url.Values{"project": {r.URL.Query().Get("project")}}.Encode(), http.StatusSeeOther)
		return
	}
	setup, seen := s.seeRunners()
	d := homeData{runnersData: seen}
	d.Events = d.Events[:min(len(d.Events), 8)]
	for i, root := range s.opts.Projects {
		p := projectRow{Index: i, Root: root}
		if last, err := app.LastRecord(root, ""); err == nil {
			p.Last = last
			if statusClass(last.Status) == "status-red" {
				d.Matters = append(d.Matters, matter{"The last run did not pass", report.Plain(root), "/runs/" + last.ID, "Open the run"})
			}
		}
		d.Projects = append(d.Projects, p)
	}
	jobs, err := fleet.Jobs()
	if err != nil && d.Err == "" {
		d.Err = report.Plain(err.Error())
	}
	d.Today = fleet.UsageOf(jobs, 1, s.now()).Total
	for _, n := range d.Last.Waiting {
		if d.Up {
			d.Waiting += n
		}
	}
	add := func(title, text, link, linkText string) {
		d.Matters = append(d.Matters, matter{title, text, link, linkText})
	}
	switch {
	case d.Err != "":
		add("Your runners cannot be read", d.Err, "/runners/health", "Health")
	case len(setup.Pools) > 0 && !d.Up:
		add("No job is taken now", "probaci runners up is not running. In a terminal, probaci runners service install starts it now and after every restart.", "/runners/health", "Health")
	case d.Quiet:
		add("The runners have not been looked after for minutes", "probaci runners up is running but does not get on.", "/runners/activity", "Activity")
	}
	for _, p := range d.Pools {
		if p.Class == "status-red" {
			add("Pool "+p.Name+": "+p.State, p.Why, "/runners/pools/"+p.Name, "Open the pool")
		}
	}
	s.page(w, r, http.StatusOK, "home", "home", "Home", d)
}

const activityShown = 50

// kinds are the events there are, as in fleet.Event.
var kinds = []string{"up", "started", "stopped", "ended", "removed", "problem", "down"}

type activityData struct {
	Err          string
	Events       []fleet.Event
	Kinds, Pools []string
	Kind, Pool   string
	All, From    int
	Older, Newer string
	Summary      string
}

// activity lists all that is known of what probaci runners up did.
func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	_, all := s.seeRunners()
	q := r.URL.Query()
	d := activityData{Err: all.Unread, Kinds: kinds, Kind: q.Get("kind"), Pool: q.Get("pool")}
	events, err := fleet.Events(1 << 30)
	if err != nil {
		d.Err = report.Plain(err.Error())
	}
	slices.Reverse(events)
	for _, e := range events {
		if e.Pool != "" && !slices.Contains(d.Pools, e.Pool) {
			d.Pools = append(d.Pools, e.Pool)
		}
	}
	slices.Sort(d.Pools)
	if !slices.Contains(kinds, d.Kind) {
		d.Kind = ""
	}
	if !slices.Contains(d.Pools, d.Pool) {
		d.Pool = ""
	}
	events = slices.DeleteFunc(events, func(e fleet.Event) bool {
		return d.Kind != "" && e.Kind != d.Kind || d.Pool != "" && e.Pool != d.Pool
	})
	d.All = len(events)
	if d.From, err = strconv.Atoi(cmp.Or(q.Get("from"), "0")); err != nil || d.From < 0 || d.From >= d.All {
		d.From = 0
	}
	at := func(from int) string {
		v := url.Values{"from": {strconv.Itoa(from)}}
		if d.Kind != "" {
			v.Set("kind", d.Kind)
		}
		if d.Pool != "" {
			v.Set("pool", d.Pool)
		}
		return "?" + v.Encode()
	}
	if d.From > 0 {
		d.Newer = at(max(d.From-activityShown, 0))
	}
	if d.From+activityShown < d.All {
		d.Older = at(d.From + activityShown)
	}
	d.Events = events[d.From:min(d.From+activityShown, d.All)]
	d.Summary = strconv.Itoa(d.All) + " events"
	s.page(w, r, http.StatusOK, "activity", "runners", "Activity", d)
}

// spans are the days the usage page can show.
var spans = []int{7, 30, 90}

type usageData struct {
	fleet.Usage
	Err   string
	Spans []int
	Most  int // seconds of the busiest day
	Shown []fleet.Done
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	d := usageData{Spans: spans}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if !slices.Contains(spans, days) {
		days = 30
	}
	jobs, err := fleet.Jobs()
	if err != nil {
		d.Err = report.Plain(err.Error())
	}
	d.Usage = fleet.UsageOf(jobs, days, s.now())
	for _, day := range d.ByDay {
		d.Most = max(d.Most, day.Seconds)
	}
	d.Shown = d.Jobs[:min(len(d.Jobs), maxListed)]
	s.page(w, r, http.StatusOK, "usage", "runners", "Usage", d)
}

type healthData struct {
	Err    string
	Asked  bool
	Checks []doctor.Check
	Wrong  []doctor.Check
}

// healthPage shows what probaci runners doctor finds. Only when asked does it use a token.
func (s *Server) healthPage(w http.ResponseWriter, r *http.Request) {
	d := healthData{Asked: r.URL.Query().Get("ask") == "1"}
	setup, err := fleet.Load()
	if err != nil {
		d.Err = report.Plain(err.Error())
	} else if s.opts.Health != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		d.Checks = s.opts.Health(ctx, setup, d.Asked)
	}
	for _, c := range d.Checks {
		if c.Status != "ok" {
			d.Wrong = append(d.Wrong, c)
		}
	}
	s.page(w, r, http.StatusOK, "health", "runners", "Health", d)
}
