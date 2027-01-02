//go:build unix

package fleet

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOneRunnerIsEndedOnRequest(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	name := w.containers()[0]
	r := w.runner()
	r.Status, r.Busy = "online", true
	w.ok(AskEnd(name, false))
	if w.step(s, false); w.read("stopped") != "" {
		t.Fatal("a job was cut off")
	}
	r.Busy = false
	if w.step(s, false); w.runners[r.ID] != nil || w.read("stopped") == "" {
		t.Error("an idle one goes on")
	}
	w.step(s, false)
	if got := w.containers(); len(got) != 1 || got[0] == name || len(asked()) != 0 {
		t.Errorf("%v %v", got, asked()) // the pool keeps its size
	}
	w.runner().Busy = true
	w.ok(AskEnd(w.containers()[0], true))
	before := strings.Count(w.read("stopped"), "\n")
	if w.step(s, false); strings.Count(w.read("stopped"), "\n") != before+1 {
		t.Error("the one with a job goes on")
	}
	w.ok(AskEnd("probaci-fast-0a1b2c3d-4e5f60", true))
	if w.step(s, false); len(asked()) != 0 {
		t.Error("a request for a runner that is gone is kept")
	}
	if AskEnd("../up.lock", true) == nil {
		t.Error("a path was taken for a runner")
	}
	if said := w.said("problem"); said != "" {
		t.Error(said)
	}
}

func TestOneRunnerIsEndedWithoutASupervisor(t *testing.T) {
	w := newWorld(t, "min: 2, max: 2")
	w.step(w.opened(), false)
	names := w.containers()
	for _, r := range w.runners {
		r.Status, r.Busy = "online", r.Name == names[0]
	}
	if left, err := w.supervisor().End(context.Background(), names[0], false); err != nil || !left {
		t.Errorf("a busy one: left %v, %v", left, err)
	}
	if left, err := w.supervisor().End(context.Background(), names[1], false); err != nil || left {
		t.Errorf("an idle one: left %v, %v", left, err)
	}
	if got := w.containers(); !slices.Equal(got, names[:1]) || len(w.runners) != 1 {
		t.Errorf("%v %v", got, w.runners) // no other was touched, and none started
	}
	if left, err := w.supervisor().End(context.Background(), names[0], true); err != nil || left {
		t.Errorf("with its job: left %v, %v", left, err)
	}
	if _, err := w.supervisor().End(context.Background(), names[0], true); err == nil {
		t.Error("one that is not there was ended")
	}
}

func TestDownEndsASupervisorElsewhere(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "min: 1, max: 1")
	w.ok(AskDown()) // of an earlier supervisor
	done := w.up(context.Background(), w.supervisor())
	w.until("the runner is there", func() bool { return len(w.containers()) == 1 })
	w.ok(AskDown())
	select {
	case err := <-done:
		w.ok(err)
	case <-time.After(20 * time.Second):
		t.Fatal("it goes on")
	}
	dir, err := Dir()
	w.ok(err)
	if _, err := os.Stat(filepath.Join(dir, askDown)); err == nil || len(w.containers()) != 0 || len(w.runners) != 0 {
		t.Errorf("left: %v %v %v", err, w.containers(), w.runners)
	}
}

func TestAChangedPoolGetsNewRunners(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	name := w.containers()[0]
	w.runner().Status = "online"
	w.now = w.now.Add(time.Minute)
	w.ok(Update(context.Background(), func(s *Setup) error { return s.EditPool("fast", w.now, func(*Pool) {}) }))
	if w.step(s, false); w.read("stopped") != "" {
		t.Error("replaced though nothing changed")
	}
	w.ok(Update(context.Background(), func(s *Setup) error {
		return s.EditPool("fast", w.now, func(p *Pool) { p.Labels, p.Memory = []string{"linux"}, "1g" })
	}))
	w.now = w.now.Add(time.Second)
	w.step(s, false)
	w.step(s, false)
	w.step(s, false)
	if got := w.containers(); len(got) != 1 || got[0] == name || strings.Count(w.said("stopped"), "changed") != 1 {
		t.Errorf("%v %s", got, w.said("stopped"))
	}
	setup, err := Load()
	w.ok(err)
	if p, _ := setup.Pool("fast"); !slices.Equal(p.Labels, []string{"self-hosted", "linux"}) {
		t.Errorf("%v", p.Labels)
	}
}

func TestAPreviewStartsNothing(t *testing.T) {
	w := newWorld(t, "min: 1, max: 2")
	w.waiting = [][]string{{"linux"}, {"linux"}}
	w.ok(w.supervisor().Preview(context.Background()))
	if strings.Count(w.said("started"), "would start") != 2 || len(w.containers()) != 0 || len(w.runners) != 0 {
		t.Errorf("%q %v %v", w.said("started"), w.containers(), w.runners)
	}
	if got := w.said("problem"); got != "" {
		t.Errorf("a problem that is none: %s", got)
	}
	if got, err := Events(10); err != nil || len(got) != 0 {
		t.Errorf("it was noted as done: %v %v", got, err)
	}
}

// heard is what was written, safe to read while someone writes.
type heard struct {
	mu sync.Mutex
	b  strings.Builder
}

func (h *heard) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.b.Write(p)
}

func (h *heard) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.b.String()
}

func TestTheLogOfAVMIsFollowedToItsEnd(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	s := w.openedVM()
	name := w.begun(s)
	var out heard
	done := make(chan error, 1)
	go func() { done <- FollowLog(context.Background(), "", name, &out) }()
	w.until("the first line is shown", func() bool { return strings.Contains(out.String(), "hello") })
	raw, err := vmPath(name, "raw")
	w.ok(err)
	f, err := os.OpenFile(raw, os.O_APPEND|os.O_WRONLY, 0)
	w.ok(err)
	_, err = f.WriteString("later \x1b[31m" + "ghp_" + strings.Repeat("a1", 18) + "\n")
	w.ok(err)
	w.ok(f.Close())
	w.until("the later line is shown", func() bool { return strings.Contains(out.String(), "later") })
	delete(w.runners, w.runner().ID)
	w.ends(name, "0")
	w.ok(<-done)
	if text := out.String(); strings.Contains(text, "\x1b") || strings.Contains(text, "ghp_a1") || strings.Contains(text, w.secret) {
		t.Errorf("%q", text)
	}
	w.waiting = nil // or another clone starts, and outlives the test
	w.step(s, false)
	var kept heard
	if err := FollowLog(context.Background(), "", name, &kept); err != nil || !strings.Contains(kept.String(), "hello") {
		t.Errorf("one that has ended: %v %q", err, kept.String())
	}
}

func TestEventsAreFollowedThroughANewFile(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	for _, text := range []string{"one", "two", "three"} {
		s.say("up", "", "", text)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var got heard
	done := make(chan error, 1)
	go func() { done <- FollowEvents(ctx, 2, func(e Event) { _, _ = got.Write([]byte(e.Text + " ")) }) }()
	w.until("the last two are told", func() bool { return got.String() == "two three " })
	s.say("up", "", "", "four")
	dir, err := Dir()
	w.ok(err)
	w.until("the next is told", func() bool { return strings.HasSuffix(got.String(), "four ") })
	file := filepath.Join(dir, "events.jsonl")
	w.ok(os.Rename(file, file+".old"))
	s.say("up", "", "", "five")
	w.until("the new file is read", func() bool { return got.String() == "two three four five " })
	stop()
	w.ok(<-done)
}

func TestJobInALog(t *testing.T) {
	job, result := JobIn("√ Connected to GitHub\n\n2026-12-24 10:00:00Z: Running job: build (linux)\n2026-12-24 10:01:00Z: Job build (linux) completed with result: Succeeded\n")
	if job != "build (linux)" || result != "Succeeded" {
		t.Errorf("%q %q", job, result)
	}
}

func TestPinsAreComparedWithTheReleases(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) }))
	defer srv.Close()
	defer func(u string) { releasesURL = u }(releasesURL)
	releasesURL = srv.URL
	release := func(version, at, sum string) string {
		assets := ""
		for _, f := range catalog[0].Files {
			digest := f.SHA256
			if sum != "" {
				digest = sum
			}
			assets += `,{"name":"` + path.Base(f.URL) + `","digest":"sha256:` + digest + `"}`
		}
		return `{"tag_name":"v` + version + `","published_at":"` + at + `T00:00:00Z","assets":[` + strings.TrimPrefix(assets, ",") + `]}`
	}
	answer = "[" + release(runnerVersion, "2026-12-01", "") + "]"
	u, err := Newest(context.Background())
	if err != nil || u.Latest != runnerVersion || !u.Deadline.IsZero() || len(u.Wrong) != 0 || u.Clock.IsZero() {
		t.Errorf("%+v %v", u, err)
	}
	answer = "[" + release("9.2.0", "2027-01-20", "") + "," + release("9.1.0", "2027-01-01", "") + "," + release(runnerVersion, "2026-12-01", "beef") + "]"
	u, err = Newest(context.Background())
	if err != nil || u.Latest != "9.2.0" || u.Deadline.Format(time.DateOnly) != "2027-03-05" || len(u.Wrong) != 5 {
		t.Errorf("%+v %v", u, err)
	}
	answer = "[]"
	if _, err := Newest(context.Background()); err == nil {
		t.Error("an empty list says all is well")
	}
}

// Every pin served from a release at GitHub is compared with the digest GitHub has for it.
// What cannot be compared is named, so that silence never reads as a match.
func TestTheOtherPinsAreComparedWithTheirReleases(t *testing.T) {
	defer func(c []Item, u string) { catalog, releaseURL = c, u }(catalog, releaseURL)
	file := func(url, sum string) map[string]Download { return map[string]Download{"linux-arm64": {url, sum}} }
	catalog = []Item{
		{ID: "github"}, // Newest compares the runner
		{ID: "good", Files: file("https://github.com/o/good/releases/download/v1/good.tgz", "aa")},
		{ID: "bad", Files: file("https://github.com/o/bad/releases/download/v1/bad.tgz", "aa")},
		{ID: "old", Files: file("https://github.com/o/old/releases/download/v1/old.tgz", "aa")},
		{ID: "gone", Files: file("https://github.com/o/gone/releases/download/v1/gone.tgz", "aa")},
		{ID: "else", Files: file("https://go.dev/dl/else.tgz", "aa")},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo := strings.Split(r.URL.Path, "/")[2]
		digest := map[string]string{"good": "sha256:aa", "bad": "sha256:bb", "old": ""}
		sum, ok := digest[repo]
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"assets":[{"name":"` + repo + `.tgz","digest":"` + sum + `"}]}`))
	}))
	defer srv.Close()
	releaseURL = srv.URL + "/%s/releases/tags/%s"
	got := Released(context.Background())
	if got.Compared != 2 || !slices.Equal(got.Differ, []string{"bad.tgz"}) || !slices.Equal(got.Uncompared, []string{"else.tgz", "gone.tgz", "old.tgz"}) {
		t.Errorf("%+v", got)
	}
}
