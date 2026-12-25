package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// A page left open overnight must hear that it no longer follows anything.
func TestAStreamEndsWithItsSession(t *testing.T) {
	testutil.RequireListen(t)
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	s := newServer(t, false, project(t, slowConf))
	late := make(chan struct{})
	s.now = func() time.Time {
		select {
		case <-late:
			return time.Now().Add(sessionLife + time.Hour)
		default:
			return time.Now()
		}
	}
	b := signIn(t, s)
	b.post("/runs", url.Values{"tier": {"pre-push"}})
	srv := httptest.NewServer(s.handler)
	defer srv.Close()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	open := func(path string) *http.Response {
		r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+path, nil)
		r.Host = s.ln.Addr().String()
		r.AddCookie(b.cookie)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	runners, run := open("/runners/events"), open("/runs/current/events")
	defer runners.Body.Close()
	defer run.Body.Close()
	close(late)
	if _, err := io.Copy(io.Discard, runners.Body); err != nil {
		t.Errorf("the runners' stream goes on: %v", err)
	}
	s.live.mu.Lock()
	s.live.notify() // the next output of the run
	s.live.mu.Unlock()
	if out, err := io.ReadAll(run.Body); err != nil || strings.Contains(string(out), "event: done") {
		t.Errorf("the run's stream: %v", err)
	}
	if again := open("/runners/events"); again.StatusCode != 401 {
		t.Errorf("connecting again: %d", again.StatusCode)
	} else {
		again.Body.Close()
	}
}

func TestCancelOnAnOldPageLeavesTheNewRunAlone(t *testing.T) {
	testutil.Isolate(t)
	s := newServer(t, false, project(t, slowConf))
	b := signIn(t, s)
	b.post("/runs", url.Values{"tier": {"pre-push"}})
	old := b.runOf(b.get("/runs/current").Body.String())
	b.cancelRun(t)
	s.live.wg.Wait()
	b.post("/runs", url.Values{"tier": {"pre-push"}})
	for _, form := range []url.Values{{"run": {old}}, nil} {
		if w := b.post("/runs/current/cancel", form); w.Code != 409 || !strings.Contains(w.Body.String(), "That run is over") {
			t.Errorf("%v: %d", form, w.Code)
		}
	}
	if run, _, _ := s.live.get(0); !run.Running() {
		t.Error("the new run was cancelled")
	}
	b.cancelRun(t)
	s.live.wg.Wait()
}

func TestAnOldFailureIsNotShownAsTodays(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	b := signIn(t, newServer(t, false, project(t, conf)))
	st := running()
	st.Unread = map[string]string{"widgets": "refused-then"}
	saw(t, st)
	if page := b.get("/runners/connections").Body.String(); !strings.Contains(page, "refused-then") {
		t.Error("a failure of now is missing")
	}
	st.Ended = true
	saw(t, st)
	if page := b.get("/runners/connections").Body.String(); strings.Contains(page, "refused-then") || !strings.Contains(page, "not asked") {
		t.Error("a failure of an earlier time is shown")
	}
}

func TestAnOldPageDoesNotUndoANewSize(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	b := managing(t)
	// Another tab, or a terminal.
	if err := fleet.Update(t.Context(), func(s *fleet.Setup) error { return s.ScaleWithin("fast", 1, 2) }); err != nil {
		t.Fatal(err)
	}
	w := b.post("/runners/pools/fast/scale", url.Values{"min": {"0"}, "max": {"1"}, "was_min": {"0"}, "was_max": {"1"}})
	if p := pools(t)[0]; w.Code != 400 || p.Min != 1 || p.Max != 2 || !strings.Contains(w.Body.String(), "after this page was opened") {
		t.Errorf("%d, %+v", w.Code, p)
	}
	// The button is in the part that follows what happens, the form is not: it would
	// lose what someone types.
	page := b.get("/runners/pools/fast").Body.String()
	region, button, form := strings.Index(page, `id="runners"`), strings.Index(page, "/pools/fast/pause"), strings.Index(page, "/pools/fast/scale")
	if region < 0 || button < region || form < button || !strings.Contains(page[button:form], "</section>") {
		t.Errorf("region at %d, button at %d, form at %d", region, button, form)
	}
}

func TestADamagedStatusFileIsSaid(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	b := signIn(t, newServer(t, false, project(t, conf)))
	dir, err := fleet.Dir()
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{"status.json": "{broken"})
	for path, code := range map[string]int{"/runners/pools/fast": 200, "/runners/" + aRunner: 500} {
		if w := b.get(path); w.Code != code || !strings.Contains(w.Body.String(), "The state of the runners cannot be read") {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestTheConfigurationPageNamesAnAddressToOpen(t *testing.T) {
	testutil.RequireListen(t)
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ln, Options{Projects: []string{project(t, conf)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); ln.Close() })
	page := signIn(t, s).get("/config").Body.String()
	if !strings.Contains(page, "http://"+reachable(s.ln.Addr())) || strings.Contains(page, "[::]") || strings.Contains(page, "0.0.0.0") {
		t.Error("the address cannot be opened")
	}
}

// What scrolls and takes the focus needs a role, or its name is not read out.
func TestScrollingTextHasARoleAndAName(t *testing.T) {
	files, err := os.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, f := range files {
		raw, err := os.ReadFile("templates/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, tag := range regexp.MustCompile(`<pre[^>]*tabindex[^>]*>`).FindAllString(string(raw), -1) {
			seen++
			if !strings.Contains(tag, `role="region"`) || !strings.Contains(tag, `aria-label="`) {
				t.Errorf("%s: %s", f.Name(), tag)
			}
		}
	}
	if seen < 6 {
		t.Errorf("only %d were looked at", seen)
	}
}
