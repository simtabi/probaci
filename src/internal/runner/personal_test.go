package runner_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// The job fails for a number of a person, writes it nowhere, and keeps to the regions and
// the files that the configuration names.
func TestPersonalDataJob(t *testing.T) {
	testutil.Isolate(t)
	number := fmt.Sprintf("%d-%d-%d", 100+os.Getpid()%500, 41, 5000+os.Getpid()%4000)
	repo := testutil.Repo(t, map[string]string{"data/people.txt": "ssn: " + number + "\n", "README.md": "x\n"})
	for name, c := range map[string]struct {
		set     *config.PersonalData
		changed bool
		want    string
	}{
		"everything":     {nil, true, "fail"},
		"another region": {&config.PersonalData{Regions: []string{"EU"}}, false, "pass"},
		"left out":       {&config.PersonalData{Exclude: []string{"data/**"}}, true, "pass"},
		"other left out": {&config.PersonalData{Regions: []string{"US"}, Exclude: []string{"docs/**"}}, false, "fail"},
	} {
		cfg := &config.Config{Personal: c.set, Jobs: []config.Job{{Name: "personal-data", Kind: "custom", Builtin: "personal-data", Tiers: []string{"full"}}}}
		req := plan.Request{Tier: "full", ChangedOnly: c.changed, Changed: []string{"data/people.txt", "README.md"}}
		res, err := runner.Run(context.Background(), runner.Options{Root: repo, Config: cfg, Request: req})
		if err != nil {
			t.Fatal(err)
		}
		if req.Changed[0] != "data/people.txt" || req.Changed[1] != "README.md" {
			t.Errorf("%s: the list of changed files was changed: %q", name, req.Changed)
		}
		i := slices.IndexFunc(res.Record.Jobs, func(j report.JobResult) bool { return j.Name == "personal-data" })
		if i < 0 || res.Record.Jobs[i].Status != c.want {
			t.Fatalf("%s: %+v", name, res.Record.Jobs)
		}
		j := res.Record.Jobs[i]
		if c.want == "fail" && (len(j.Failures) != 1 || j.Failures[0].File != "data/people.txt" || j.Failures[0].Line != 1 || j.Failures[0].Rule != "us-ssn") {
			t.Errorf("%s: %+v", name, j.Failures)
		}
	}
	read := 0
	err := filepath.WalkDir(filepath.Join(repo, ".probaci", "runs"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, "people.txt") {
			return err
		}
		b, err := os.ReadFile(p)
		if strings.Contains(string(b), number) {
			t.Errorf("the number is in %s", p)
		}
		read++
		return err
	})
	if err != nil || read < 8 {
		t.Errorf("%d files of the runs read: %v", read, err)
	}
}
