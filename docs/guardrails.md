# Guardrails

An agent under pressure to pass will be tempted to make the checks easier instead of the code correct. Guardrails detect that and exit with code 5.

```mermaid
flowchart TD
  change["Your change"] --> compare["Compare with the commit<br/>it forked from"]
  last["Last passing run"] --> compare
  compare --> weaker{"Is a check weaker<br/>than before?"}
  weaker -->|no| pass["Goes on"]
  weaker -->|yes| approved{"Did a person approve<br/>exactly this?"}
  approved -->|yes| pass
  approved -->|no| stop["Exit 5"]
```

## What they compare

The working tree against the commit it forked from the base branch, file by file, plus the executed tests against the last passing run of the same tier. The fork point is the merge base with `origin/<base branch>`, or with the local branch when origin has none. On the base branch itself that covers commits you have not pushed; with no origin copy it is HEAD, so only uncommitted edits are compared.

Guardrails run in every run, even when the config declares no `guardrails` job or leaves it out of a tier. `--job`, `--changed-only` and `--only-failed` never skip them.

### The change does not set its own rules

The settings under `guardrails` are read from the fork point, not from the change being checked, and `base_branch` from the config on the default branch (origin's default, else `main` or `master`). A change to these settings therefore takes effect once it is merged. Until the first `.probaci.yml` is merged, the working one is used.

### When there is nothing to compare with

Outside git, before the first commit, or when the base branch is missing or shares no history (a shallow clone), the rules cannot run. The `pre-push` and `full` tiers then fail with exit 4, because they can be posted as a commit status. `pre-commit` reports the job as skipped, `not checked`, with the reason.

## Rules

| Rule | Fires when |
|---|---|
| `config-weakened` | `.probaci.yml` changes in any way not known to be harmless or stricter (see below) |
| `test-file-deleted` | a test file is deleted |
| `tests-removed` | a test file has fewer test declarations |
| `skip-marker-added` | a skip, xfail, todo or ignore marker is added to test code |
| `focus-marker-added` | `.only`, `fit`, `fdescribe` or similar is added |
| `lint-disable-added` | a suppression comment is added anywhere (`eslint-disable`, `//nolint`, `# noqa`, `@ts-ignore`, `@phpstan-ignore`, `#[allow(...)]`, `rubocop:disable`, `# nosec`, `# ruff: noqa`, `//lint:ignore`, `stylelint-disable`, coverage ignores, ...) |
| `threshold-lowered` | a numeric minimum in a protected config goes down or is removed (`fail_under`, `minMsi`, coverage thresholds, codecov `target`, phpstan `level`) or a maximum goes up (`max-warnings`, `max-statements`, `threshold` in `codecov.yml` and `clippy.toml`; ESLint's `max-lines: [error, 300]` and `complexity`, RuboCop's `Max`; in `.golangci.yml` the `max-*`, `threshold`, `lines`, `statements`, `min-complexity` and `line-length` limits) |
| `check-switched-off` | a tool's own configuration checks less: a rule set to `off` or down to a warning (ESLint, Biome, Oxlint, stylelint, commitlint, golangci-lint, Dart, Cargo lints), a strict switch turned off (`strict = false` for mypy, TypeScript's `strict`, PHPStan's `check…`), a cop with `Enabled: false`, a linter or preset taken out of `select`, `enable`, `extends` or `includes`, or such a setting removed. A new file counts when the project's root has one of the same name |
| `job-script-weakened` | a script that a job calls lost or changed a line, or got one that lets a failure pass (`\|\| true`, `exit 0`, `set +e`): shell and PowerShell scripts, targets of a Makefile or justfile with the targets they need, scripts of `package.json` and `composer.json`, and what those call in turn, five deep. Lines that only add a command do not count, nor does a script that a job only gives to shellcheck or shfmt |
| `ignore-widened` | an exclusion is added to a protected lint, format, coverage or scanner config, an entry of a list below such a key among them. The steps and schedules of a workflow in `.github/workflows/` are not exclusions, unless a line has a word such as `exclude` |
| `snapshot-deleted` | a snapshot file or snapshot entries are removed |
| `recording-edited` | a recorded API response is modified |
| `test-count-dropped`, `tests-not-executed` | fewer tests ran than in the last passing run, or named tests stopped running |
| `paid-api-egress` | a job tried to reach a paid API host |
| `hidden-edit` | a tracked file is marked `assume-unchanged` or `skip-worktree` in the git index, or holds something else than its commit although git calls it unchanged, as a `filter`, `.git/info/attributes`, `core.fileMode`, `core.autocrlf` or a changed index in the repository's own git folder can make it. probaci compares without any of those. A file with a `working-tree-encoding` other than UTF-8, UTF-16 or UTF-32 has to be what git would write, apart from how its lines end. Lines may end as in the commit or as git would write them; other line endings count, also where `text=auto` makes git call the file unchanged, because a shell reads such a script differently. Submodules, which no run copies, and files a sparse checkout leaves out, which a run takes from the git index, do not count, nor do files that are the commit's own bytes, Git LFS and filters of your global configuration that a committed `.gitattributes` names |
| `approval-invalid` | the approvals file is uncommitted, committed by an agent identity, or unsigned when signatures are required, and the change touches the file or has a finding to approve |

### What counts as weakening the config

Every setting is compared with the one at the fork point, with defaults filled in, and a difference is a violation unless it is on this list:

- a new job, a job added to a tier, fewer retries, a narrower network, a shorter timeout or budget, wider or no `paths`;
- a job's `tool` or `explain`, the project name, `runner.runtime`, `cpus`, `memory` and `parallel`, or `runner.workspace: isolated`;
- a higher coverage minimum, a lower `max_test_drop`, more protected paths, agent identities or markers, required signatures;
- a smaller registry allowlist, more paid hosts, stricter `ai.egress`, `ai.mode: offline`, lower eval caps.

So a new image version, an `env` value or a changed `install` needs an approval, because each can change what a check really does. A script that a job calls is compared too, by the rule `job-script-weakened`. Programs in other languages than the shell are not, because a job that runs one may well be testing it.

Files under `testdata/` are fixtures and are not scanned for markers, nor are Markdown and other prose files. One marker is looked for in every file: `allow-secret` on or above something that looks like a credential.

## Approving a legitimate change

Some weakenings are right (a feature is removed, so are its tests). A person adds an entry to `.probaci/approvals.yml` and commits it:

```yaml
approvals:
  - path: src/legacy/importer_test.go
    rule: test-file-deleted
    sha256: deleted              # the file's sha256, or "deleted"
    reason: importer removed in #142
    by: Dana Reviewer
  - path: .probaci.yml
    rule: config-weakened
    sha256: 3b1f...e9            # sha256 of the approved file content
    reason: e2e moved to the full tier
    by: Dana Reviewer
  - rule: test-count-dropped
    base: 9f2c4e1...             # the base commit this applies to
    reason: removed importer tests
    by: Dana Reviewer
```

An approval applies only to the exact content it names, so a later edit needs a new approval. It counts only when the file is committed, neither the author nor the committer of its last commit is a GitHub bot, a coding agent under its own address (Claude, Cursor, OpenHands) or in `guardrails.agent_identities`, and, with `require_signed_approvals`, that commit is signed with a key you trust fully. Which keys and which program, only your own git configuration says: while the repository's has any `gpg.*` setting, no signature counts. The content is read from that commit, not from disk. For the two test-count rules, `base` is the fork point from the base branch, as recorded in `base_commit` in the run record. A commit's names are free text, so an agent that commits under a person's name can still write an approval: only `require_signed_approvals`, with a key the agent cannot use, prevents that.

A file that does not count approves nothing. It fails the run with `approval-invalid` when there is a finding it could lift, or when it is not what the fork point holds, committed and clean. So a file the base branch already has, and that nothing needs, does not fail every later run.

### Squash merges and bot pull requests

A squash merge gives the whole pull request to its author. Squash a bot's pull request that carries your approval commit and the base branch records the file as the bot's: your approval no longer counts there, and the next change that needs one fails with `approval-invalid`. To keep it, merge that pull request with a merge commit, or move the bot's change into a pull request of your own. To repair it afterwards, change the file (a comment line is enough), check that every entry is one you approve, and commit it yourself.

## The evidence

The run record carries the config hash and the sorted list of executed tests, so a reviewer can see what ran. The JSON Schema forbids anything outside the documented fields, and no CLI flag or MCP field relaxes a guardrail.

---

[← Docs index](../README.md#documentation)
