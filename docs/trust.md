# Trust after push

Reviewers need to know a local run really passed, for this exact commit, under the agreed rules.

## The commit status

```sh
local-ci status post            # after a passing pre-push run on a clean tree
local-ci status post --dry-run --json
```

posts `local-ci/pre-push` (`remote.status_context`) = `success` on HEAD, with a description carrying the first eight characters of the config hash, the image digest (a hash over every image reference the run used) and the record hash. `--json` prints the full values. It refuses unless the run passed, was a whole pre-push or full tier (not `--job`, `--changed-only` or `--only-failed`), ran on a clean tree at that commit, and its record hash verifies. Anyone can check a record:

```sh
local-ci verify .local-ci/runs/<id>/record.json
```

Records are signed with an ed25519 key kept in the user's config directory (`~/Library/Application Support/local-ci` on macOS, `~/.config/local-ci` on Linux), outside every project, so a sandboxed agent that sees only the project cannot sign one. The token comes from `GITHUB_TOKEN`/`GH_TOKEN` or `gh auth token`; it needs commit-status write access.

## Bypasses are visible

The pre-push git hook (`local-ci hooks install`) runs the pre-push tier and blocks a failing push, then posts the status. `git push --no-verify` skips the hook, so no status is posted, and the trimmed workflow fails the pull request for the missing status.

## The trimmed remote workflow

```sh
local-ci remote workflow > .github/workflows/local-ci-verify.yml   # or: local-ci init --remote-workflow
```

One Linux job, 10-minute timeout, first-party actions only, cancelled when superseded, skipped for drafts:

1. the `local-ci/pre-push` status exists and is `success` for the PR head;
2. a secret scan of the changed files;
3. a guardrail re-check: skip, focus and suppression markers added in the diff, and a warning when `.local-ci.yml` changed;
4. `remote.quick_test`, a fast test subset.

## Branch protection

```sh
local-ci remote protection > ruleset.json
gh api -X POST repos/{owner}/{repo}/rulesets --input ruleset.json
```

The ruleset requires a pull request with one approval (zero for a solo maintainer), resolved conversations, the `local-ci/pre-push` status and the `verify` job, and blocks force-pushes and deletion. Rulesets need a public repository or a paid plan for private ones. Make `.local-ci.yml`, `.local-ci/**` and test directories CODEOWNERS-owned by a person.

## Cost

`local-ci remote cost` models a private web project: 20 pull requests per developer per month, 4 pushes each; a full hosted pipeline of 12 Linux, 6 macOS and 6 Windows minutes per push, against the 2-minute Linux verify job. Prices checked 2026-11-04 (Linux $0.006, Windows $0.010, macOS $0.062 per minute; each account or organisation gets one monthly allowance, Free $12, Team $18):

| Team | Minutes/month without | Billed $ without | Minutes/month with | Billed $ with |
|---|---:|---:|---:|---:|
| solo | 1920 | 28.32 | 160 | 0.00 |
| 10-person | 19200 | 385.20 | 1600 | 0.00 |
| 50-person | 96000 | 1998.00 | 8000 | 30.00 |

Public repositories run standard hosted runners free, so there the saving is time, not money. Self-hosted runners are free today; GitHub postponed (not cancelled) a $0.002/minute platform fee and has set no new date. The local machine's own cost (power, wear, a Parallels or VMware licence for VM jobs) is not in the table.

---

[← Docs index](../README.md#documentation)
