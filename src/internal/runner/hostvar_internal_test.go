package runner

import "testing"

// Windows calls PATH "Path": without it a job there finds no tool.
func TestAJobOnTheHostSeesTheVariablesItNeeds(t *testing.T) {
	for _, c := range []struct {
		name          string
		unix, windows string
	}{
		{"PATH", "PATH", "PATH"},
		{"Path", "", "PATH"},
		{"SYSTEMROOT", "", "SystemRoot"},
		{"LocalAppData", "", "LOCALAPPDATA"},
		{"USERPROFILE", "", "USERPROFILE"},
		{"GITHUB_TOKEN", "", ""},
		{"", "", ""},
	} {
		if got := hostVar(c.name, false); got != c.unix {
			t.Errorf("%q: %q, want %q", c.name, got, c.unix)
		}
		if got := hostVar(c.name, true); got != c.windows {
			t.Errorf("%q on Windows: %q, want %q", c.name, got, c.windows)
		}
	}
}
