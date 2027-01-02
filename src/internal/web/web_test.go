package web

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/store"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const conf = `version: 1
runner: {isolation: host}
guardrails: {base_branch: main}
jobs:
  - {name: good, kind: custom, tiers: [pre-push], run: "echo hello from good"}
  - {name: bad, kind: custom, tiers: [pre-push], run: "echo '<b>broken</b>'; exit 1"}
`

const slowConf = `version: 1
runner: {isolation: host}
guardrails: {base_branch: main}
jobs:
  - {name: slow, kind: custom, tiers: [pre-push], run: "echo began; sleep 90"}
`

func project(t *testing.T, conf string) string {
	t.Helper()
	return testutil.Repo(t, map[string]string{".probaci.yml": conf})
}

func newServer(t *testing.T, readOnly bool, projects ...string) *Server {
	t.Helper()
	testutil.RequireListen(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ln, Options{Projects: projects, ReadOnly: readOnly})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); ln.Close() })
	return s
}

func (s *Server) send(r *http.Request) *httptest.ResponseRecorder {
	if r.Host == "example.com" { // httptest's own
		r.Host = s.ln.Addr().String()
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

// browser is a signed-in browser.
type browser struct {
	t      *testing.T
	s      *Server
	cookie *http.Cookie
	csrf   string
}

func signIn(t *testing.T, s *Server) *browser {
	t.Helper()
	w := s.send(httptest.NewRequest("GET", "/?token="+s.gate.token, nil))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || len(w.Result().Cookies()) != 1 {
		t.Fatalf("sign-in: %d to %q", w.Code, w.Header().Get("Location"))
	}
	b := &browser{t: t, s: s, cookie: w.Result().Cookies()[0]}
	csrf, ok := s.gate.check(b.cookie.Value, s.now())
	if !ok {
		t.Fatal("the cookie is not a session")
	}
	b.csrf = csrf
	return b
}

func (b *browser) get(path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.AddCookie(b.cookie)
	return b.s.send(r)
}

func (b *browser) form(path string, form url.Values) *http.Request {
	if form == nil {
		form = url.Values{}
	}
	if !form.Has(csrfField) {
		form.Set(csrfField, b.csrf)
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://"+b.s.ln.Addr().String())
	r.AddCookie(b.cookie)
	return r
}

func (b *browser) post(path string, form url.Values) *httptest.ResponseRecorder {
	return b.s.send(b.form(path, form))
}

// run starts a run, waits for it and returns its ID.
func (b *browser) run(form url.Values) string {
	b.t.Helper()
	if !form.Has("tier") {
		form.Set("tier", "pre-push")
	}
	if w := b.post("/runs", form); w.Code != http.StatusSeeOther {
		b.t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	b.s.live.wg.Wait()
	to := b.get("/runs/current").Header().Get("Location")
	id := strings.TrimPrefix(to, "/runs/")
	if !store.ValidRunID(id) {
		b.t.Fatalf("the finished run leads to %q", to)
	}
	return id
}

// cancelRun presses the button on the page of the run in progress.
func (b *browser) cancelRun(t *testing.T) {
	t.Helper()
	if w := b.post("/runs/current/cancel", url.Values{"run": {b.runOf(b.get("/runs/current").Body.String())}}); w.Code != 303 {
		t.Fatalf("cancel: %d", w.Code)
	}
}

// runOf is the run that the button on a page is about.
func (b *browser) runOf(page string) string {
	_, id, _ := strings.Cut(page, `name="run" value="`)
	id, _, _ = strings.Cut(id, `"`)
	return id
}

func (s *Server) record0(t *testing.T, id string) *report.Record {
	t.Helper()
	var rec report.Record
	if err := store.ReadJSON(filepath.Join(store.New(s.opts.Projects[0]).RunDir(id), "record.json"), &rec); err != nil {
		t.Fatal(err)
	}
	return &rec
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestEveryPageRendersWithTheFaviconAndTheHeaders(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, conf), t.TempDir())
	b := signIn(t, s)
	id := b.run(url.Values{})
	pages := map[string]int{
		"/": 200, "/project": 200, "/project?project=1": 200, "/runs": 200, "/runners/activity": 200, "/runners/usage": 200, "/runners/health": 200, "/runs/" + id: 200, "/runs/" + id + "/log?job=good": 200,
		"/config": 200, "/config?project=1": 200, "/environment": 200, "/licenses": 200, "/nothing": 404, "/project?project=9": 404, "/runs/x": 404,
	}
	icon := `<link rel="icon" type="image/svg+xml" href="/assets/` + s.assets["favicon.svg"].hash + `/favicon.svg">`
	external := regexp.MustCompile(`(?:src|href|action)="(?:https?:)?//([^"/]+)`)
	for path, code := range pages {
		w := b.get(path)
		body := w.Body.String()
		if w.Code != code || !strings.Contains(body, icon) || !strings.Contains(body, "</html>") {
			t.Errorf("%s: %d, want %d with the icon and a whole page", path, w.Code, code)
		}
		if strings.Contains(body, "style=") || strings.Contains(body, "<style") || strings.Contains(body, "onclick") {
			t.Errorf("%s has inline code, which the content policy blocks", path)
		}
		for _, m := range external.FindAllStringSubmatch(body, -1) {
			if m[1] != "github.com" {
				t.Errorf("%s points at %s", path, m[1])
			}
		}
		for k, v := range map[string]string{"Content-Security-Policy": contentPolicy, "X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff", "Cache-Control": "no-store"} {
			if w.Header().Get(k) != v {
				t.Errorf("%s: %s is %q", path, k, w.Header().Get(k))
			}
		}
	}
	asset := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	found := asset.FindAllStringSubmatch(b.get("/").Body.String(), -1)
	if len(found) < 6 {
		t.Fatalf("the overview names %d files", len(found))
	}
	for _, m := range found {
		if w := s.send(httptest.NewRequest("GET", m[1], nil)); w.Code != 200 || w.Body.Len() == 0 {
			t.Errorf("%s: %d", m[1], w.Code)
		}
	}
	for _, p := range []string{"/favicon.ico", "/assets/" + s.assets["favicon.svg"].hash + "/favicon.svg"} {
		if w := s.send(httptest.NewRequest("GET", p, nil)); w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(w.Body.String(), "<rect") {
			t.Errorf("%s: %d %s", p, w.Code, w.Header().Get("Content-Type"))
		}
	}
	if w := s.send(httptest.NewRequest("GET", "/assets/000000000000/app.js", nil)); w.Code != 404 {
		t.Errorf("an old address of a file: %d", w.Code)
	}
}

func TestSignInWorksOnceAndEnds(t *testing.T) {
	s := newServer(t, false, t.TempDir())
	for _, path := range []string{"/", "/runs", "/config", "/runs/current/events", "/?token=wrong"} {
		if w := s.send(httptest.NewRequest("GET", path, nil)); w.Code != 401 || strings.Contains(w.Body.String(), s.opts.Projects[0]) {
			t.Errorf("%s without a session: %d", path, w.Code)
		}
	}
	link := s.URL()
	if !strings.HasPrefix(link, "http://127.0.0.1:") {
		t.Fatalf("the link is %q", link)
	}
	_, query, _ := strings.Cut(link, "?")
	b := signIn(t, s)
	if !b.cookie.HttpOnly || b.cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie %+v", b.cookie)
	}
	if w := s.send(httptest.NewRequest("GET", "/?"+query, nil)); w.Code != 401 {
		t.Errorf("the link worked twice: %d", w.Code)
	}
	if w := s.send(httptest.NewRequest("GET", "/?token=", nil)); w.Code != 401 {
		t.Errorf("an empty token: %d", w.Code)
	}
	if w := b.get("/"); w.Code != 200 {
		t.Errorf("signed in: %d", w.Code)
	}
	s.now = func() time.Time { return time.Now().Add(sessionLife + time.Minute) }
	if w := b.get("/"); w.Code != 401 {
		t.Errorf("after the session ended: %d", w.Code)
	}
}

func TestUnknownHostIsRefused(t *testing.T) {
	s := newServer(t, false, t.TempDir())
	b := signIn(t, s)
	_, port, _ := net.SplitHostPort(s.ln.Addr().String())
	for host, want := range map[string]int{"localhost:" + port: 200, "LOCALHOST:" + port: 200, "evil.test:" + port: 421, "127.0.0.1": 421, "127.0.0.1:1": 421} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		r.AddCookie(b.cookie)
		if w := s.send(r); w.Code != want {
			t.Errorf("host %s: %d, want %d", host, w.Code, want)
		}
	}
}

func TestChangesNeedOurOwnPageAndItsToken(t *testing.T) {
	s := newServer(t, false, t.TempDir())
	b := signIn(t, s)
	for name, c := range map[string]struct {
		edit func(*http.Request)
		csrf string
	}{
		"another site":           {func(r *http.Request) { r.Header.Set("Origin", "http://evil.test") }, b.csrf},
		"another port":           {func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") }, b.csrf},
		"no origin":              {func(r *http.Request) { r.Header.Del("Origin") }, b.csrf},
		"cross-site, no origin":  {func(r *http.Request) { r.Header.Del("Origin"); r.Header.Set("Sec-Fetch-Site", "cross-site") }, b.csrf},
		"an empty form token":    {func(*http.Request) {}, ""},
		"a different form token": {func(*http.Request) {}, randomToken()},
	} {
		for _, path := range []string{"/runs", "/runs/current/cancel", "/server/stop"} {
			r := b.form(path, url.Values{csrfField: {c.csrf}, "tier": {"pre-push"}})
			c.edit(r)
			if w := s.send(r); w.Code != 403 {
				t.Errorf("%s, %s: %d", name, path, w.Code)
			}
		}
	}
	if s.ctx.Err() != nil {
		t.Error("a refused request stopped the server")
	}
	r := b.form("/runs/current/cancel", nil)
	r.Header.Del("Origin")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if w := s.send(r); w.Code != 303 {
		t.Errorf("a browser that sends no Origin: %d", w.Code)
	}
	big := b.form("/runs", url.Values{"tier": {strings.Repeat("x", maxBody+1)}})
	if w := s.send(big); w.Code != 403 {
		t.Errorf("a huge form: %d", w.Code)
	}
}

func TestARunStartedHereIsARunLikeAnyOther(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, conf))
	b := signIn(t, s)
	id := b.run(url.Values{})
	rec := s.record0(t, id)
	if rec.Status == "pass" || rec.Selection.Partial || len(rec.Jobs) < 2 {
		t.Errorf("record %+v", rec)
	}
	page := b.get("/runs/" + id).Body.String()
	if !strings.Contains(page, "status-red") || !strings.Contains(page, "good") || strings.Contains(page, "<b>broken</b>") {
		t.Error("the run's page lacks a job, or shows output as HTML")
	}
	log := b.get("/runs/" + id + "/log?job=bad").Body.String()
	if !strings.Contains(log, "&lt;b&gt;broken&lt;/b&gt;") {
		t.Error("the log's page lacks the output")
	}
	raw := b.get("/runs/" + id + "/record.json")
	if !json.Valid(raw.Body.Bytes()) || !strings.HasPrefix(raw.Header().Get("Content-Disposition"), "attachment") {
		t.Error("the record is not a JSON download")
	}
	// Some of the jobs is never the whole tier, whatever they are.
	if part := s.record0(t, b.run(url.Values{"job": {"good"}})); part.Status != "pass" || !part.Selection.Partial {
		t.Errorf("one job: %s, partial %v", part.Status, part.Selection.Partial)
	}
	for _, page := range []string{"/project", "/runs"} {
		if n := strings.Count(b.get(page).Body.String(), `<td><a href="/runs/`); n != 2 {
			t.Errorf("%s lists %d runs", page, n)
		}
	}
}

func TestTheFormCannotNameAnythingElse(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, conf))
	b := signIn(t, s)
	for name, form := range map[string]url.Values{
		"a job that is not there": {"tier": {"pre-push"}, "job": {"good", "rm -rf"}},
		"a tier":                  {"tier": {"nightly"}},
		"no tier":                 {},
		"a project path":          {"tier": {"pre-push"}, "project": {"/etc"}},
		"a project number":        {"tier": {"pre-push"}, "project": {"1"}},
		"a negative number":       {"tier": {"pre-push"}, "project": {"-1"}},
	} {
		if w := b.post("/runs", form); w.Code < 400 || w.Code > 499 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if _, _, ok := s.live.get(0); ok {
		t.Error("something ran")
	}
	// Fields the form does not have are not read.
	marker := filepath.Join(t.TempDir(), "ran")
	b.run(url.Values{"job": {"good"}, "run": {"touch " + marker}, "command": {"touch " + marker}, "path": {"/"}})
	if _, err := os.Stat(marker); err == nil {
		t.Error("a command from the browser ran")
	}
}

func TestOneRunAtATimeAndCancel(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, slowConf))
	b := signIn(t, s)
	if w := b.get("/runs/current"); w.Code != 404 {
		t.Errorf("before any run: %d", w.Code)
	}
	if w := b.post("/runs", url.Values{"tier": {"pre-push"}}); w.Code != 303 || w.Header().Get("Location") != "/runs/current" {
		t.Fatalf("start: %d", w.Code)
	}
	waitFor(t, "output", func() bool { r, _, _ := s.live.get(0); return strings.Contains(fmt.Sprint(r.Lines), "began") })
	if w := b.post("/runs", url.Values{"tier": {"pre-push"}}); w.Code != 409 || !strings.Contains(w.Body.String(), `href="/runs/current"`) {
		t.Errorf("a second run: %d", w.Code)
	}
	for _, path := range []string{"/project", "/runs"} {
		if list := b.get(path).Body.String(); !strings.Contains(list, `<td><a href="/runs/current">`) || !strings.Contains(list, ">running</span>") {
			t.Errorf("%s does not list the run in progress", path)
		}
	}
	page := b.get("/runs/current").Body.String()
	if !regexp.MustCompile(`data-role="time">[0-9.]+m?s<`).MatchString(page) {
		t.Error("the running job has no time")
	}
	if !strings.Contains(page, "data-events=") || !strings.Contains(page, "began") || !strings.Contains(page, "Cancel run") {
		t.Error("the page of the run in progress lacks its output or its button")
	}
	began := time.Now()
	b.cancelRun(t)
	s.live.wg.Wait()
	if time.Since(began) > 45*time.Second {
		t.Error("cancelling waited for the job")
	}
	id := strings.TrimPrefix(b.get("/runs/current").Header().Get("Location"), "/runs/")
	if rec := s.record0(t, id); rec.ExitName != "cancelled" {
		t.Errorf("the record says %s", rec.ExitName)
	}
}

func TestReadOnlyHasNoRouteThatChangesAnything(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, true, project(t, conf))
	b := signIn(t, s)
	for _, path := range []string{"/runs", "/runs/current/cancel", "/server/stop"} {
		if w := b.post(path, url.Values{"tier": {"pre-push"}}); w.Code != 405 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if s.ctx.Err() != nil {
		t.Error("the server was stopped")
	}
	if page := b.get("/project").Body.String(); strings.Contains(page, `method="post"`) || !strings.Contains(page, "Read-only") {
		t.Error("the page offers a change")
	}
}

func TestStopEndsTheServerAndItsRun(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, slowConf))
	b := signIn(t, s)
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background()) }()
	b.post("/runs", url.Values{"tier": {"pre-push"}})
	waitFor(t, "output", func() bool { r, _, _ := s.live.get(0); return strings.Contains(fmt.Sprint(r.Lines), "began") })
	if w := b.post("/server/stop", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "has stopped") {
		t.Errorf("stop: %d", w.Code)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("still serving")
	}
	if r, _, _ := s.live.get(0); r.Running() {
		t.Error("the run goes on without its server")
	}
}

type sse struct{ event, id, data string }

func readEvents(t *testing.T, r io.Reader) []sse {
	t.Helper()
	var out []sse
	var one sse
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), ": ")
		switch k {
		case "event":
			one.event = v
		case "id":
			one.id = v
		case "data":
			one.data = v
		case "":
			if one.event != "" {
				out = append(out, one)
			}
			one = sse{}
		}
	}
	return out
}

// The stream has to outlive the time a browser may take to send a request.
func TestEventsFollowTheRunToItsEnd(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, strings.Replace(slowConf, "sleep 90", "sleep 2; echo ended", 1)))
	s.readTimeout = 300 * time.Millisecond
	b := signIn(t, s)
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx) }()
	defer func() {
		stop()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	b.post("/runs", url.Values{"tier": {"pre-push"}})
	get := func(after string) []sse {
		r, _ := http.NewRequest("GET", "http://"+s.ln.Addr().String()+"/runs/current/events", nil)
		r.AddCookie(b.cookie)
		r.Header.Set("Last-Event-ID", after)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.Header.Get("Content-Type") != "text/event-stream" {
			t.Errorf("type %s", resp.Header.Get("Content-Type"))
		}
		return readEvents(t, resp.Body)
	}
	all := get("")
	text := fmt.Sprint(all)
	if len(all) == 0 || all[len(all)-1].event != "done" || !strings.Contains(text, "began") || !strings.Contains(text, "ended") || !strings.Contains(text, `"status":"pass"`) || !regexp.MustCompile(`"ms":[2-9][0-9]{3}`).MatchString(text) {
		t.Fatalf("events %s", text)
	}
	var lines []sse
	for _, e := range all {
		if e.event == "line" {
			lines = append(lines, e)
		}
	}
	again := get(lines[0].id)
	n := 0
	for _, e := range again {
		if e.event == "line" {
			n++
		}
	}
	if n != len(lines)-1 {
		t.Errorf("after the first of %d lines came %d", len(lines), n)
	}
}

func TestASlowRequestIsCutOff(t *testing.T) {
	s := newServer(t, false, t.TempDir())
	s.readTimeout = 300 * time.Millisecond
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx) }()
	defer func() {
		stop()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	c, err := net.Dial("tcp", s.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "POST /runs HTTP/1.1\r\nHost: %s\r\nContent-Length: 1000\r\n\r\nx", s.ln.Addr())
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, c); err != nil {
		t.Errorf("the connection stayed open: %v", err)
	}
}

func TestLongOutputKeepsItsEnd(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, strings.Replace(slowConf, "echo began; sleep 90", "seq 1 6000", 1)))
	b := signIn(t, s)
	b.run(url.Values{})
	r, _, _ := s.live.get(0)
	if len(r.Lines) > maxLines || r.Dropped == 0 || r.Lines[0].Seq != r.Dropped+1 {
		t.Errorf("%d lines, %d dropped, first %d", len(r.Lines), r.Dropped, r.Lines[0].Seq)
	}
	if last := r.Lines[len(r.Lines)-1]; last.Seq != r.Dropped+len(r.Lines) {
		t.Errorf("last line %+v", last)
	}
}

// A repository can ship a run folder with anything in its record.
func TestAForgedRecordOpensNoOtherFile(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	secret := randomToken()
	outside := filepath.Join(dir, "outside.txt")
	testutil.Write(t, dir, map[string]string{"outside.txt": secret, "p/.probaci.yml": conf})
	root := filepath.Join(dir, "p")
	id := store.NewRunID()
	run := store.New(root).RunDir(id)
	testutil.Write(t, run, map[string]string{"ok.txt": "fine \x1b]0;title\x07\x1b[31mred"})
	if err := os.Symlink(outside, filepath.Join(run, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(run, "up")); err != nil {
		t.Fatal(err)
	}
	rec := report.Record{ID: "../../x", Started: "<script>", Tier: "\x1b[31mt", Status: `"><script>alert(1)</script>`, Jobs: []report.JobResult{
		{Name: "ok", LogPath: filepath.Join(run, "ok.txt")},
		{Name: "absolute", LogPath: outside},
		{Name: "dots", LogPath: run + "/../../../../outside.txt"},
		{Name: "link", LogPath: filepath.Join(run, "link.txt")},
		{Name: "through", LogPath: filepath.Join(run, "up", "outside.txt")},
		{Name: "folder", LogPath: run},
		{Name: "relative", LogPath: "ok.txt"},
	}}
	if err := store.WriteJSON(filepath.Join(run, "record.json"), rec); err != nil {
		t.Fatal(err)
	}
	b := signIn(t, newServer(t, false, root))
	if w := b.get("/runs/" + id + "/log?job=ok"); w.Code != 200 || !strings.Contains(w.Body.String(), "fine red") {
		t.Errorf("its own log: %d", w.Code)
	}
	for _, j := range rec.Jobs[1:] {
		if w := b.get("/runs/" + id + "/log?job=" + j.Name); w.Code != 404 || strings.Contains(w.Body.String(), secret) {
			t.Errorf("%s: %d", j.Name, w.Code)
		}
	}
	for _, p := range []string{"/runs", "/runs/" + id} {
		if body := b.get(p).Body.String(); strings.Contains(body, "<script>alert") || strings.Contains(body, "\x1b") || !strings.Contains(body, "/runs/"+id) {
			t.Errorf("%s shows the record as it is, or not at all", p)
		}
	}
	if !strings.Contains(b.get("/runs/"+id).Body.String(), "was changed after it was written") {
		t.Error("nothing says the record was forged")
	}
	for _, p := range []string{"..%2f..%2foutside.txt", "%2e%2e", id + "%2f..", "nope"} {
		if w := b.get("/runs/" + p + "/record.json"); w.Code == 200 {
			t.Errorf("run %s answered", p)
		}
	}
}

// A run from a terminal is in the list while it goes on; one that died is not.
func TestARunFromElsewhereIsListedWhileItGoesOn(t *testing.T) {
	root := project(t, conf)
	st := store.New(root)
	live, dead := store.NewRunID(), store.NewRunID()
	for id, pid := range map[string]string{live: strconv.Itoa(os.Getpid()), dead: "0"} {
		dir, err := st.Create(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pid"), []byte(pid), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	page := signIn(t, newServer(t, false, root)).get("/runs").Body.String()
	if n := strings.Count(page, ">running</span>"); n != 1 || strings.Contains(page, `href="/runs/`+live) {
		t.Errorf("%d running, or a link to a run without a record", n)
	}
}

func TestSettingsNameTheServerAndTheRunFolder(t *testing.T) {
	root := project(t, conf)
	s := newServer(t, true, root)
	token := s.gate.token // gone once it is used
	page := signIn(t, s).get("/config").Body.String()
	for _, want := range []string{s.ln.Addr().String(), filepath.Join(root, ".probaci", "runs"), "Read-only"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q", want)
		}
	}
	if token == "" || strings.Contains(page, token) {
		t.Error("the page shows the sign-in token")
	}
}

func TestConfigurationIsMasked(t *testing.T) {
	testutil.Isolate(t)
	sum := sha256.Sum256([]byte(randomToken()))
	value := fmt.Sprintf("ghp_%s", hex.EncodeToString(sum[:])[:36])
	s := newServer(t, false, project(t, strings.Replace(conf, "jobs:", "jobs:\n  - {name: env, kind: custom, tiers: [full], run: \"true\", env: {SETTING: "+value+"}}", 1)))
	body := signIn(t, s).get("/config").Body.String()
	if !strings.Contains(body, "SETTING") || strings.Contains(body, value) {
		t.Error("the page lacks the setting or shows its value")
	}
}

func TestListenTakesTheNextPortUnlessOneWasChosen(t *testing.T) {
	testutil.RequireListen(t)
	first, err := Listen("127.0.0.1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	port := first.Addr().(*net.TCPAddr).Port
	if _, err := Listen("127.0.0.1", port, true); err == nil || !strings.Contains(err.Error(), "leave --port out") {
		t.Errorf("a chosen port that is taken: %v", err)
	}
	next, err := Listen("127.0.0.1", port, false)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if got := next.Addr().(*net.TCPAddr).Port; got <= port {
		t.Errorf("took port %d after %d", got, port)
	}
}

func TestVendoredFilesMatchTheManifest(t *testing.T) {
	t.Parallel()
	manifest, err := assetFS.ReadFile("assets/vendor/MANIFEST.sha256")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for line := range strings.Lines(string(manifest)) {
		sum, name, _ := strings.Cut(strings.TrimSpace(line), "  ")
		want[name] = sum
	}
	if len(want) < 20 {
		t.Fatalf("the manifest lists %d files", len(want))
	}
	err = fs.WalkDir(assetFS, "assets/vendor", func(p string, d fs.DirEntry, err error) error {
		name := strings.TrimPrefix(p, "assets/vendor/")
		if err != nil || d.IsDir() || name == "MANIFEST.sha256" {
			return err
		}
		b, _ := assetFS.ReadFile(p)
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want[name] {
			t.Errorf("%s was changed by hand, or is not in the manifest", name)
		}
		delete(want, name)
		return nil
	})
	if err != nil || len(want) > 0 {
		t.Errorf("missing: %v (%v)", want, err)
	}
	for _, f := range []string{"tabler", "bootstrap", "popper", "tabler-icons"} {
		if b, _ := assetFS.ReadFile("assets/vendor/LICENSES/" + f + ".txt"); !bytes.Contains(b, []byte("Permission is hereby granted")) {
			t.Errorf("no licence for %s", f)
		}
	}
	css, _ := assetFS.ReadFile("assets/vendor/tabler/tabler.min.css")
	if m := regexp.MustCompile(`@import|url\(["']?(?:https?:)?//`).Find(css); m != nil {
		t.Errorf("tabler.min.css loads something from the network: %s", m)
	}
}

func TestTheScriptAndThePagesAgreeOnStatusColours(t *testing.T) {
	css, _ := assetFS.ReadFile("assets/vendor/tabler/tabler.min.css")
	for _, status := range []string{"pass", "fail", "skipped", "flaky", "cancelled", "timeout", "error", "running", "pending", "warn", "ok"} {
		if !bytes.Contains(css, []byte("."+statusClass(status)+"{")) {
			t.Errorf("%s has the class %s, which Tabler lacks", status, statusClass(status))
		}
	}
}
