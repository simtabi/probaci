package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func feed(m model, msgs ...tea.Msg) model {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	return m
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

func started(t *testing.T, w, h int) model {
	t.Helper()
	return feed(model{project: "shop", tier: "pre-push", cancel: func() {}}, tea.WindowSizeMsg{Width: w, Height: h},
		runner.Event{Type: runner.EventPlan, Jobs: []string{"lint", "tests"}},
		runner.Event{Type: runner.EventStart, Job: "lint"},
		runner.Event{Type: runner.EventLine, Job: "lint", Text: "from lint"},
		runner.Event{Type: runner.EventStart, Job: "tests"},
		runner.Event{Type: runner.EventLine, Job: "tests", Text: "from tests"},
		runner.Event{Type: runner.EventFinish, Job: "lint", Status: report.StatusFail, Reason: "exit 1"})
}

func plainScreen(m model) string { return report.StripANSI(m.render()) }

func TestTheScreenFollowsTheRun(t *testing.T) {
	m := started(t, 100, 20)
	s := plainScreen(m)
	for _, want := range []string{"shop pre-push", "lint fail", "tests running", "lint from lint", "tests from tests", "1 of 2 done", "q cancel"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
	m = feed(m, Result{Report: &report.AgentReport{Summary: "0 passed, 1 failed"}, Code: exitcode.CheckFailed})
	if s := plainScreen(m); !strings.Contains(s, "0 passed, 1 failed in") || !strings.Contains(s, "q quit") {
		t.Errorf("the end is not shown\n%s", s)
	}
	m = feed(m, Result{Err: errors.New("bad \x1b[31mconfig")})
	if s := plainScreen(m); !strings.Contains(s, "no result: bad config") {
		t.Errorf("the error is not shown\n%s", s)
	}
}

func TestChoosingAJobShowsItsOutput(t *testing.T) {
	m := feed(started(t, 100, 20), key("down"))
	if s := plainScreen(m); !strings.Contains(s, ">✗ lint") || !strings.Contains(s, "from lint") || strings.Contains(s, "from tests") {
		t.Errorf("lint\n%s", s)
	}
	if s := plainScreen(feed(m, key("up"), key("up"))); strings.Contains(s, "from lint") || !strings.Contains(s, "from tests") {
		t.Errorf("up from the first goes to the last\n%s", s)
	}
	if s := plainScreen(feed(m, key("down"), key("down"))); !strings.Contains(s, "> ") || !strings.Contains(s, "from tests") || !strings.Contains(s, "from lint") {
		t.Errorf("down from the last goes to all output\n%s", s)
	}
	empty := feed(model{cancel: func() {}}, tea.WindowSizeMsg{Width: 80, Height: 10}, key("down"), key("up"), key("pgup"))
	if empty.chosen != 0 || empty.back != 0 {
		t.Errorf("before there are jobs: %d %d", empty.chosen, empty.back)
	}
}

func TestScrollingKeepsItsPlace(t *testing.T) {
	m := started(t, 80, 14) // ten rows of output
	add := func(m model, from, to int) model {
		for i := from; i <= to; i++ {
			m = feed(m, runner.Event{Type: runner.EventLine, Job: "tests", Text: fmt.Sprintf("line-%03d", i)})
		}
		return m
	}
	m = add(m, 1, 50)
	if s := plainScreen(m); !strings.Contains(s, "line-050") || strings.Contains(s, "line-040") {
		t.Errorf("the end is not shown\n%s", s)
	}
	m = add(feed(m, key("pgup")), 51, 55)
	if s := plainScreen(m); !strings.Contains(s, "line-040") || strings.Contains(s, "line-041") {
		t.Errorf("new output moved the page\n%s", s)
	}
	for range 20 {
		m = feed(m, key("pgup"))
	}
	if s := plainScreen(m); !strings.Contains(s, "from lint") {
		t.Errorf("the start is not reached\n%s", s)
	}
	for range 20 {
		m = feed(m, key("pgdown"))
	}
	if s := plainScreen(m); !strings.Contains(s, "line-055") {
		t.Errorf("the end is not reached again\n%s", s)
	}
	m = add(m, 1, maxLines+10)
	if len(m.lines) > maxLines {
		t.Errorf("%d lines are kept", len(m.lines))
	}
}

func TestTheScreenNeverOutgrowsTheTerminal(t *testing.T) {
	for _, size := range [][2]int{{100, 20}, {80, 24}, {40, 10}, {20, 6}, {10, 4}, {1, 1}} {
		m := started(t, size[0], max(size[1], 5))
		for i := range 40 {
			m = feed(m, runner.Event{Type: runner.EventLine, Job: "tests", Text: strings.Repeat("wide\t漢字 ", 30) + fmt.Sprint(i)})
		}
		s := m.render()
		if w, h := lipgloss.Width(s), lipgloss.Height(s); size[0] >= 20 && w > size[0] || h > max(size[1], 5) {
			t.Errorf("%v gives %d by %d", size, w, h)
		}
	}
	if (model{}).render() != "" {
		t.Error("something is drawn before the size is known")
	}
}

func TestLeavingCancelsAndWaits(t *testing.T) {
	for _, k := range []string{"q", "ctrl+c"} {
		cancelled := 0
		m := started(t, 80, 20)
		m.cancel = func() { cancelled++ }
		next, cmd := m.Update(key(k))
		if cancelled != 1 || cmd != nil {
			t.Fatalf("%s: cancelled %d times, left at once: %v", k, cancelled, cmd != nil)
		}
		if s := plainScreen(next.(model)); !strings.Contains(s, "cancelling") {
			t.Errorf("%s says nothing\n%s", k, s)
		}
		if _, cmd = next.Update(Result{}); cmd == nil {
			t.Errorf("%s: still open after the run stopped", k)
		}
	}
	// A signal ends the run without a key: nobody is there to press one.
	if _, cmd := started(t, 80, 20).Update(Result{Code: exitcode.Cancelled}); cmd == nil {
		t.Error("still open after a signal stopped the run")
	}
	done := feed(started(t, 80, 20), Result{Report: &report.AgentReport{}})
	done.cancel = func() { t.Error("a finished run was cancelled") }
	if _, cmd := done.Update(key("q")); cmd == nil {
		t.Error("q does not leave a finished run")
	}
}

// The events of a real run draw a whole screen.
func TestARealRun(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nrunner: {isolation: host}\nguardrails: {base_branch: main}\njobs:\n  - {name: hello, kind: custom, tiers: [pre-push], run: echo hi there}\n"})
	m := feed(model{project: "p", tier: "pre-push", cancel: func() {}}, tea.WindowSizeMsg{Width: 100, Height: 20})
	rep, code, err := app.Run(context.Background(), app.RunInput{Path: dir, Tier: "pre-push"}, func(ev runner.Event) { m = feed(m, ev) })
	m = feed(m, Result{Report: rep, Code: code, Err: err})
	if s := plainScreen(m); code != 0 || !strings.Contains(s, "hello pass") || !strings.Contains(s, "hi there") || !strings.Contains(s, rep.Summary) {
		t.Errorf("exit %d %v\n%s", code, err, s)
	}
	if _, err := os.Stat(filepath.Join(dir, ".probaci", "runs")); err != nil {
		t.Error(err)
	}
}

// Someone reads the start of a long output while the oldest lines are thrown away.
func TestReadingTheStartOfALongOutputStaysPossible(t *testing.T) {
	m := started(t, 80, 14)
	for i := range maxLines - 10 {
		m.observe(runner.Event{Type: runner.EventLine, Job: "tests", Text: fmt.Sprintf("line-%04d", i)})
	}
	m.back = len(m.shown()) - m.height()
	for i := range 100 {
		m.observe(runner.Event{Type: runner.EventLine, Job: "tests", Text: fmt.Sprintf("later-%04d", i)})
	}
	before := plainScreen(m)
	if !strings.Contains(before, "line-0") {
		t.Errorf("nothing is shown\n%s", before)
	}
	if after := plainScreen(feed(m, key("pgdown"))); after == before {
		t.Error("PgDn does nothing")
	}
}

func TestASignalEndsTheFinishedScreen(t *testing.T) {
	ctx, signal := context.WithCancel(t.Context())
	defer signal()
	in, keys := io.Pipe() // nobody presses a key
	defer func() { _ = keys.Close() }()
	over, left := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(left)
		_, _ = show(ctx, Look{}, "x", "full", func(context.Context, func(runner.Event)) Result {
			close(over)
			return Result{Report: &report.AgentReport{}}
		}, tea.WithInput(in), tea.WithOutput(io.Discard))
	}()
	<-over
	select {
	case <-left:
		t.Fatal("it did not wait for a key")
	case <-time.After(300 * time.Millisecond):
	}
	signal()
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Error("still open")
	}
}
