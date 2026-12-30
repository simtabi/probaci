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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
			t.Parallel()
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
		t.Parallel()
		dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg})
		testutil.Write(t, dir, map[string]string{"a_test.go": strings.Repeat("// filler\n", 250_000) + "// " + marker + "\n"})
		if n := check(t, dir); n[guard.RuleSkipAdded] != 1 {
			t.Errorf("violations: %v", n)
		}
	})
}

// git replace can stand one commit in for another, base included.
func TestReplacedCommitsAreIgnored(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// A squash merge gives the whole pull request to its author, so a person's
// approval commit on a bot's pull request arrives on the base branch as the bot's.
func TestSquashingABotsPullRequestLosesThePersonsApproval(t *testing.T) {
	t.Parallel()
	pinned := func(v string) string {
		return "version: 1\njobs:\n  - {name: t, kind: audit, tiers: [pre-commit], run: 'tool@" + v + "'}\n"
	}
	const bot, botMail = "dependabot[bot]", "49699333+dependabot[bot]@users.noreply.github.com"
	dir := testutil.Repo(t, map[string]string{config.FileName: pinned("v1")})
	testutil.Git(t, dir, "switch", "-q", "-c", "bump")
	testutil.Write(t, dir, map[string]string{config.FileName: pinned("v2")})
	testutil.GitAs(t, dir, bot, botMail, "commit", "-qam", "bump")
	testutil.Write(t, dir, map[string]string{approvalsFile: approvalFor(dir, guard.RuleConfigWeakened, config.FileName)})
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-q", "-m", "approve")
	if v := unapproved(t, dir, testutil.Git(t, dir, "rev-parse", "main")); len(v) != 0 {
		t.Fatalf("on the pull request: %+v", v)
	}
	testutil.Git(t, dir, "switch", "-q", "main")
	testutil.Git(t, dir, "merge", "-q", "--squash", "bump")
	testutil.GitAs(t, dir, "GitHub", "noreply@github.com", "commit", "-q", "-m", "bump (#1)", "--author="+bot+" <"+botMail+">")
	res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
	if err != nil {
		t.Fatal(err)
	}
	// The file is the bot's now, and nothing on main needs it.
	if len(res.Violations) != 0 || res.Approvals != 0 {
		t.Fatalf("after the squash: %d, %+v", res.Approvals, res.Violations)
	}
	// It still lifts nothing: a later weakening it names is refused, and says why.
	testutil.Write(t, dir, map[string]string{config.FileName: pinned("v3")})
	if n := check(t, dir); n[guard.RuleApprovalInvalid] != 1 || n[guard.RuleConfigWeakened] != 1 {
		t.Errorf("a weakening beside a bot's approvals file: %v", n)
	}
}

// With nothing to lift, a change to the approvals file is still judged.
func TestABotCannotChangeTheApprovalsFile(t *testing.T) {
	t.Parallel()
	for name, commit := range map[string]func(dir string){
		"committed": func(dir string) {
			testutil.Git(t, dir, "add", "-A")
			testutil.GitAs(t, dir, "dependabot[bot]", "1+dependabot[bot]@users.noreply.github.com", "commit", "-q", "-m", "x")
		},
		"not committed": func(string) {},
	} {
		for _, before := range []map[string]string{{}, {approvalsFile: "approvals: []\n"}} {
			before[config.FileName] = layoutCfg
			dir := testutil.Repo(t, before)
			testutil.Git(t, dir, "switch", "-q", "-c", "feat")
			testutil.Write(t, dir, map[string]string{approvalsFile: "approvals: [] # more\n"})
			commit(dir)
			if n := check(t, dir); n[guard.RuleApprovalInvalid] != 1 {
				t.Errorf("%s, %d files before: %v", name, len(before), n)
			}
		}
	}
}
