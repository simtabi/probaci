package fleet_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/fleet"
)

func TestTheSettingsOfCIVMBecomeAPool(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config")
	pool, notes, err := fleet.FromCIVM(file)
	if err != nil || pool.VM != "ci-runner-golden" || pool.CPUs != 4 || pool.Memory != "8g" || pool.Timeout != "3h" || !slices.Contains(pool.Labels, "ci-vm") || len(notes) == 0 {
		t.Errorf("ci-vm's defaults: %+v %v %v", pool, notes, err)
	}
	for _, c := range []struct{ text, timeout, refused string }{
		{"# mine\ncpus = 6\n memory=12 # GB\nlabels = self-hosted,team-a\nvm = my vm\ntimeout = 1d", "22h0m0s", ""}, // a clone of a VM lasts no longer
		{"timeout = 2h", "2h", ""},
		{"mode = both", "", `mode is "both"`},
		{"disk = big", "", `disk is "big"`},
		{"poll = often", "", `poll is "often"`},
		{"timeout = 5400", "1h30m0s", ""},
		{"timeout = soon", "", "not a time"},
		{"cpus = many", "", "not a number"},
		{"group = 3", "", "runner group 3"},
		{"colour = red", "", `:1: ci-vm has no setting "colour"`},
		{"\ncpus 6", "", ":2: expected key = value"},
	} {
		if err := os.WriteFile(file, []byte(c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		pool, notes, err := fleet.FromCIVM(file)
		if c.refused != "" {
			if err == nil || !strings.Contains(err.Error(), c.refused) {
				t.Errorf("%q: %v", c.text, err)
			}
			continue
		}
		if err != nil || pool.Timeout != c.timeout {
			t.Errorf("%q: %+v %v", c.text, pool, err)
		}
		if said := strings.Join(notes, " "); (c.timeout == "22h0m0s") != strings.Contains(said, "22h") {
			t.Errorf("%q: %s", c.text, said)
		}
		if strings.Contains(c.text, "cpus") && (pool.CPUs != 6 || pool.Memory != "12g" || pool.VM != "my vm" || !slices.Equal(pool.Labels, []string{"self-hosted", "team-a"})) {
			t.Errorf("%+v", pool)
		}
	}
}
