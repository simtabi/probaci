package cli

import "testing"

func TestABrowserOpensOnlyForAPerson(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		tty  bool
		goos string
		want bool
	}{
		{"mac", nil, true, "darwin", true},
		{"no terminal", nil, false, "darwin", false},
		{"ci", map[string]string{"CI": "true"}, true, "darwin", false},
		{"asked not to", map[string]string{"LOCAL_CI_NO_BROWSER": "1"}, true, "windows", false},
		{"linux, no desktop", nil, true, "linux", false},
		{"linux", map[string]string{"DISPLAY": ":0"}, true, "linux", true},
		{"wayland", map[string]string{"WAYLAND_DISPLAY": "w"}, true, "linux", true},
	} {
		if got := browserAllowed(func(k string) string { return c.env[k] }, c.tty, c.goos); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
