//go:build unix

package fleet

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// edit changes the setup file by text, so that a test can have what a command refuses.
func (w *world) edit(old, now string) {
	w.t.Helper()
	file, err := File()
	w.ok(err)
	raw, err := os.ReadFile(file)
	w.ok(err)
	if !strings.Contains(string(raw), old) {
		w.t.Fatalf("%q is not in %s", old, raw)
	}
	w.ok(os.WriteFile(file, []byte(strings.Replace(string(raw), old, now, 1)), 0o600))
}

func (w *world) flag(name string, on bool) {
	if file := filepath.Join(w.dir, name); on {
		w.ok(os.WriteFile(file, nil, 0o600))
	} else {
		w.ok(os.Remove(file))
	}
}

func TestARunnerOfAnotherPlaceIsNotRemovedByItsNumber(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	name := "probaci-fast-" + s.id + "-aaaaaa"
	w.ok(os.WriteFile(filepath.Join(w.dir, "c", name), []byte("fast|widgets|21|1800000000|other/widgets|30m"), 0o600))
	w.runners[21] = &Runner{ID: 21, Name: "office-mac", Status: "online"}
	for _, state := range []string{"running", "exited"} {
		w.set(name, state, 0)
		w.now = w.now.Add(time.Hour)
		w.step(s, false)
		if w.step(s, true); w.runners[21] == nil || len(w.containers()) != 1 || w.read("stopped") != "" {
			t.Fatalf("%s: %v %v", state, w.runners, w.containers())
		}
	}
	if !strings.Contains(w.said("problem"), "other/widgets") {
		t.Errorf("%s", w.said("problem"))
	}
}

// A runner of an earlier version does not say which place it serves.
func TestARunnerWithoutAPlaceDoesNotCostAnotherItsNumber(t *testing.T) {
	for _, state := range []string{"running", "exited"} {
		w := newWorld(t, "min: 0, max: 1")
		s := w.opened()
		name := "probaci-fast-" + s.id + "-aaaaaa"
		w.ok(os.WriteFile(filepath.Join(w.dir, "c", name), []byte("fast|widgets|21|1800000000||30m"), 0o600))
		w.runners[21] = &Runner{ID: 21, Name: "office-mac", Status: "online"}
		w.set(name, state, 0)
		w.now = w.now.Add(time.Hour)
		for range missingBusy + 1 {
			w.step(s, true)
		}
		if w.runners[21] == nil || len(w.containers()) != 0 && w.read("stopped") == "" {
			t.Errorf("%s: %v, %v left", state, w.runners, w.containers())
		}
	}
}

func TestARunnerThatNamesGitHubsOwnServerIsStillOurs(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	name := "probaci-fast-" + s.id + "-aaaaaa"
	w.ok(os.WriteFile(filepath.Join(w.dir, "c", name), []byte("fast|widgets|21|1800000000|https://api.github.com acme/widgets|30m"), 0o600))
	w.runners[21] = &Runner{ID: 21, Name: name, Status: "online"}
	w.set(name, "running", 0)
	w.step(s, true)
	if w.runners[21] != nil || w.said("problem") != "" {
		t.Errorf("%v %s", w.runners, w.said("problem"))
	}
}

func TestAJobThatTheListLeavesOutKeepsItsLimit(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	r := w.runner()
	r.Status, r.Busy, w.unlisted = "online", true, true
	w.now = w.now.Add(10 * time.Minute)
	for range missingBusy + 1 {
		w.step(s, false)
	}
	if w.read("stopped") != "" {
		t.Fatal("GitHub says that it has a job")
	}
	w.now = w.now.Add(31 * time.Minute)
	if w.step(s, false); w.read("stopped") == "" {
		t.Error("its job takes longer than it may")
	}
}

func TestARunnerLeftBehindIsUnknownDuringADownload(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.supervisor()
	s.seen = &Status{Runners: []Seen{{Name: "probaci-fast-01234567-aaaaaa", Pool: "fast", On: "widgets", Stage: "busy"}}}
	s.publish()
	w.flag("absent", true)
	ctx, stop := context.WithCancel(context.Background())
	done := w.up(ctx, w.supervisor())
	w.until("it is found", func() bool { st, _ := Last(); return st.Running() })
	if st, _ := Last(); len(st.Runners) != 1 || st.Runners[0].Stage != "unknown" {
		t.Errorf("%+v", st.Runners)
	}
	stop()
	w.ok(<-done)
}

// A supervisor that serves another pool knows nothing of this one's runners.
func TestARunnerOfAPoolNobodyLooksAfterIsUnknown(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	name := "probaci-fast-01234567-aaaaaa"
	w.ok(os.WriteFile(filepath.Join(w.dir, "c", name), nil, 0o600))
	for only, want := range map[string]string{"": "ended", "fast": "ended", "slow": "unknown"} {
		s := w.supervisor()
		s.seen = &Status{PID: os.Getpid(), Only: only}
		s.publish()
		if r, err := Show(context.Background(), filepath.Join(w.dir, "docker"), name); err != nil || r.Stage != want {
			t.Errorf("serving %q: %s %v, want %s", only, r.Stage, err, want)
		}
	}
}

func TestAnIdleCloneIsRenewedBeforeItsVMEnds(t *testing.T) {
	w := vmWorld(t, "min: 1, max: 1")
	s := w.openedVM()
	name := w.begun(s)
	w.waiting = nil
	w.runner().Status = "online"
	w.now = w.now.Add(23 * time.Hour)
	if w.step(s, false); len(w.clones()) != 1 || w.clones()[0] != name {
		t.Fatal("renewed too early")
	}
	w.now = w.now.Add(30 * time.Minute)
	w.step(s, false)
	w.stopped(name)
	w.step(s, false)
	if len(w.runners) != 1 || w.runner().Name == name || w.said("problem") != "" {
		t.Errorf("%v %s", w.runners, w.said("problem"))
	}
	w.until("the new clone runs", func() bool { return len(w.clones()) == 1 })
	name = w.clones()[0]
	w.step(s, true)
	w.stopped(name)
}

func TestVMsAreLookedAfterWhileTheContainerRuntimeIsOff(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	w.edit("pools:\n", "pools:\n  - {name: boxes, on: widgets, backend: container, labels: [self-hosted, linux], cpus: 1, memory: 2g, timeout: 30m, min: 1, max: 1}\n")
	s := w.openedVM()
	s.Bin = filepath.Join(w.dir, "docker")
	s.Only = "boxes"
	w.step(s, false)
	box := w.runner() // it has no job yet, and is offline
	s.Only = "fast"
	w.waiting = [][]string{{"linux"}}
	w.step(s, false)
	s.Only = ""
	w.until("the clone runs", func() bool { return len(w.clones()) == 1 })
	clone := w.clones()[0]
	for _, r := range w.runners {
		r.Busy = r.Name == clone
	}
	w.flag("off", true)
	w.step(s, false)
	w.now = w.now.Add(5 * time.Hour)
	w.step(s, false)
	w.stopped(clone)
	if w.runners[box.ID] == nil {
		t.Error("a registration was removed though its container could not be looked for")
	}
	if strings.Count(w.said("problem"), "Docker daemon") != 1 {
		t.Errorf("%s", w.said("problem"))
	}
	if !s.blind {
		t.Error("the look counts as a complete one")
	}
}

func TestARunnerThatDoesNoJobIsAFailure(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.set(w.containers()[0], "exited", 0)
	w.step(s, false)
	if !strings.Contains(w.said("problem"), "without doing a job") || len(w.containers()) != 0 || len(w.runners) != 0 {
		t.Errorf("%q %v", w.said("problem"), w.containers())
	}
}

func TestOneIncompleteListStopsNoJob(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	r := w.runner()
	r.Status, r.Busy = "online", true
	w.step(s, false)
	w.now = w.now.Add(10 * time.Minute)
	for look := 1; look <= missingBusy; look++ {
		w.runners = map[int64]*Runner{}
		if w.step(s, false); w.read("stopped") != "" != (look == missingBusy) {
			t.Fatalf("look %d: stopped %q", look, w.read("stopped"))
		}
		if len(w.runners) != 0 {
			t.Fatal("another was started beside it")
		}
	}
}

func TestTwoConnectionsToOnePlaceLeaveEachOthersRunners(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	w.edit("pools:\n", "  - {name: again, platform: github, repo: acme/widgets, api: 'https://api.github.com', token: 'env:PBC_TEST_RUNNERS'}\npools:\n  - {name: slow, on: again, backend: container, labels: [self-hosted, linux], cpus: 1, memory: 2g, timeout: 30m, min: 1, max: 1}\n")
	s := w.opened()
	w.step(s, false)
	w.step(s, false)
	if len(w.runners) != len(w.containers()) || len(w.runners) == 0 {
		t.Errorf("%d registered, %d started", len(w.runners), len(w.containers()))
	}
	err := Update(context.Background(), func(s *Setup) error {
		return s.Connect(Connection{Name: "third", Platform: "github", Repo: "Acme/Widgets", Token: "gh"})
	})
	if err == nil || !strings.Contains(err.Error(), "already the connection widgets") {
		t.Errorf("%v", err)
	}
}

func TestEveryWaitingJobIsSeen(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	g, err := s.Client(Connection{Token: "env:PBC_TEST_RUNNERS"})
	w.ok(err)
	at := Connection{Repo: "acme/widgets"}
	for range 230 {
		w.waiting = append(w.waiting, []string{"other"})
	}
	w.waiting = append(w.waiting, []string{"linux"})
	q, err := g.Queued(context.Background(), at)
	if err != nil || len(q.Jobs) != 231 || q.Asked != 5 {
		t.Errorf("%d jobs in %d requests, %v", len(q.Jobs), q.Asked, err)
	}
	w.gone = true
	if q, err := g.Queued(context.Background(), at); err != nil || len(q.Jobs) != 0 {
		t.Errorf("a run that was deleted ends the look: %v", err)
	}
}

// waits runs Up until ctx ends, and gives what it returned.
func (w *world) up(ctx context.Context, s *Supervisor) chan error {
	done := make(chan error, 1)
	go func() {
		done <- s.Up(ctx, func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) })
	}()
	return done
}

func TestDrainingWaitsUntilGitHubCanBeAsked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "min: 1, max: 1")
	s := w.supervisor()
	ctx, stop := context.WithCancel(context.Background())
	done := w.up(ctx, s)
	w.until("the runner is there", func() bool { return len(w.containers()) == 1 })
	name := w.containers()[0]
	w.mu.Lock()
	w.down = true
	w.mu.Unlock()
	w.set(name, "exited", 0)
	stop()
	select {
	case err := <-done:
		t.Fatalf("it ended with a container and a registration left: %v", err)
	case <-time.After(4 * time.Second):
	}
	w.mu.Lock()
	w.down = false
	w.mu.Unlock()
	w.ok(<-done)
	if len(w.containers()) != 0 || len(w.runners) != 0 {
		t.Errorf("%v %v", w.containers(), w.runners)
	}
}

func TestOnceSaysThatItsRunnerFailed(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.supervisor()
	s.Once = true
	s.Say = func(e Event) {
		if e.Kind == "started" {
			w.set(e.Runner, "exited", 125)
		}
	}
	if err := <-w.up(context.Background(), s); err == nil || !strings.Contains(err.Error(), "125") {
		t.Errorf("%v", err)
	}
}

func TestAJobsLongLineDoesNotStopTheEvents(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.ok(os.WriteFile(filepath.Join(w.dir, "log"), []byte(strings.Repeat("y", 3<<20)), 0o600))
	name := w.containers()[0]
	w.set(name, "exited", 1)
	w.step(s, false)
	if said := w.said("problem"); len(said) > 1000 || !strings.Contains(said, "ended with 1") {
		t.Errorf("%d characters", len(said))
	}
	s.say("problem", "", "", strings.Repeat("z", 2<<20)) // as an earlier version kept
	s.say("up", "", "", "after it")
	if got, err := Events(1); err != nil || len(got) != 1 || got[0].Text != "after it" {
		t.Errorf("%v %v", got, err)
	}
	if text, err := Log(context.Background(), "", name); err != nil || len(text) > logBytes+100 {
		t.Errorf("%d bytes of log, %v", len(text), err)
	}
}

// An edit made during a look waited for the one after the next.
func TestAnEditDuringALookIsReadAtOnce(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.supervisor()
	read := settingsTime()
	time.Sleep(20 * time.Millisecond)
	w.edit("max: 1", "max: 2")
	started := time.Now()
	s.rest(context.Background(), time.Minute, read)
	if took := time.Since(started); took > 50*time.Second {
		t.Errorf("the next look waits %s", took)
	}
}

func TestADownloadIsCutOffByCtrlC(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.supervisor()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := w.up(ctx, s)
	w.until("it looks", func() bool { st, _ := Last(); return st.Running() })
	w.flag("absent", true)
	w.edit("pools:\n", "pools:\n  - {name: new, on: widgets, backend: container, image: 'x@sha256:"+strings.Repeat("a", 64)+"', labels: [self-hosted], cpus: 1, memory: 2g, timeout: 30m, min: 1, max: 1}\n")
	w.until("it downloads", func() bool {
		got, _ := Events(5)
		return slices.ContainsFunc(got, func(e Event) bool { return strings.Contains(e.Text, "downloading") })
	})
	stop()
	select {
	case err := <-done:
		w.ok(err)
	case <-time.After(10 * time.Second):
		t.Error("the download is waited for")
	}
	if w.said("problem") != "" {
		t.Error(w.said("problem"))
	}
}

func TestAJobOfARemovedPoolKeepsItsLimit(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.runner().Status, w.runner().Busy = "online", true
	w.step(s, false)
	w.ok(Update(context.Background(), func(s *Setup) error { return s.RemovePool("fast") }))
	w.now = w.now.Add(29 * time.Minute)
	if w.step(s, false); w.read("stopped") != "" {
		t.Fatal("stopped too early")
	}
	w.now = w.now.Add(2 * time.Minute)
	if w.step(s, false); w.read("stopped") == "" {
		t.Error("not stopped")
	}
}

func TestAPoolHasToFitThisComputer(t *testing.T) {
	pool := Pool{Name: "p", Backend: "vm", Max: 2, Memory: "8g", Timeout: "3h"}
	for _, c := range []struct {
		change func(*Pool)
		has    int
		want   string
	}{
		{func(*Pool) {}, 16, ""},
		{func(*Pool) {}, 0, ""},
		{func(*Pool) {}, 15, "do not fit"},
		{func(p *Pool) { p.Timeout = "72h" }, 16, "at most"},
		{func(p *Pool) { p.Timeout, p.Backend = "72h", "container" }, 16, ""},
	} {
		p := pool
		c.change(&p)
		if err := p.fits(c.has, Pool{}); c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v in %dg: %v", p, c.has, err)
		}
	}
	w := newWorld(t, "min: 0, max: 1")
	w.edit("memory: 2g", "memory: 9999g") // one made before this was checked
	w.ok(Update(context.Background(), func(s *Setup) error {
		return s.Connect(Connection{Name: "b", Platform: "github", Repo: "a/b", Token: "gh"})
	}))
	w.ok(Update(context.Background(), func(s *Setup) error { return s.Pause("fast", true) }))
	to := func(memory string) error {
		return Update(context.Background(), func(s *Setup) error {
			return s.EditPool("fast", w.now, func(p *Pool) { p.Memory = memory })
		})
	}
	w.ok(to("9000g")) // a step towards one that fits
	if err := to("9001g"); memory() > 0 && err == nil {
		t.Error("more than there is was accepted")
	}
}

func TestAShorterLimitIsForNewRunners(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.runner().Status, w.runner().Busy = "online", true
	w.step(s, false)
	w.ok(Update(context.Background(), func(s *Setup) error {
		return s.EditPool("fast", w.now, func(p *Pool) { p.Timeout = "5m" })
	}))
	w.now = w.now.Add(20 * time.Minute)
	if w.step(s, false); w.read("stopped") != "" {
		t.Errorf("the job was cut off: %s", w.said("stopped"))
	}
}

// GitHub is asked for the one runner when its list leaves it out.
func TestCleaningUpEndsNoJobThatTheListLeavesOut(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	w.step(w.opened(), false)
	r := w.runner()
	r.Status, r.Busy = "online", true
	w.now = w.now.Add(10 * time.Minute)
	w.unlisted = true
	if left, err := w.supervisor().Clean(context.Background()); err != nil || left != 1 || w.read("stopped") != "" {
		t.Errorf("left %d, %v, stopped %q", left, err, w.read("stopped"))
	}
	r.Busy = false
	if left, err := w.supervisor().Clean(context.Background()); err != nil || left != 0 || len(w.containers()) != 0 {
		t.Errorf("an idle one: left %d, %v, %v", left, err, w.containers())
	}
}

func TestOneRunnerIsNotCalledRemovedWhenGitHubIsAway(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	w.step(w.opened(), false)
	name := w.containers()[0]
	w.down = true
	if left, err := w.supervisor().End(context.Background(), name, true); err == nil || !strings.Contains(err.Error(), "not looked after") {
		t.Errorf("running: left %v, %v", left, err)
	}
	w.set(name, "exited", 0)
	if left, err := w.supervisor().End(context.Background(), name, true); err == nil {
		t.Errorf("ended: left %v, %v", left, err)
	}
}

func TestAPoolServedAloneNeedsNoOthersRuntime(t *testing.T) {
	w := vmWorld(t, "min: 0, max: 1")
	w.edit("pools:\n", "pools:\n  - {name: boxes, on: widgets, backend: container, labels: [self-hosted, linux], cpus: 1, memory: 2g, timeout: 30m, min: 1, max: 1}\n")
	w.flag("off", true)
	s := w.openedVM()
	s.Bin, s.Only = filepath.Join(w.dir, "docker"), "fast"
	if w.step(s, true); s.blind || w.said("problem") != "" {
		t.Errorf("blind %v: %s", s.blind, w.said("problem"))
	}
}

func TestAPoolServedAloneAndRemovedLosesItsIdleRunners(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	s.Only = "fast"
	w.step(s, false)
	w.runner().Status = "online"
	w.ok(Update(context.Background(), func(s *Setup) error { return s.RemovePool("fast") }))
	w.step(s, false)
	if w.step(s, false); len(w.containers()) != 0 || len(w.runners) != 0 {
		t.Errorf("left %v, %v", w.containers(), w.runners)
	}
}

func TestOnceDoesNotTakeARunnerItRetires(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	w.step(w.opened(), false)
	old := w.containers()[0]
	w.runner().Status = "online"
	w.now = w.now.Add(time.Minute)
	w.ok(Update(context.Background(), func(s *Setup) error {
		return s.EditPool("fast", w.now, func(p *Pool) { p.Memory = "1g" })
	}))
	w.now = w.now.Add(time.Minute)
	s := w.opened()
	s.Once = true
	w.step(s, false)
	if s.once != "" {
		t.Fatalf("it waits for %s, which is going", s.once)
	}
	w.step(s, false)
	if got := w.containers(); s.once == "" || s.once == old || len(got) != 1 {
		t.Errorf("it waits for %q; there are %v", s.once, got)
	}
}

func TestASupervisorIsFoundDuringItsFirstDownload(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	w.flag("absent", true)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := w.up(ctx, w.supervisor())
	w.until("it is found", func() bool { st, _ := Last(); return st.Running() })
	w.ok(AskDown())
	select {
	case err := <-done:
		w.ok(err)
	case <-time.After(10 * time.Second):
		t.Error("it goes on")
	}
	if st, _ := Last(); st.Running() {
		t.Error("it is said to run")
	}
}

// GitHub cannot be asked about it, as its number may be another's, so it may be at work.
func TestARunnerWithoutAPlaceIsGivenTheTimeOfABusyOne(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	name := "probaci-fast-" + s.id + "-aaaaaa"
	w.ok(os.WriteFile(filepath.Join(w.dir, "c", name), []byte("fast|widgets|21|1800000000||30m"), 0o600))
	w.set(name, "running", 0)
	w.now = w.now.Add(time.Hour)
	for look := 1; look <= missingBusy; look++ {
		if w.step(s, false); (w.read("stopped") != "") != (look == missingBusy) {
			t.Fatalf("look %d of %d: stopped %q", look, missingBusy, w.read("stopped"))
		}
	}
}
