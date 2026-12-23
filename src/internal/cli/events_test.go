package cli_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestEventsAreOneJSONLineEachAndTheReportStaysWhole(t *testing.T) {
	testutil.Isolate(t)
	good := testutil.Repo(t, map[string]string{".local-ci.yml": job(`echo "<hello>"`)})
	bad := testutil.Repo(t, map[string]string{".local-ci.yml": job("false")})
	for _, paths := range [][]string{{good}, {good, bad}} {
		cmd := exec.Command(bin, append([]string{"run", "--json", "--events", "--parallel-repos", "2"}, paths...)...)
		var out, events strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &events
		_ = cmd.Run() // the second project fails on purpose
		oneJSON(t, out.String())
		seen, from := map[string]int{}, map[string]bool{}
		hello := false
		for _, l := range strings.Split(strings.TrimSpace(events.String()), "\n") {
			var ev struct{ Event, Project, Text string }
			if err := json.Unmarshal([]byte(l), &ev); err != nil {
				t.Fatalf("not an event: %q", l)
			}
			seen[ev.Event]++
			from[ev.Project] = true
			hello = hello || ev.Text == "<hello>"
		}
		if seen["plan"] != len(paths) || seen["start"] < len(paths) || seen["finish"] < len(paths) || !hello || len(from) != len(paths) || from[""] != (len(paths) == 1) {
			t.Errorf("%d projects: %v from %v, output seen %v", len(paths), seen, from, hello)
		}
	}
}

func TestDoctorStrictFailsOnAWarning(t *testing.T) {
	testutil.Isolate(t)
	// matrix has no effect, which doctor warns about whatever this machine has.
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": job("true") + "matrix: [{name: arm}]\n"})
	out, code := lci(t, dir, "doctor", "--json")
	if !strings.Contains(out, `"warn"`) {
		t.Fatalf("nothing to warn about: %s", out)
	}
	if doc := oneJSON(t, out); doc["ok"] == true && code != 0 {
		t.Errorf("a warning alone is exit 0: %d", code)
	}
	if out, code := lci(t, dir, "doctor", "--json", "--strict"); code != 4 {
		t.Errorf("--strict: exit %d %s", code, out)
	}
}
