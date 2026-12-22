# Guardrails

An agent under pressure to pass will be tempted to make the checks easier instead of the code correct. Guardrails detect that and exit with code 5.

## What they compare

The working tree against the merge base of `guardrails.base_branch` (on the base branch itself, against HEAD), file by file, plus the executed tests against the last passing run of the same tier. Guardrails run in every tier and in every narrowed run: `--job`, `--changed-only` and `--only-failed` never skip them.

## Rules

| Rule | Fires when |
|---|---|
| `config-weakened` | `.local-ci.yml` loses a job or a tier, changes a job's command, raises retries, widens network, adds path filters to an unfiltered job, lowers or drops the coverage threshold, removes a protected path or agent identity, raises `max_test_drop`, relaxes egress, turns on `ai.record`, enables or raises eval caps, or moves to host isolation |
| `test-file-deleted` | a test file is deleted |
| `tests-removed` | a test file has fewer test declarations |
| `skip-marker-added` | a skip, xfail, todo or ignore marker is added to test code |
| `focus-marker-added` | `.only`, `fit`, `fdescribe` or similar is added |
| `lint-disable-added` | a suppression comment is added anywhere (`eslint-disable`, `//nolint`, `# noqa`, `@ts-ignore`, `@phpstan-ignore`, `#[allow(...)]`, `rubocop:disable`, `# nosec`, coverage ignores, ...) |
| `threshold-lowered` | a numeric minimum in a protected config goes down (`fail_under`, coverage thresholds, phpstan `level`) or a maximum goes up |
| `ignore-widened` | an exclusion is added to a protected lint, format, coverage or scanner config |
| `snapshot-deleted` | a snapshot file or snapshot entries are removed |
| `recording-edited` | a recorded API response is modified |
| `test-count-dropped`, `tests-not-executed` | fewer tests ran than in the last passing run, or named tests stopped running |
| `paid-api-egress` | a job tried to reach a paid API host |
| `hidden-edit` | a tracked file is marked `assume-unchanged` or `skip-worktree` in the git index, which hides edits to it. Files a sparse checkout leaves out do not count |
| `approval-invalid` | the approvals file is uncommitted, committed by an agent identity, or unsigned when signatures are required |

Files under `testdata/` are fixtures and are not scanned for markers. Markdown and other prose files are not scanned.

## Approving a legitimate change

Some weakenings are right (a feature is removed, so are its tests). A person adds an entry to `.local-ci/approvals.yml` and commits it:

```yaml
approvals:
  - path: src/legacy/importer_test.go
    rule: test-file-deleted
    sha256: deleted              # the file's sha256, or "deleted"
    reason: importer removed in #142
    by: Dana Reviewer
  - path: .local-ci.yml
    rule: config-weakened
    sha256: 3b1f...e9            # sha256 of the approved file content
    reason: e2e moved to the full tier
    by: Dana Reviewer
  - rule: test-count-dropped
    base: 9f2c4e1...             # the base commit this applies to
    reason: removed importer tests
    by: Dana Reviewer
```

An approval applies only to the exact content it names, so a later edit needs a new approval. It counts only when the file is committed, neither the author nor the committer of its last commit is in `guardrails.agent_identities`, and, with `require_signed_approvals`, that commit verifies. The content is read from that commit, not from disk. For the two test-count rules, `base` is the fork point from the base branch, or the current commit on the base branch itself. A commit's names are free text, so an agent that commits under a person's name can still write an approval: only `require_signed_approvals`, with a key the agent cannot use, prevents that.

## The evidence

The run record carries the config hash and the sorted list of executed tests, so a reviewer can see what ran. The JSON Schema forbids anything outside the documented fields, and no CLI flag or MCP field relaxes a guardrail.

---

[← Docs index](../README.md#documentation)
