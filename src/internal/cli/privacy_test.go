package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestPrivacySaysWhatLeavesAndCanFail(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".gitignore": ".probaci/runs/\n", ".probaci.yml": "version: 1\nproject: shop\njobs: [{name: a, kind: test, tiers: [full], run: 'true', network: open}]\n"})
	out, code := pbc(t, dir, "privacy")
	if code != 0 || !strings.Contains(out, "job a, to any address") {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "privacy", "--strict"); code != 1 {
		t.Errorf("--strict: exit %d %s", code, out)
	}
	testutil.Write(t, dir, map[string]string{".probaci.yml": "version: 1\nproject: shop\njobs: [{name: a, kind: test, tiers: [full], run: 'true'}]\n"})
	if out, code := pbc(t, dir, "privacy", "--strict"); code != 0 {
		t.Errorf("nothing to look at: exit %d %s", code, out)
	}
}

// Without --baselines the last run stays, whatever its age.
func TestCleanCanRemoveEveryRun(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nproject: shop\njobs: [{name: a, kind: test, tiers: [full], run: 'true'}]\n"})
	id := "20260101T000000Z-0123456789"
	run := filepath.Join(dir, ".probaci", "runs", id)
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, dir, map[string]string{".probaci/runs/" + id + "/log.txt": "x", ".probaci/last": id + "\n"})
	for _, c := range []struct {
		args []string
		left bool
	}{{nil, true}, {[]string{"--baselines", "--dry-run"}, true}, {[]string{"--baselines"}, false}} {
		out, code := pbc(t, dir, append([]string{"clean", "--keep", "0", "--older-than", "0s"}, c.args...)...)
		if _, err := os.Stat(run); code != 0 || (err == nil) != c.left {
			t.Errorf("%v: exit %d, there: %v\n%s", c.args, code, err == nil, out)
		}
	}
}

func TestAPoolOfRentedServersSaysThatItCostsMoney(t *testing.T) {
	testutil.Isolate(t)
	dir := t.TempDir()
	file, err := fleet.File()
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, filepath.Dir(file), map[string]string{"runners.yml": "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\n"})
	add := []string{"runners", "pool", "add", "rented", "--on", "widgets", "--labels", "rented", "--backend", "server"}
	if out, code := pbc(t, dir, append(add, "--json")...); code != 2 || !strings.Contains(out, "is not a type of server") {
		t.Errorf("without a type: exit %d %s", code, out)
	}
	add = append(add, "--server-type", "cx33", "--server-token-from", "env:HCLOUD_TOKEN")
	if out, code := pbc(t, dir, add...); code != 0 || !strings.Contains(out, "rented servers of type cx33") || !strings.Contains(out, "costs money") {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "pool", "edit", "rented", "--server-region", "nbg1", "--json"); code != 0 || !strings.Contains(out, `"region": "nbg1"`) || !strings.Contains(out, `"type": "cx33"`) {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "runners", "pool", "edit", "rented", "--backend", "container", "--cpus", "1", "--memory", "1g", "--json"); code != 0 || strings.Contains(out, "cx33") {
		t.Errorf("back to a container: exit %d %s", code, out)
	}
}
