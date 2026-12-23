package tui

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/runner"
)

func TestATerminalWithoutUnicodeGetsPlainMarks(t *testing.T) {
	m := started(t, 100, 20)
	m.ascii = true
	m = feed(m, runner.Event{Type: runner.EventFinish, Job: "tests", Status: "pass"})
	s := plainScreen(m)
	for _, r := range s {
		if r > 126 {
			t.Fatalf("%q is not ASCII\n%s", r, s)
		}
	}
	if !strings.Contains(s, "x lint") || !strings.Contains(s, "+ tests") {
		t.Errorf("marks\n%s", s)
	}
	for _, c := range []struct {
		env  map[string]string
		goos string
		want bool
	}{
		{map[string]string{"LANG": "en_US.UTF-8"}, "linux", false},
		{map[string]string{"LANG": "en_US.UTF-8", "LC_ALL": "C"}, "linux", true},
		{map[string]string{"LC_CTYPE": "en_US.utf8"}, "linux", false},
		{map[string]string{"LANG": "C"}, "linux", true},
		{nil, "darwin", false}, // every macOS terminal shows Unicode, and few set LANG for a GUI program
		{nil, "windows", false},
		{nil, "linux", true},
	} {
		if got := plainMarks(func(k string) string { return c.env[k] }, c.goos); got != c.want {
			t.Errorf("%v on %s: %v", c.env, c.goos, got)
		}
	}
}
