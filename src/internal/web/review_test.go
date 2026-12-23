package web

import (
	"net"
	"slices"
	"testing"
	"time"

	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
)

// A job whose needs did not pass finishes without ever starting.
func TestAJobThatNeverStartedTookNoTime(t *testing.T) {
	run := &liveRun{Jobs: []liveJob{{Job: "b", Status: "pending"}}}
	l := &live{run: run}
	l.observe(run, runner.Event{Type: runner.EventFinish, Job: "b", Status: report.StatusSkipped, Time: time.Now()})
	if got := run.Jobs[0].Elapsed(); got != 0 {
		t.Errorf("%d ms", got)
	}
}

// Browsers leave :80 out of the Host header.
func TestHostsOnTheUsualPort(t *testing.T) {
	loop := net.IPv4(127, 0, 0, 1)
	if got := allowedHosts(&net.TCPAddr{IP: loop, Port: 80}, nil); !slices.Contains(got, "127.0.0.1") || !slices.Contains(got, "localhost") || !slices.Contains(got, "[::1]") {
		t.Errorf("%v", got)
	}
	if got := allowedHosts(&net.TCPAddr{IP: loop, Port: 81}, nil); slices.Contains(got, "127.0.0.1") {
		t.Errorf("%v", got)
	}
}
