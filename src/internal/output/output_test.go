package output

import "testing"

func TestColourNeedsATerminalThatHasIt(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		tty  bool
		want bool
	}{
		{map[string]string{"TERM": "xterm-256color"}, true, true},
		{map[string]string{"TERM": "xterm-256color"}, false, false},
		{map[string]string{"TERM": "dumb"}, true, false},
		{map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, true, false},
	} {
		if got := colour(func(k string) string { return c.env[k] }, c.tty); got != c.want {
			t.Errorf("%v, terminal %v: %v", c.env, c.tty, got)
		}
	}
}
