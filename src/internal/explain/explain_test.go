package explain_test

import (
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/explain"
	"github.com/simtabi/probaci/src/internal/guard"
)

func TestEveryRuleAndKindIsExplained(t *testing.T) {
	topics := []string{guard.RuleConfigWeakened, guard.RuleTestDeleted, guard.RuleTestsRemoved, guard.RuleSkipAdded, guard.RuleFocusAdded, guard.RuleLintDisable, guard.RuleThreshold, guard.RuleIgnoreWidened, guard.RuleSnapshotDeleted, guard.RuleRecordingEdited, guard.RuleTestCountDrop, guard.RuleTestsMissing, guard.RulePaidEgress, guard.RuleApprovalInvalid, guard.RuleHiddenEdit,
		"format", "lint", "typecheck", "secrets", "test", "integration", "build", "audit", "license", "image-scan", "sbom", "coverage", "guardrail", "e2e", "perf", "migration", "eval", "golden", "install", "egress", "sast", "versions", "commitlint", "personal-data", "exit-codes", "tiers", "approvals", "tia", "hooks"}
	for _, tp := range topics {
		e, ok := explain.Lookup(tp, nil)
		if !ok || e.What == "" || (tp != "exit-codes" && len(e.Fix) == 0) {
			t.Errorf("%s is not fully explained: %+v", tp, e)
		}
	}
	e, ok := explain.Lookup("api:test", &config.Config{Jobs: []config.Job{{Name: "api:test", Kind: "test", Run: "go test ./..."}}})
	if !ok || e.Job == nil || e.Job.Run != "go test ./..." {
		t.Fatal("job lookup")
	}
	if e, _ := explain.Lookup("exit-codes", nil); len(e.Fix) < 9 {
		t.Fatal("exit codes table incomplete")
	}
}
