//go:build unix

package fleet

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAJobIsWrittenDownOnce(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	awake := 0
	s.seen = &Status{}
	s.Awake = func() func() { awake++; return func() { awake-- } }
	w.waiting = [][]string{{"self-hosted", "linux"}}
	w.step(s, false)
	name := w.runner().Name
	if awake != 0 {
		t.Error("kept awake without a job")
	}
	w.waiting, w.runner().Status, w.runner().Busy = nil, "online", true
	w.now = w.now.Add(time.Minute)
	began := w.now
	w.step(s, false)
	w.step(s, false)
	w.down = true // the job goes on
	w.step(s, false)
	w.down = false
	if awake != 1 {
		t.Errorf("a job runs and awake is %d", awake)
	}
	w.now = w.now.Add(5 * time.Minute)
	w.runners = map[int64]*Runner{}
	w.set(name, "exited", 0)
	w.step(s, false)
	w.step(s, false)
	if awake != 0 {
		t.Error("still kept awake after the job")
	}
	jobs, err := Jobs()
	w.ok(err)
	if len(jobs) != 1 {
		t.Fatalf("%d jobs: %+v", len(jobs), jobs)
	}
	d := jobs[0]
	if d.Runner != name || d.Pool != "fast" || !d.Hosted || d.System != "linux" || d.Began != began.UTC().Format(time.RFC3339) || d.Took() != 5*time.Minute {
		t.Errorf("%+v", d)
	}
}

func TestHowLongAJobWaitedIsWrittenDown(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	last := func() *int {
		t.Helper()
		jobs, err := Jobs()
		w.ok(err)
		if len(jobs) == 0 {
			t.Fatal("nothing is written down")
		}
		return jobs[len(jobs)-1].Waited
	}
	// one gives a runner a job which GitHub lists as begun, or does not, and ends both.
	one := func(status string, waited time.Duration, listed bool) string {
		t.Helper()
		w.waiting = [][]string{{"self-hosted", "linux"}}
		w.step(s, false)
		name := w.runner().Name
		w.waiting, w.runner().Status, w.runner().Busy = nil, "online", true
		if listed {
			w.listed = []any{map[string]any{"status": status, "runner_name": name, "created_at": w.now, "started_at": w.now.Add(waited)}}
		}
		w.now = w.now.Add(time.Minute)
		w.step(s, false)
		w.runners = map[int64]*Runner{}
		w.set(name, "exited", 0)
		w.step(s, false)
		return name
	}
	one("in_progress", 95*time.Second, true)
	if got := last(); got == nil || *got != 95 {
		t.Errorf("waited %v, not 95 seconds", got)
	}
	w.listed = nil
	one("in_progress", 0, false)
	if got := last(); got != nil {
		t.Errorf("a job GitHub did not list waited %d seconds", *got)
	}
	// A clock that is behind makes no time less than none, and 0 is not "unknown".
	one("completed", -time.Minute, true)
	if got := last(); got == nil || *got != 0 {
		t.Errorf("%v", got)
	}
	w.step(s, false) // still listed as done
	if len(s.waited) != 0 {
		t.Errorf("runners that are gone are kept: %v", s.waited)
	}
}

func TestARunnerWithoutAJobIsNotOne(t *testing.T) {
	w := newWorld(t, "min: 1, max: 1")
	s := w.opened()
	w.step(s, false)
	w.set(w.runner().Name, "exited", 1)
	w.step(s, false)
	if jobs, err := Jobs(); err != nil || len(jobs) != 0 {
		t.Errorf("%v %+v", err, jobs)
	}
}

func TestTheTimesComeFromTheLog(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := w.opened()
	started := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return started.Add(10 * time.Minute) }
	for name, c := range map[string]struct {
		log, began string
		took       time.Duration
	}{
		"github":  {"2026-12-26 10:01:00Z: Running job: build\n2026-12-26 10:03:30Z: Job build completed with result: Failed\n", "2026-12-26T10:01:00Z", 150 * time.Second},
		"forgejo": {"time=\"2026-12-26T10:02:00Z\" level=info msg=\"task 7 repo is acme/widgets\"\ntime=\"2026-12-26T10:04:00Z\" level=info msg=\"done\"\n", "2026-12-26T10:02:00Z", 2 * time.Minute},
		// A clock in the runner that is years off is not believed.
		"off": {"2020-12-26 10:01:00Z: Running job: build\n2020-12-26 10:03:30Z: Job build completed with result: Succeeded\n", "2026-12-26T10:00:00Z", 10 * time.Minute},
	} {
		s.did(Connection{Platform: "github"}, machine{name: name, started: started}, c.log)
		jobs, err := Jobs()
		w.ok(err)
		if len(jobs) == 0 {
			t.Fatalf("%s: nothing is written down", name)
		}
		if d := jobs[len(jobs)-1]; d.Runner != name || d.Began != c.began || d.Took() != c.took || d.Failed() != (name == "github") {
			t.Errorf("%s: %+v", name, d)
		}
	}
}

func TestUsageAddsUp(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	job := func(pool, system, processor, result string, hosted bool, ago, took time.Duration) Done {
		end := now.Add(-ago)
		return Done{Pool: pool, System: system, Processor: processor, Result: result, Hosted: hosted, Began: end.Add(-took).Format(time.RFC3339), Ended: end.Format(time.RFC3339)}
	}
	day := 24 * time.Hour
	u := UsageOf([]Done{
		job("old", "linux", "arm64", "", true, 8*day, time.Hour),
		job("a", "macos", "arm64", "Succeeded", true, 6*day, 61*time.Second),     // 2 minutes, 124
		job("a", "windows", "amd64", "Failed", true, time.Hour, 10*time.Second),  // 1 minute, 10
		job("b", "linux", "amd64", "Succeeded", true, time.Hour, 10*time.Minute), // 60
		job("b", "linux", "arm64", "Succeeded", true, time.Hour, 10*time.Minute), // 50
		job("b", "linux", "arm64", "", false, time.Minute, 10*time.Minute),       // elsewhere: no price
		job("b", "", "", "Succeeded", true, time.Minute, time.Minute),            // unknown: no price
	}, 7, now)
	if u.Total != (Sum{Jobs: 6, Failed: 1, Unsaid: 1, Seconds: 1931, Mills: 244, Priced: 4}) || u.Total.MeanWait() != 0 {
		t.Errorf("%+v", u.Total)
	}
	if len(u.Pools) != 2 || u.Pools[0].Name != "b" || u.Pools[0].Jobs != 4 || len(u.ByDay) != 2 || u.ByDay[0].Name != "2026-12-26" || u.ByDay[0].Jobs != 5 || u.Jobs[0].System != "" {
		t.Errorf("%+v", u)
	}
}

func TestWaitsAreAveragedWhereTheyAreKnown(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	job := func(pool string, waited ...int) Done {
		d := Done{Pool: pool, Began: now.Format(time.RFC3339), Ended: now.Format(time.RFC3339)}
		if len(waited) > 0 {
			d.Waited = &waited[0]
		}
		return d
	}
	u := UsageOf([]Done{job("a", 0), job("a", 91), job("a"), job("b")}, 1, now)
	if a := u.Pools[0]; a.Name != "a" || a.Timed != 2 || a.MeanWait() != 46*time.Second || a.LongestWait() != 91*time.Second {
		t.Errorf("%+v", a)
	}
	if b := u.Pools[1]; b.Timed != 0 || b.MeanWait() != 0 || u.Total.Timed != 2 {
		t.Errorf("%+v %+v", b, u.Total)
	}
	if first, unknown := u.Jobs[3].Wait(), u.Jobs[1].Wait(); first != 0 || unknown != 0 || u.Jobs[2].Wait() != 91*time.Second {
		t.Errorf("%+v", u.Jobs)
	}
}

func TestAFailureOfTheServiceIsSaidOnce(t *testing.T) {
	w := newWorld(t, "min: 0, max: 1")
	s := &Supervisor{Now: func() time.Time { return w.now }}
	for range 3 {
		s.Failed(errors.New("the runtime is off"))
	}
	s.Failed(errors.New("the token is gone"))
	events, err := Events(10)
	w.ok(err)
	var said []string
	for _, e := range events {
		said = append(said, e.Text)
	}
	if strings.Join(said, "|") != "the runtime is off|the token is gone" {
		t.Errorf("%q", said)
	}
}

// Nobody can press Ctrl-C a second time at a service, whose token may be refused for good.
func TestAServiceEndsWhenItsServerCannotBeAsked(t *testing.T) {
	was := drainPoll
	drainPoll = 20 * time.Millisecond
	defer func() { drainPoll = was }()
	w := newWorld(t, "min: 0, max: 1")
	w.down = true
	s := w.supervisor()
	s.Service = true
	ctx, stop := context.WithCancel(context.Background())
	done := w.up(ctx, s)
	stop()
	select {
	case err := <-done:
		w.ok(err)
	case <-time.After(10 * time.Second):
		t.Fatal("it waits for the server for ever")
	}
	if st, err := Last(); err != nil || !st.Ended || !st.Service {
		t.Errorf("%+v %v", st, err)
	}
}
