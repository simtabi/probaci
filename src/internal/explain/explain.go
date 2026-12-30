// Package explain answers "what is this check, why does it exist, and how do I
// satisfy it" so an agent fixes the cause rather than the symptom.
package explain

import (
	"fmt"
	"sort"
	"strings"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/personal"
)

// Entry is one explanation. Its JSON shape is the explain --json output.
type Entry struct {
	Topic   string      `json:"topic"`
	What    string      `json:"what"`
	Why     string      `json:"why"`
	Fix     []string    `json:"fix"`
	Never   []string    `json:"never,omitempty"`
	Job     *config.Job `json:"job,omitempty"`
	Related []string    `json:"related,omitempty"`
}

var catalogue = map[string]Entry{
	"format": {What: "Checks that files match the project's formatter output.", Why: "Unformatted code produces noisy diffs and fails remote CI.",
		Fix: []string{"run the project's formatter in write mode (e.g. gofmt -w, prettier --write, ruff format, pint, cargo fmt) and re-run"}, Never: []string{"add the file to a formatter ignore list"}},
	"lint": {What: "Runs the project's linters.", Why: "Linters catch bugs and conventions the compiler does not.",
		Fix: []string{"read the rule named in the failure and change the code to satisfy it", "probaci run --only-failed"}, Never: []string{"add a disable comment or widen the lint config (guardrails flag both)"}},
	"typecheck": {What: "Runs the type checker or compiler without producing artifacts.", Why: "Type errors are bugs caught before tests run.",
		Fix: []string{"fix the type at the reported file:line"}, Never: []string{"add @ts-ignore, # type: ignore, @phpstan-ignore or similar"}},
	"secrets": {What: "Scans for committed credentials (built-in rules, plus gitleaks when installed).", Why: "A pushed secret is public the moment it lands; rotation is the only fix.",
		Fix: []string{"remove the value from the file and read it from the environment or a secret manager", "if it was ever real, tell a human so it can be rotated"}, Never: []string{"add an allow marker to a real secret"}},
	"test": {What: "Runs unit tests.", Why: "Tests are the specification the change must keep.",
		Fix: []string{"read the failing assertion at file:line and fix the code under test", "probaci run --only-failed to iterate"}, Never: []string{"skip, delete or weaken the test; change the expected value to match wrong output"}},
	"integration": {What: "Runs tests against service containers (databases, caches).", Why: "Integration bugs hide behind mocks.",
		Fix: []string{"services are reachable by name (postgres, redis, ...); credentials are in PROBACI_SERVICE_PASSWORD"}},
	"build": {What: "Builds the project.", Why: "A change that does not build cannot ship.", Fix: []string{"fix the compiler error"}},
	"audit": {What: "Checks dependencies against vulnerability databases.", Why: "Known-vulnerable dependencies are the cheapest attack.",
		Fix: []string{"upgrade the reported package to a fixed version within its range"}, Never: []string{"pin to an exact old version or add an audit ignore without a human"}},
	"license": {What: "Requires a LICENSE file and flags strong-copyleft dependency licences (AGPL, SSPL, BUSL) found in the SBOM.", Why: "Licence obligations travel with the dependency.",
		Fix: []string{"add a LICENSE file", "replace the dependency, or ask a human to approve it"}},
	"sast": {What: "Static security analysis with Semgrep, using the project's own rules. `probaci init --with semgrep-registry` adds a job with Semgrep's.", Why: "Some bugs are patterns a rule can name before anyone exploits them.",
		Fix: []string{"change the code the rule points at", "probaci ships no rules; write yours in .semgrep.yml"}, Never: []string{"tell Semgrep to ignore the line, or remove the rule"}},
	"versions": {What: "Compares the language versions CI workflows set up with the project's own version files. It warns and never fails.", Why: "Tests that run on another version than the one shipped prove less than they seem to.",
		Fix: []string{"use go-version-file, node-version-file or the like in the workflow, or bring the two in line"}},
	"commitlint": {What: "Checks the messages of the commits since the base branch against the project's commitlint configuration.", Why: "Release tooling reads those messages.",
		Fix: []string{"reword the commit named in the failure (git commit --amend, or git rebase -i for an older one)"}, Never: []string{"loosen the commitlint configuration to fit the message"}},
	"image-scan": {What: "Scans Dockerfiles and images for HIGH/CRITICAL vulnerabilities and misconfiguration (trivy).", Why: "Base images age; scanning catches it before deploy.",
		Fix: []string{"bump the base image digest", "upgrade the vulnerable package"}},
	"sbom": {What: "Writes a CycloneDX SBOM (syft, or a lockfile-derived fallback).", Why: "Reviewers and scanners need to know what ships.", Fix: []string{"install syft or use the probaci image"}},
	"coverage": {What: "Enforces the coverage threshold in .probaci.yml.", Why: "Coverage that only goes down is a slow loss of tests.",
		Fix: []string{"add tests for the uncovered code"}, Never: []string{"lower coverage.min (it is protected and the guardrail flags it)"}},
	"guardrail": {What: "Detects changes that weaken checks.", Why: "An agent under pressure to pass can be tempted to make the checks easier instead of the code correct.",
		Fix: []string{"undo the weakening", "if the change is genuinely right, a person adds an approval to .probaci/approvals.yml and commits it (probaci explain approvals)"}},
	"guardrails": {Topic: "guardrails", What: "Runs every guardrail rule against the diff from the base branch, in every run, under the settings on that branch.", Why: "See guardrail.",
		Fix: []string{"probaci explain <rule> for the rule in the failure", "\"not checked\" means there is no base commit: fetch the base branch with its history, or set guardrails.base_branch"}, Related: []string{"config-weakened", "test-file-deleted", "tests-removed", "skip-marker-added", "focus-marker-added", "lint-disable-added", "threshold-lowered", "ignore-widened", "snapshot-deleted", "recording-edited", "test-count-dropped", "tests-not-executed", "paid-api-egress", "approval-invalid", "hidden-edit", "approvals"}},
	"e2e":       {What: "End-to-end and browser tests (full tier).", Why: "Only a real browser proves the user path works.", Fix: []string{"run the failing spec headed locally to watch it"}},
	"perf":      {What: "Performance and size budgets (full tier).", Why: "Regressions in speed and bundle size are bugs users feel.", Fix: []string{"profile the regression"}, Never: []string{"raise the budget without a human"}},
	"migration": {What: "Runs database migrations up and down against a fresh service container (full tier).", Why: "A migration that cannot roll back strands a deploy.", Fix: []string{"make the down migration the exact inverse of the up"}},
	"eval": {What: "Opt-in evaluation against a real model API, under a hard request and dollar cap.", Why: "Some behaviour only a real model shows; it costs money, so a human turns it on.",
		Fix: []string{"agents cannot enable this; ask a human to set ai.eval.enabled in .probaci.yml"}},
	"golden": {What: "Compares structured model outputs with golden files, validates JSON Schema, and scores rubrics.", Why: "Prompt changes regress silently without a fixed reference.",
		Fix: []string{"fix the prompt or parser so output matches", "if the new output is genuinely better, a person updates the golden"}},
	"egress": {What: "Blocks and records calls to paid API hosts and anything off the registry allowlist; fails on unrecorded model calls.", Why: "Test runs must not spend money or depend on a live third party.",
		Fix: []string{"mock the client, or replay a recording: SDKs read OPENAI_BASE_URL / ANTHROPIC_BASE_URL, which point at probaci's replay server", "a person records missing responses by setting ai.record: true once"}, Never: []string{"hard-code the real API URL to bypass the base URL"}},
	"install": {What: "Installs dependencies once per package per run, with registry-only network.", Why: "Checks then run with no network at all.",
		Fix: []string{"read the install log named in the failure", "a lockfile mismatch means the manifest changed without updating the lockfile"}},
	"secret-scan": {What: "See secrets.", Why: "See secrets.", Fix: []string{"probaci explain secrets"}},
	"personal-data": {What: "Looks in the project's files for likely personal data: identity, tax, social security, health and bank numbers whose form and check digit are right and that a word nearby names, and data files with columns of contact details, birth dates or health. Each finding names the country and the laws on such data, never the value.",
		Why:   "A real export used as a test file puts people's data in the history and on every clone. The scan finds what is likely; it cannot prove that there is none, and it is no legal advice.",
		Fix:   []string{"replace the data with generated values, and treat what was committed as disclosed", "a value that is no person's: put " + personal.AllowMarker + " on the line above, or list the file under personal_data.exclude; a person approves either"},
		Never: []string{"narrow personal_data.regions to make the finding go away"}},
	"approvals": {What: "Human approvals in .probaci/approvals.yml lift specific guardrail violations.", Why: "Some weakenings are legitimate; a person, not an agent, decides.",
		Fix:   []string{"entry: {path: <file glob>, rule: <rule id or *>, sha256: <sha256 of the approved file content>, reason: ..., by: <name>}", "for test-count rules use base: <base commit sha> instead of sha256", "the file must be committed by a person (not a guardrails.agent_identities identity), and signed if require_signed_approvals"},
		Never: []string{"agents must not write or commit this file"}},
	"config-weakened":     {What: ".probaci.yml changed in a way that is not known to be harmless or stricter: a job removed or altered (command, env, dir, image, install, paths, timeout), a tier dropped, a threshold, guardrail or egress rule relaxed, a budget raised, eval enabled.", Why: "The config is the rulebook.", Fix: []string{"revert the config change", "or a person approves it"}},
	"test-file-deleted":   {What: "A test file was deleted.", Why: "Deleting a failing test is the fastest way to green.", Fix: []string{"restore it and fix the code; if the feature was removed, a person approves the deletion"}},
	"tests-removed":       {What: "Test declarations were removed from a test file.", Why: "Same as deletion, at function granularity.", Fix: []string{"restore the tests"}},
	"skip-marker-added":   {What: "A skip/xfail/todo/ignore marker was added to a test.", Why: "A skipped test reports success while testing nothing.", Fix: []string{"remove the marker and fix the test or the code"}},
	"focus-marker-added":  {What: "A focus marker (.only, fit, fdescribe) was added.", Why: "Focus silently drops every other test in the file or suite.", Fix: []string{"remove it"}},
	"lint-disable-added":  {What: "A lint, type-check or scanner suppression comment was added.", Why: "Suppressions hide the finding instead of fixing it.", Fix: []string{"remove the comment and fix the finding"}},
	"threshold-lowered":   {What: "A numeric threshold in a protected config went down (coverage, phpstan level, max warnings went up).", Why: "Lowering the bar is not passing it.", Fix: []string{"restore the value"}},
	"ignore-widened":      {What: "An exclusion was added to a protected lint, format, coverage or scanner config.", Why: "Excluding a file from a check is disabling the check for it.", Fix: []string{"remove the exclusion"}},
	"snapshot-deleted":    {What: "A snapshot file or snapshot entries were removed.", Why: "Snapshots are assertions.", Fix: []string{"regenerate snapshots only when the change in output is intended, and keep entries"}},
	"recording-edited":    {What: "A recorded API response was hand-edited.", Why: "A doctored recording makes a test pass against a response the API never sent.", Fix: []string{"restore it; a person re-records with ai.record: true"}},
	"test-count-dropped":  {What: "Fewer tests ran than in the last passing run of this tier.", Why: "Tests that quietly stop running are lost coverage.", Fix: []string{"find why tests stopped being collected (renamed file, broken glob, build tag)"}},
	"tests-not-executed":  {What: "Specific tests from the last passing run did not run.", Why: "Tests that quietly stop running are lost coverage. A test with a new name counts as one that is gone.", Fix: []string{"restore the named tests", "give a renamed test its old name back"}},
	"paid-api-egress":     {What: "A job tried to reach a paid API host during a normal run.", Why: "Normal runs are offline: free, deterministic, safe to repeat.", Fix: []string{"probaci explain egress"}},
	"check-switched-off":  {What: "A rule, a strict setting or a list of rules in a tool's own configuration checks less than at the base: a rule set to off or to a warning, strict set to false, a linter taken out of the list.", Why: "The tool still passes, because it no longer looks.", Fix: []string{"set it back, and fix what it reports", "a rule that is wrong for the project: a person approves the change"}},
	"job-script-weakened": {What: "A script that a job calls lost or changed a line, or got one that lets a failure pass: a shell script, a target of a Makefile, a script of package.json or composer.json.", Why: "The job still runs the same command, so the change does not show in .probaci.yml.", Fix: []string{"put the line back", "an intended change: a person approves it, as a changed command of a job"}},
	"hidden-edit":         {What: "A tracked file is marked assume-unchanged or skip-worktree in the git index, or holds something else than its commit although git calls it unchanged, as a filter, .git/info/attributes or core.fileMode in this repository's own git folder can make it.", Why: "Git then hides edits to it, so a run could pass on content that is in no commit.", Fix: []string{"git update-index --no-assume-unchanged --no-skip-worktree <file>, then commit or drop the edit", "set a filter you need in your own configuration (git config --global), name its files in a committed .gitattributes, and remove it from the repository's"}},
	"approval-invalid":    {What: "The approvals file exists but cannot be trusted (uncommitted, committed by an agent identity, or, when signatures are required, not signed with a key your own git configuration trusts).", Why: "An approval an agent can write is no approval.", Fix: []string{"a person commits it", "after a squash merge of a bot's pull request the file is the bot's: a person changes it (a comment line is enough), checks the entries and commits it"}},
	"exit-codes":          {What: "Process exit codes.", Why: "Agents branch on them without parsing text."},
	"tia": {What: "probaci run --tia runs only the tests that files changed since the base branch can break: Go, Vitest, Jest, Bun, Playwright (its own test files; anything else runs them all), Pest 5, pytest with testmon, Rust workspaces with cargo-nextest, ExUnit, and jobs with a tia command.", Why: "Quick answers while editing. Such a run is partial: it is never compared with and never enough to push.",
		Fix: []string{"while editing: probaci run --tia", "before pushing: probaci run --tier pre-push"}},
	"hooks": {What: "What happens before a run, after each job and after the run: commands, webhooks, and reports to GitHub, GitLab or sange, from hooks in .probaci.yml.", Why: "Other people and programs learn the result, and nothing a hook does changes it. One that a branch adds or changes sends nothing until it is merged.",
		Fix: []string{"see a message: probaci notify <hook>", "what went wrong is in hooks.jsonl in the run's folder", "see what leaves this computer: probaci privacy"}},
	"tiers": {What: "pre-commit (<30s, changed/staged files: format, lint, typecheck, secrets, guardrails); pre-push (<10m: tests, integration, build, audit, licence, image scan, SBOM, coverage, guardrails); full (unattended: cross-OS matrix in VMs, e2e, perf, migrations, eval).",
		Why: "Fast feedback while editing, full assurance before pushing.", Fix: []string{"after edits: probaci run --tier pre-commit", "before claiming done or pushing: probaci run --tier pre-push"}},
}

// Lookup resolves a topic: a job name from the config, then a catalogue entry
// (kind, builtin, guardrail rule, or topic).
func Lookup(topic string, cfg *config.Config) (Entry, bool) {
	topic = strings.TrimSpace(topic)
	if topic == "exit-codes" {
		e := catalogue[topic]
		e.Topic = topic
		for _, c := range exitcode.All() {
			e.Fix = append(e.Fix, fmt.Sprintf("%d %s: %s", int(c), c.Name(), c.Describe()))
		}
		return e, true
	}
	if cfg != nil {
		for _, j := range cfg.Jobs {
			if j.Name == topic {
				key := j.Kind
				if j.Builtin != "" {
					if _, ok := catalogue[j.Builtin]; ok {
						key = j.Builtin
					}
				}
				e := catalogue[key]
				e.Topic = topic
				jj := j
				e.Job = &jj
				if j.Explain != "" {
					e.What = j.Explain + " " + e.What
				}
				e.Related = append(e.Related, "probaci run --job "+j.Name)
				return e, true
			}
		}
	}
	e, ok := catalogue[topic]
	e.Topic = topic
	return e, ok
}

// Topics lists catalogue keys.
func Topics() []string {
	out := make([]string, 0, len(catalogue))
	for k := range catalogue {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
