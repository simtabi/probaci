package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/notices"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/store"
)

const (
	maxListed = 100
	maxAtOnce = 16      // projects of one run
	maxShown  = 1 << 20 // the end of a log a page shows
	keepAlive = 15 * time.Second
)

var tiers = []string{"pre-commit", "pre-push", "full"}

// picker is the project a page is about, of those the server was started with.
type picker struct {
	Projects []string
	Index    int
	Root     string
}

// project reads the project number from a form or an address. A path is never
// taken from the browser.
func (s *Server) project(r *http.Request) (picker, bool) {
	p := picker{Projects: s.opts.Projects}
	if v := r.FormValue("project"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n >= len(p.Projects) {
			return p, false
		}
		p.Index = n
	}
	p.Root = p.Projects[p.Index]
	return p, true
}

func (s *Server) noProject(w http.ResponseWriter, r *http.Request) {
	s.fail(w, r, http.StatusNotFound, "No such project", "This server was not started with that project.")
}

type overviewData struct {
	picker
	Config string
	Err    string
	Jobs   []config.Job
	Tiers  []string
	Last   *report.Record
	Recent []listed
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(r)
	if !ok {
		s.noProject(w, r)
		return
	}
	d := overviewData{picker: p, Config: filepath.Join(p.Root, config.FileName), Tiers: tiers}
	if cfg, _, err := app.Load(p.Root); err != nil {
		d.Err = report.Plain(err.Error())
	} else {
		d.Jobs = cfg.Jobs
	}
	if last, err := app.LastRecord(p.Root, ""); err == nil {
		d.Last = last
	}
	d.Recent = s.list([]string{p.Root}, 5)
	s.page(w, r, http.StatusOK, "overview", "overview", "Project", d)
}

// start begins a run of what the form names: a project by number, a tier, jobs
// that are in its config, and two switches.
func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(r)
	if !ok {
		s.noProject(w, r)
		return
	}
	cfg, _, err := app.Load(p.Root)
	if err != nil {
		s.fail(w, r, http.StatusUnprocessableEntity, "The configuration cannot be used", err.Error())
		return
	}
	in := app.RunInput{Path: p.Root, Tier: r.PostFormValue("tier"), OnlyFailed: r.PostFormValue("only_failed") != "", TIA: r.PostFormValue("tia") != "", Committed: r.PostFormValue("committed") != ""}
	if !slices.Contains(tiers, in.Tier) {
		s.fail(w, r, http.StatusBadRequest, "No such tier", "Choose pre-commit, pre-push or full.")
		return
	}
	if r.PostFormValue("every") != "" {
		s.startEvery(w, r, in)
		return
	}
	for _, name := range r.PostForm["job"] {
		if !slices.ContainsFunc(cfg.Jobs, func(j config.Job) bool { return j.Name == name }) {
			// Leaving it out could turn a partial run into a whole one.
			s.fail(w, r, http.StatusBadRequest, "No such job", "The configuration has changed. Reload the page and choose again.")
			return
		}
		in.Jobs = append(in.Jobs, name)
	}
	if err := s.live.start(s.ctx, p.Root, in); errors.Is(err, errBusy) {
		s.busy(w, r)
		return
	}
	http.Redirect(w, r, "/runs/current", http.StatusSeeOther)
}

// startEvery begins a run of all the projects. Jobs are one project's, so choosing
// some of them does not go with it.
func (s *Server) startEvery(w http.ResponseWriter, r *http.Request, in app.RunInput) {
	n, err := strconv.Atoi(cmp.Or(r.PostFormValue("parallel"), "1"))
	if err != nil || n < 1 || n > maxAtOnce {
		s.fail(w, r, http.StatusBadRequest, "No such number", fmt.Sprintf("From 1 to %d projects can run at once.", maxAtOnce))
		return
	}
	if len(r.PostForm["job"]) > 0 {
		s.fail(w, r, http.StatusBadRequest, "Choose jobs or every project", "The jobs are those of one project. Untick them, or run that project alone.")
		return
	}
	in.Path = ""
	if err := s.live.startAll(s.ctx, s.opts.Projects, in, n); errors.Is(err, errBusy) {
		s.busy(w, r)
		return
	}
	http.Redirect(w, r, "/runs/current", http.StatusSeeOther)
}

func (s *Server) busy(w http.ResponseWriter, r *http.Request) {
	s.failLink(w, r, http.StatusConflict, "A run is in progress", "One run goes at a time. Wait for it, or cancel it.", "/runs/current", "Open the run")
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !s.live.stop(r.PostFormValue("run")) {
		s.failLink(w, r, http.StatusConflict, "That run is over", "Another one has started since this page was opened. Nothing was cancelled.", "/runs/current", "Open the newest run")
		return
	}
	http.Redirect(w, r, "/runs/current", http.StatusSeeOther)
}

func (s *Server) stopServer(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, "error", "", "Stopped", failure{Status: http.StatusOK, Heading: "probaci serve has stopped", Text: "You can close this tab. Run probaci serve to open the pages again."})
	s.cancel()
}

// current shows the run in progress, and leads to its record once it is written.
func (s *Server) current(w http.ResponseWriter, r *http.Request) {
	run, _, ok := s.live.get(0)
	switch {
	case !ok:
		s.fail(w, r, http.StatusNotFound, "No run", "Nothing was started from here yet.")
	case !run.Running() && run.RunID != "":
		http.Redirect(w, r, "/runs/"+run.RunID, http.StatusSeeOther)
	default:
		title := "Run in progress"
		if !run.Running() {
			title = "Run over"
		}
		s.page(w, r, http.StatusOK, "current", "runs", title, run)
	}
}

// events streams the run in progress: its jobs, its output after the line the
// browser has, and the end.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	after, _ := strconv.Atoi(cmp.Or(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after")))
	run, changed, ok := s.live.get(after)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	send := func(event string, id int, data any) {
		b, _ := json.Marshal(data) // plain structs: cannot fail
		if id > 0 {
			fmt.Fprintf(w, "id: %d\n", id)
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	}
	started := run.Started
	sent := map[string]liveJob{}
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		for i, j := range run.Jobs {
			if sent[j.Job] != j {
				sent[j.Job] = j
				send("job", 0, map[string]any{"index": i, "job": j.Job, "status": j.Status, "reason": j.Reason, "ms": j.Elapsed(), "class": statusClass(j.Status)})
			}
		}
		for _, l := range run.Lines {
			send("line", l.Seq, l)
			after = l.Seq
		}
		if !run.Running() || !run.Started.Equal(started) {
			send("done", 0, map[string]any{})
			_ = rc.Flush()
			return
		}
		if rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-tick.C:
			fmt.Fprint(w, ": still here\n\n")
		}
		if !s.signedIn(r) {
			return
		}
		run, changed, _ = s.live.get(after)
	}
}

// listed is a run as the lists show it. One that goes on has a stand-in record.
type listed struct {
	Project string
	Record  *report.Record
	Failed  int
	Live    bool
	Link    string // "" for a run that another program started and has not finished
}

// list reads the newest records of the projects.
func (s *Server) list(roots []string, limit int) []listed {
	type ref struct{ root, id string }
	var refs []ref
	for _, root := range roots {
		for _, id := range store.New(root).Runs() {
			refs = append(refs, ref{root, id})
		}
	}
	slices.SortFunc(refs, func(a, b ref) int { return strings.Compare(b.id, a.id) }) // IDs begin with the time
	var out []listed
	for _, f := range refs {
		if len(out) == limit {
			break
		}
		rec, err := app.LastRecord(f.root, f.id)
		if err != nil {
			if store.New(f.root).Live(f.id) { // else it ended before it had a record
				out = append(out, s.goingOn(f.root, f.id))
			}
			continue
		}
		one := listed{Project: f.root, Record: rec, Link: "/runs/" + f.id}
		one.Record.ID = f.id // the folder's name, whatever the file says
		for _, j := range rec.Jobs {
			if statusClass(j.Status) == "status-red" {
				one.Failed++
			}
		}
		out = append(out, one)
	}
	return out
}

// goingOn is the row of a run that has no record yet.
func (s *Server) goingOn(root, id string) listed {
	one := listed{Project: root, Live: true, Record: &report.Record{ID: id, Status: "running"}}
	if at, err := time.Parse("20060102T150405Z", strings.SplitN(id, "-", 2)[0]); err == nil {
		one.Record.Started = at.Format(time.RFC3339)
		one.Record.DurationMS = time.Since(at).Milliseconds()
	}
	if run, _, ok := s.live.get(0); ok && run.Running() && (run.RunID == id || slices.ContainsFunc(run.Each, func(p liveProject) bool { return p.RunID == id })) {
		one.Link, one.Record.Tier = "/runs/current", run.Input.Tier
	}
	return one
}

type runsData struct {
	All, Shown     []listed
	Passed, Failed int
	Most           int
}

func (s *Server) runs(w http.ResponseWriter, r *http.Request) {
	d := runsData{All: s.list(s.opts.Projects, maxListed), Most: maxListed}
	for _, one := range d.All {
		class, shown := statusClass(one.Record.Status), true
		switch {
		case one.Live:
		case class == "status-red":
			d.Failed++
		case class != "status-secondary":
			d.Passed++
		}
		switch r.URL.Query().Get("tab") {
		case "failed":
			shown = class == "status-red"
		case "passed":
			shown = !one.Live && class != "status-red" && class != "status-secondary"
		}
		if shown {
			d.Shown = append(d.Shown, one)
		}
	}
	s.page(w, r, http.StatusOK, "runs", "runs", "Runs", d)
}

// find looks a run up in the projects' stores. The ID has to be one a store lists,
// so it cannot name a path.
func (s *Server) find(w http.ResponseWriter, r *http.Request) (string, *report.Record, bool) {
	id := r.PathValue("id")
	for _, root := range s.opts.Projects {
		if slices.Contains(store.New(root).Runs(), id) {
			if rec, err := app.LastRecord(root, id); err == nil {
				rec.ID = id
				return root, rec, true
			}
		}
	}
	s.fail(w, r, http.StatusNotFound, "No such run", "There is no record of this run. `probaci clean` removes old ones.")
	return "", nil, false
}

type runData struct {
	Project string
	*report.Record
	Verified error
	Wrong    []report.JobResult // the jobs that have something to read
}

func (s *Server) run(w http.ResponseWriter, r *http.Request) {
	if root, rec, ok := s.find(w, r); ok {
		d := runData{Project: root, Record: rec, Verified: report.Verify(*rec)}
		for _, j := range rec.Jobs {
			if statusClass(j.Status) == "status-red" || len(j.Failures) > 0 || len(j.Warnings) > 0 {
				d.Wrong = append(d.Wrong, j)
			}
		}
		s.page(w, r, http.StatusOK, "run", "runs", "Run "+rec.ID, d)
	}
}

func (s *Server) record(w http.ResponseWriter, r *http.Request) {
	root, rec, ok := s.find(w, r)
	if !ok {
		return
	}
	b, err := os.ReadFile(filepath.Join(store.New(root).RunDir(rec.ID), "record.json"))
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "No such run", "The record is gone.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="probaci-record.json"`)
	_, _ = w.Write(b)
}

type logData struct {
	RunID, Job, Text string
	Cut              bool
}

func (s *Server) jobLog(w http.ResponseWriter, r *http.Request) {
	root, rec, ok := s.find(w, r)
	if !ok {
		return
	}
	name := r.URL.Query().Get("job")
	i := slices.IndexFunc(rec.Jobs, func(j report.JobResult) bool { return j.Name == name })
	if i < 0 {
		s.fail(w, r, http.StatusNotFound, "No such job", "The run has no job of that name.")
		return
	}
	b, cut, err := readLog(store.New(root).RunDir(rec.ID), rec.Jobs[i].LogPath)
	if err != nil {
		s.failLink(w, r, http.StatusNotFound, "No log", "This job left no log, or `probaci clean` removed it.", "/runs/"+rec.ID, "Back to the run")
		return
	}
	s.page(w, r, http.StatusOK, "log", "runs", "Log of "+report.Plain(name), logData{rec.ID, name, report.Plain(string(b)), cut})
}

// readLog returns the end of a job's log. The path comes from a record, which a
// repository could ship with any path in it, so only a file inside the run's own
// folder is opened, and a link out of it is not followed.
func readLog(runDir, path string) ([]byte, bool, error) {
	rel, err := filepath.Rel(runDir, path)
	if err != nil {
		return nil, false, err
	}
	root, err := os.OpenRoot(runDir)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = root.Close() }()
	if fi, err := root.Lstat(rel); err != nil || !fi.Mode().IsRegular() {
		return nil, false, cmp.Or(err, fs.ErrInvalid)
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	cut := fi.Size() > maxShown
	if cut {
		if _, err := f.Seek(-maxShown, io.SeekEnd); err != nil {
			return nil, false, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxShown))
	return b, cut, err
}

type configData struct {
	picker
	Shown   *app.ShownConfig
	Err     string
	Address string // of this server, without the sign-in token
	Runs    string // where the project's runs are kept
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(r)
	if !ok {
		s.noProject(w, r)
		return
	}
	d := configData{picker: p, Address: "http://" + reachable(s.ln.Addr()), Runs: store.New(p.Root).RunsDir()}
	shown, err := app.ShowConfig(p.Root)
	if err != nil {
		d.Err = report.Plain(err.Error())
	}
	d.Shown = shown
	s.page(w, r, http.StatusOK, "config", "config", "Configuration", d)
}

type environmentData struct {
	picker
	doctor.Report
	Wrong []doctor.Check
}

func (s *Server) environment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(r)
	if !ok {
		s.noProject(w, r)
		return
	}
	d := environmentData{picker: p, Report: app.Doctor(app.DoctorInput{Path: p.Root})}
	for _, c := range d.Checks {
		if statusClass(c.Status) != "status-green" {
			d.Wrong = append(d.Wrong, c)
		}
	}
	s.page(w, r, http.StatusOK, "environment", "environment", "Environment", d)
}

type license struct{ Name, Text string }

func (s *Server) licenses(w http.ResponseWriter, r *http.Request) {
	var out []license
	for name, a := range s.assets {
		if file, ok := strings.CutPrefix(name, "vendor/LICENSES/"); ok {
			out = append(out, license{strings.TrimSuffix(file, ".txt"), string(a.body)})
		}
	}
	out = append(out, license{"Go modules and standard library", notices.Text})
	slices.SortFunc(out, func(a, b license) int { return strings.Compare(a.Name, b.Name) })
	s.page(w, r, http.StatusOK, "licenses", "", "Third-party licences", out)
}
