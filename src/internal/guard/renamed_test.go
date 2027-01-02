package guard

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// A project changes to the new configuration name in one commit. That commit is judged
// by the configuration under the old name, or it could loosen anything unseen.
func TestRenamingTheConfigurationDoesNotHideAWeakening(t *testing.T) {
	t.Parallel()
	const before = `version: 1
project: x
guardrails: {base_branch: trunk, max_test_drop: 0}
jobs:
  - {name: test, kind: test, tiers: [pre-push], run: "true"}
  - {name: lint, kind: lint, tiers: [pre-push], run: "true"}
`
	weaker := strings.Replace(before, "  - {name: lint, kind: lint, tiers: [pre-push], run: \"true\"}\n", "", 1)
	for name, tc := range map[string]struct {
		after string
		want  string
	}{
		"same":   {before, ""},
		"weaker": {weaker, "job lint removed"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := testutil.Repo(t, map[string]string{config.OldFileName: before})
			testutil.Git(t, dir, "checkout", "-q", "-b", "trunk")
			testutil.Git(t, dir, "checkout", "-q", "-b", "rename")
			testutil.Git(t, dir, "rm", "-q", config.OldFileName)
			testutil.Write(t, dir, map[string]string{config.FileName: tc.after})
			testutil.Git(t, dir, "add", "-A")
			testutil.Git(t, dir, "commit", "-q", "-m", "rename")
			cfg, err := config.Parse([]byte(tc.after), config.FileName)
			if err != nil {
				t.Fatal(err)
			}
			base := ResolveBase(dir, cfg)
			if base.Commit == "" || base.Rules.BaseBranch != "trunk" {
				t.Fatalf("base = %+v", base)
			}
			res, err := Check(Input{Root: dir, Config: cfg, Base: base.Commit})
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, v := range res.Violations {
				got += v.Rule + ": " + v.Message + "\n"
			}
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("want %q, got %q", tc.want, got)
			}
			if _, ok := rulesAt(dir, base.Commit); !ok {
				t.Error("the rules under the old name were not read")
			}
		})
	}
}
