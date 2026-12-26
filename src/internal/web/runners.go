package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/report"
)

// The runner pages show what probaci runners up wrote down. They ask neither the
// container runtime nor, unless someone presses the button on Connections, the servers that jobs come from.

// manages reports whether the pools can be changed from here.
func (s *Server) manages() bool { return s.opts.ManageRunners && !s.opts.ReadOnly }

const eventsShown = 15

type poolRow struct {
	fleet.Pool
	Place   string
	Site    string // GitHub, GitLab, Gitea, Forgejo or Woodpecker
	Here    int
	Waiting int
	State   string
	Class   string
	Why     string
}

type runnersData struct {
	Err         string
	Unread      string // why what probaci runners up wrote down cannot be read
	Connections int
	Pools       []poolRow
	Up          bool // probaci runners up is running
	Quiet       bool
	Last        fleet.Status
	Busy        int
	Left        bool // it was killed and its runners may still be there
	Events      []fleet.Event
	Summary     string
}

// row says how a pool is doing.
func row(setup *fleet.Setup, last fleet.Status, up bool, p fleet.Pool) poolRow {
	c, _ := setup.Connection(p.On)
	r := poolRow{Pool: p, Place: c.Place(), Site: c.Site(), State: "ready", Class: "status-green"}
	if up {
		r.Waiting = last.Waiting[p.Name]
		for _, one := range last.Runners {
			if one.Pool == p.Name {
				r.Here++
			}
		}
	}
	obstacle, failure, unread := setup.Obstacle(p), last.Problems[p.Name], last.Unread[p.On]
	switch {
	case p.Paused:
		r.State, r.Class = "paused", "status-secondary"
	case obstacle != "":
		r.State, r.Class, r.Why = "cannot be served", "status-red", obstacle
	case !up || last.Only != "" && last.Only != p.Name:
		r.State, r.Class = "not served", "status-secondary"
	case last.Draining:
		r.State, r.Class = "draining", "status-yellow"
	case unread != "":
		r.State, r.Class, r.Why = c.Site()+" not asked", "status-red", unread
	case failure != "":
		r.State, r.Class, r.Why = "failing", "status-red", failure
	case r.Here > 0:
		r.State, r.Class = "working", "status-blue"
	}
	r.Why = report.Plain(r.Why)
	return r
}

func (s *Server) seeRunners() (*fleet.Setup, runnersData) {
	var d runnersData
	setup, err := fleet.Load()
	var unread error
	if d.Last, unread = fleet.Last(); unread == nil {
		d.Events, unread = fleet.Events(1000)
	}
	if unread != nil {
		d.Unread = report.Plain(unread.Error())
		if err == nil {
			err = unread
		}
	}
	if err != nil {
		d.Err = report.Plain(err.Error())
		if setup == nil {
			setup = &fleet.Setup{}
		}
	}
	d.Connections, d.Up, d.Quiet = len(setup.Connections), d.Last.Running(), d.Last.Quiet(s.now())
	d.Left = !d.Up && len(d.Last.Runners) > 0
	if !d.Up {
		d.Last.Runners = nil
	}
	for _, p := range setup.Pools {
		d.Pools = append(d.Pools, row(setup, d.Last, d.Up, p))
	}
	for _, r := range d.Last.Runners {
		if r.Stage == "busy" {
			d.Busy++
		}
	}
	slices.Reverse(d.Events) // the newest first
	d.Summary = "Not running"
	if d.Up {
		d.Summary = fmt.Sprintf("%d runners, %d busy", len(d.Last.Runners), d.Busy)
	}
	return setup, d
}

func (s *Server) runners(w http.ResponseWriter, r *http.Request) {
	_, d := s.seeRunners()
	d.Events = d.Events[:min(len(d.Events), eventsShown)]
	s.page(w, r, http.StatusOK, "runners", "runners", "Runners", d)
}

// runnersChanged says when a page about runners would look different.
func (s *Server) runnersChanged(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	look := func() string {
		_, d := s.seeRunners()
		d.Last.Time = "" // each look has another
		newest := fleet.Event{}
		if len(d.Events) > 0 {
			newest = d.Events[0]
		}
		images, _ := fleet.Images() // not VMPal: this looks every second
		work, _ := fleet.LastWork()
		return fmt.Sprintf("%+v %+v %v %+v %+v %v %v %s %d %+v", images, work, work.Running(), d.Pools, d.Last, d.Up, d.Quiet, d.Err, len(d.Events), newest)
	}
	before := look()
	fmt.Fprint(w, ": watching\n\n")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for quiet := time.Now(); rc.Flush() == nil; {
		select {
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		if !s.signedIn(r) {
			return
		}
		if now := look(); now != before {
			before, quiet = now, time.Now()
			fmt.Fprint(w, "event: changed\ndata: {}\n\n")
		} else if time.Since(quiet) > keepAlive {
			quiet = time.Now()
			fmt.Fprint(w, ": still here\n\n")
		}
	}
}

type poolData struct {
	poolRow
	Row     poolRow
	Runners []fleet.Seen
	Snippet string
	Summary string
	Err     string
}

func (s *Server) pool(w http.ResponseWriter, r *http.Request) {
	setup, d := s.seeRunners()
	p, ok := setup.Pool(r.PathValue("name"))
	if !ok {
		s.failLink(w, r, http.StatusNotFound, "No such pool", cmp.Or(d.Err, "There is no pool with this name."), "/runners", "Back to the runners")
		return
	}
	c, _ := setup.Connection(p.On)
	out := poolData{poolRow: row(setup, d.Last, d.Up, p), Snippet: fleet.Snippet(p, c), Err: d.Err}
	out.Row = out.poolRow
	for _, one := range d.Last.Runners {
		if one.Pool == p.Name {
			out.Runners = append(out.Runners, one)
		}
	}
	out.Summary = fmt.Sprintf("%s: %s, %d runners", p.Name, out.State, out.Here)
	s.page(w, r, http.StatusOK, "pool", "runners", "Pool "+p.Name, out)
}

type runnerData struct {
	Name    string
	Seen    *fleet.Seen
	Events  []fleet.Event
	Log     string
	Cut     bool
	Up      bool
	Summary string
	Err     string
}

func (s *Server) oneRunner(w http.ResponseWriter, r *http.Request) {
	d := runnerData{Name: r.PathValue("name")}
	_, all := s.seeRunners()
	d.Up, d.Err = all.Up, all.Unread
	for _, e := range all.Events {
		if e.Runner == d.Name {
			d.Events = append(d.Events, e)
		}
	}
	if i := slices.IndexFunc(all.Last.Runners, func(one fleet.Seen) bool { return one.Name == d.Name }); i >= 0 {
		d.Seen = &all.Last.Runners[i]
	}
	if fleet.IsRunner(d.Name) {
		// Without a runtime only the log of a runner that has ended is found.
		if text, err := fleet.Log(r.Context(), "", d.Name); err == nil {
			d.Cut = len(text) > maxShown
			d.Log = strings.ToValidUTF8(text[max(0, len(text)-maxShown):], "")
		}
	}
	if d.Seen == nil && d.Events == nil && d.Log == "" {
		if d.Err != "" {
			s.failLink(w, r, http.StatusInternalServerError, "The state of the runners cannot be read", d.Err, "/runners", "Back to the runners")
			return
		}
		s.failLink(w, r, http.StatusNotFound, "No such runner", "probaci knows no runner with this name.", "/runners", "Back to the runners")
		return
	}
	d.Summary = "ended"
	if d.Seen != nil {
		d.Summary = d.Seen.Stage
	}
	s.page(w, r, http.StatusOK, "runner", "runners", d.Name, d)
}

type connectionRow struct {
	fleet.Connection
	Pools   int
	Asked   bool
	Problem string
}

type connectionsData struct {
	Err  string
	Rows []connectionRow
}

// connections lists the places. Only when asked does it use their tokens.
func (s *Server) connections(w http.ResponseWriter, r *http.Request) {
	setup, d := s.seeRunners()
	out := connectionsData{Err: d.Err}
	for _, c := range setup.Connections {
		one := connectionRow{Connection: c, Asked: r.URL.Query().Get("ask") == "1"}
		if d.Up { // what an earlier "runners up" met may be repaired by now
			one.Problem = report.Plain(d.Last.Unread[c.Name])
		}
		for _, p := range setup.Pools {
			if p.On == c.Name {
				one.Pools++
			}
		}
		out.Rows = append(out.Rows, one)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var asking sync.WaitGroup
	for i := range out.Rows {
		if one := &out.Rows[i]; one.Asked {
			asking.Go(func() {
				g, err := fleet.On(one.Connection)
				if err == nil {
					err = g.Usable(ctx, one.Connection)
				}
				if one.Problem = ""; err != nil {
					one.Problem = report.Plain(err.Error())
				}
			})
		}
	}
	asking.Wait()
	s.page(w, r, http.StatusOK, "connections", "runners", "Connections", out)
}

type checkData struct {
	picker
	Err      string
	Report   *fleet.Report
	Problems int
}

func (s *Server) workflowCheck(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(r)
	if !ok {
		s.noProject(w, r)
		return
	}
	d := checkData{picker: p}
	setup, err := fleet.Load()
	if err == nil {
		d.Report, err = fleet.CheckWorkflows(p.Root, setup.PoolsOn("github", "gitea", "forgejo"))
	}
	switch {
	case errors.Is(err, fleet.ErrNoWorkflows):
		d.Report = &fleet.Report{}
	case err != nil:
		d.Err = report.Plain(err.Error())
	default:
		for _, f := range d.Report.Findings {
			if f.Problem {
				d.Problems++
			}
		}
	}
	s.page(w, r, http.StatusOK, "check", "runners", "Workflow check", d)
}

// fields refuses a form with anything in it that the page does not have, so that a
// setting added to pools later cannot be set from here by accident.
func (s *Server) fields(w http.ResponseWriter, r *http.Request, known ...string) (url.Values, bool) {
	for name, values := range r.PostForm {
		if name != csrfField && !slices.Contains(known, name) || len(values) != 1 {
			s.fail(w, r, http.StatusBadRequest, "Unknown field", "This form has something in it that the browser may not set.")
			return nil, false
		}
	}
	return r.PostForm, true
}

func number(form url.Values, name, what string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(form.Get(name)))
	if err != nil || n < 0 || n > 10000 {
		return 0, fmt.Errorf("%s has to be a whole number", what)
	}
	return n, nil
}

// changePool makes one change and goes back to the pool's page.
func (s *Server) changePool(w http.ResponseWriter, r *http.Request, change func(*fleet.Setup, string) error) {
	name := r.PathValue("name")
	if err := fleet.Update(r.Context(), func(setup *fleet.Setup) error { return change(setup, name) }); err != nil {
		s.failLink(w, r, http.StatusBadRequest, "Nothing was changed", err.Error(), "/runners", "Back to the runners")
		return
	}
	http.Redirect(w, r, "/runners/pools/"+url.PathEscape(name), http.StatusSeeOther)
}

func (s *Server) pausePool(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.fields(w, r); ok {
		s.changePool(w, r, func(setup *fleet.Setup, name string) error { return setup.Pause(name, true) })
	}
}

func (s *Server) resumePool(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.fields(w, r); ok {
		s.changePool(w, r, func(setup *fleet.Setup, name string) error { return setup.Pause(name, false) })
	}
}

func (s *Server) scalePool(w http.ResponseWriter, r *http.Request) {
	form, ok := s.fields(w, r, "min", "max", "was_min", "was_max")
	if !ok {
		return
	}
	s.changePool(w, r, func(setup *fleet.Setup, name string) error {
		least, err := number(form, "min", "the least number of runners")
		if err != nil {
			return err
		}
		most, err := number(form, "max", "the most runners")
		if err != nil {
			return err
		}
		if p, ok := setup.Pool(name); ok && (form.Get("was_min") != strconv.Itoa(p.Min) || form.Get("was_max") != strconv.Itoa(p.Max)) {
			return fmt.Errorf("the size of %s changed to %d to %d after this page was opened; open the pool again", name, p.Min, p.Max)
		}
		return setup.ScaleWithin(name, least, most)
	})
}

// endRunner asks probaci runners up to end one of its runners.
func (s *Server) endRunner(w http.ResponseWriter, r *http.Request, now bool) {
	if _, ok := s.fields(w, r); !ok {
		return
	}
	name := r.PathValue("name")
	last, err := fleet.Last()
	switch {
	case err != nil:
	case !last.Running():
		err = errors.New("probaci runners up is not running; in a terminal, probaci runners clean removes what it left")
	case !slices.ContainsFunc(last.Runners, func(one fleet.Seen) bool { return one.Name == name }):
		err = errors.New("this runner has ended already, or is not one of probaci's")
	default:
		err = fleet.AskEnd(name, now)
	}
	if err != nil {
		s.failLink(w, r, http.StatusBadRequest, "Nothing was changed", err.Error(), "/runners", "Back to the runners")
		return
	}
	http.Redirect(w, r, "/runners/"+url.PathEscape(name), http.StatusSeeOther)
}

func (s *Server) drainRunner(w http.ResponseWriter, r *http.Request) { s.endRunner(w, r, false) }

func (s *Server) removeRunner(w http.ResponseWriter, r *http.Request) { s.endRunner(w, r, true) }

type newPoolData struct {
	Err         string
	Connections []fleet.Connection
	Images      []fleet.VMImage // with the runner of a platform that is connected
	Form        map[string]string
}

func (s *Server) newPool(w http.ResponseWriter, r *http.Request) {
	s.poolForm(w, r, http.StatusOK, "", map[string]string{"min": "0", "max": "1", "cpus": "2", "memory": "4", "minutes": "60", "backend": "container"})
}

func (s *Server) poolForm(w http.ResponseWriter, r *http.Request, status int, problem string, form map[string]string) {
	setup, d := s.seeRunners()
	images, err := usableImages(setup.Connections)
	if err != nil && problem == "" {
		problem = err.Error()
	}
	s.page(w, r, status, "new-pool", "runners", "New pool", newPoolData{Err: cmp.Or(report.Plain(problem), d.Err), Connections: setup.Connections, Images: images, Form: form})
}

// usableImages are those that a pool on one of the connections can be given from here.
func usableImages(on []fleet.Connection) ([]fleet.VMImage, error) {
	all, err := fleet.Images()
	return slices.DeleteFunc(all, func(i fleet.VMImage) bool {
		return !slices.ContainsFunc(on, func(c fleet.Connection) bool { return i.Has(c.Platform) })
	}), err
}

func (s *Server) addPool(w http.ResponseWriter, r *http.Request) {
	form, ok := s.fields(w, r, "name", "on", "labels", "min", "max", "cpus", "memory", "minutes", "backend", "vm")
	if !ok {
		return
	}
	p := fleet.Pool{Name: strings.TrimSpace(form.Get("name")), On: form.Get("on"), Backend: form.Get("backend")}
	p.Labels = strings.FieldsFunc(form.Get("labels"), func(c rune) bool { return c == ',' || c == ' ' })
	var err error
	for _, n := range []struct {
		field, what string
		to          func(int)
	}{
		{"min", "the least number of runners", func(n int) { p.Min = n }},
		{"max", "the most runners", func(n int) { p.Max = n }},
		{"cpus", "the number of processors", func(n int) { p.CPUs = n }},
		{"memory", "the memory", func(n int) { p.Memory = strconv.Itoa(n) + "g" }},
		{"minutes", "the time limit", func(n int) { p.Timeout = strconv.Itoa(n) + "m" }},
	} {
		got, bad := number(form, n.field, n.what)
		if n.to(got); err == nil {
			err = bad
		}
	}
	if vm := form.Get("vm"); p.Backend == "vm" && vm != "" {
		setup, unread := fleet.Load()
		if unread == nil {
			c, _ := setup.Connection(p.On)
			var images []fleet.VMImage
			images, unread = usableImages([]fleet.Connection{c})
			if !slices.ContainsFunc(images, func(i fleet.VMImage) bool { return i.Name == vm }) && unread == nil {
				unread = errors.New("choose one of the images that has the runner of " + c.Site()) // another VM only from the terminal
			}
		}
		err = cmp.Or(err, unread)
		p.VM = vm
	}
	if p.Backend != "vm" && p.Backend != "container" { // the host only from the terminal
		err = errors.New("choose a container or a VM")
	}
	if err == nil {
		err = fleet.Update(r.Context(), func(setup *fleet.Setup) error {
			if err := setup.AddPool(p); err != nil {
				return err
			}
			if why := setup.Obstacle(p); why != "" {
				return fmt.Errorf("%s cannot be served: %s", p.Name, why)
			}
			return nil
		})
	}
	if err != nil {
		s.poolForm(w, r, http.StatusBadRequest, err.Error(), formBack(form))
		return
	}
	http.Redirect(w, r, "/runners/pools/"+url.PathEscape(p.Name), http.StatusSeeOther)
}
