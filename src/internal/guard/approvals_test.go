package guard_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const approvalsFile = ".probaci/approvals.yml"

func approvalFor(dir, rule, file string) string {
	return fmt.Sprintf("approvals:\n  - path: %s\n    rule: %q\n    sha256: %s\n    reason: planned\n    by: Test Human\n", file, rule, guard.FileHash(dir, file))
}

func unapproved(t *testing.T, dir, base string) []report.Violation {
	t.Helper()
	res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir), Base: base})
	if err != nil {
		t.Fatal(err)
	}
	return guard.Unapproved(res.Violations)
}

// The person's commit is what counts, so the content must come from that commit.
func TestApprovalsAreReadFromTheCommit(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "a_test.go": "package a\n", approvalsFile: "approvals: []\n"})
	testutil.Write(t, dir, map[string]string{"a_test.go": "package a\n// " + skipCall + "\n"})
	testutil.Git(t, dir, "update-index", "--skip-worktree", approvalsFile)
	testutil.Write(t, dir, map[string]string{approvalsFile: approvalFor(dir, "*", "a_test.go")})
	res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Approvals != 0 || len(guard.Unapproved(res.Violations)) < 2 {
		t.Errorf("a forged approval applied: %d, %+v", res.Approvals, res.Violations)
	}
}

// The documented entry names a path, which must not read as a new exclusion.
func TestApprovingInABranchIsNotItselfAViolation(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "src/legacy/importer_test.go": "package a\n"})
	base := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Git(t, dir, "switch", "-q", "-c", "feat")
	testutil.Git(t, dir, "rm", "-q", "src/legacy/importer_test.go")
	testutil.Write(t, dir, map[string]string{approvalsFile: approvalFor(dir, guard.RuleTestDeleted, "src/legacy/importer_test.go")})
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "drop the importer")
	if v := unapproved(t, dir, base); len(v) != 0 {
		t.Errorf("an approved change still fails: %+v", v)
	}
	// Naming a lint config as the approvals file must not exempt that config.
	testutil.Write(t, dir, map[string]string{
		config.FileName: "version: 1\nproject: demo\ncoverage: {min: 80}\nguardrails: {approvals_file: .golangci.yml}\njobs:\n  - {name: t, kind: test, tiers: [pre-commit], run: 'true'}\n",
		".golangci.yml": "exclude:\n  - legacy/*\n",
	})
	n := 0
	for _, v := range unapproved(t, dir, base) {
		if v.Rule == guard.RuleIgnoreWidened && v.File == ".golangci.yml" {
			n++
		}
	}
	if n == 0 {
		t.Error("a new exclusion hid behind approvals_file")
	}
}

func TestAnAgentCannotCommitAnApprovalInAPersonsName(t *testing.T) {
	testutil.Isolate(t)
	cfg := layoutCfg + "guardrails: {agent_identities: [agent@example.test]}\n"
	dir := testutil.Repo(t, map[string]string{config.FileName: cfg, "a_test.go": "package a\n"})
	base := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Write(t, dir, map[string]string{"a_test.go": "package a\n// " + skipCall + "\n"})
	testutil.Write(t, dir, map[string]string{approvalsFile: approvalFor(dir, "*", "a_test.go")})
	testutil.Git(t, dir, "add", "-A")
	testutil.GitAs(t, dir, "Agent", "agent@example.test", "commit", "-q", "-m", "x", "--author=Dana <dana@example.test>")
	found := false
	for _, v := range unapproved(t, dir, base) {
		found = found || v.Rule == guard.RuleApprovalInvalid
	}
	if !found {
		t.Error("an approval committed by an agent identity was accepted")
	}
}

// Attributes and unusual lines change how git prints a diff, not what changed.
func TestDiffRulesSeeContentGitWouldHide(t *testing.T) {
	marker := "t." + "Skip()"
	for name, c := range map[string]struct{ attrs, line string }{
		"no diff attribute": {"*_test.go -diff\n", "// " + marker},
		"plus plus line":    {"", "++x // " + marker},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Isolate(t)
			dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "a_test.go": "package a\n"})
			if err := os.MkdirAll(filepath.Join(dir, ".git", "info"), 0o755); err != nil {
				t.Fatal(err)
			}
			testutil.Write(t, dir, map[string]string{".git/info/attributes": c.attrs, "a_test.go": "package a\n" + c.line + "\n"})
			if n := check(t, dir); n[guard.RuleSkipAdded] != 1 {
				t.Errorf("violations: %v", n)
			}
		})
	}
	t.Run("large new file", func(t *testing.T) {
		testutil.Isolate(t)
		dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg})
		testutil.Write(t, dir, map[string]string{"a_test.go": strings.Repeat("// filler\n", 250_000) + "// " + marker + "\n"})
		if n := check(t, dir); n[guard.RuleSkipAdded] != 1 {
			t.Errorf("violations: %v", n)
		}
	})
}

// git replace can stand one commit in for another, base included.
func TestReplacedCommitsAreIgnored(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "a_test.go": "package a\n"})
	base := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Write(t, dir, map[string]string{"a_test.go": "package a\n// " + skipCall + "\n"})
	testutil.Git(t, dir, "commit", "-qam", "weaken")
	testutil.Git(t, dir, "replace", base, "HEAD")
	if v := unapproved(t, dir, base); len(v) == 0 {
		t.Error("a replaced base hid the change")
	}
}

// The MCP server checks several runs at once. Run with -race.
func TestGlobsAndSchemaAreSafeInParallel(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			if !guard.GlobMatch(fmt.Sprintf("dir%d/**", i), fmt.Sprintf("dir%d/x.go", i)) {
				t.Error("no match")
			}
			if _, err := config.Parse([]byte(layoutCfg), "x"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

// Nobody has to list the agents that say who they are.
func TestAKnownAgentCannotApprove(t *testing.T) {
	testutil.Isolate(t)
	for _, who := range [][2]string{{"Claude", "noreply@anthropic.com"}, {"copilot-swe-agent[bot]", "1+Copilot@users.noreply.github.com"}, {"Cursor Agent", "cursoragent@cursor.com"}, {"Dana", "dana@example.test"}} {
		dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "a_test.go": "package a\n"})
		base := testutil.Git(t, dir, "rev-parse", "HEAD")
		testutil.Write(t, dir, map[string]string{"a_test.go": "package a\n// " + skipCall + "\n"})
		testutil.Write(t, dir, map[string]string{approvalsFile: approvalFor(dir, "*", "a_test.go")})
		testutil.Git(t, dir, "add", "-A")
		testutil.GitAs(t, dir, who[0], who[1], "commit", "-q", "-m", "x")
		refused := false
		for _, v := range unapproved(t, dir, base) {
			refused = refused || v.Rule == guard.RuleApprovalInvalid
		}
		if refused != (who[0] != "Dana") {
			t.Errorf("%s: refused %v", who[0], refused)
		}
	}
}
