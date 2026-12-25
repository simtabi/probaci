# Agents

Every design choice in probaci starts from one question: can an agent call it non-interactively, understand the result in a few tokens, fix the problem and re-run, without being able to cheat?

## The contract

- Every command takes `--json` and prints exactly one JSON document on stdout; diagnostics go to stderr.
- Nothing prompts, pages or needs a TTY, except `tui`, `config edit` and `init --interactive`, which are for people. When stdout is not a terminal there is no colour and no spinner; `NO_COLOR` is honoured.
- Exit codes are stable public API ([table](tools/commands.md#exit-codes)).
- The compact report ([schema](schema/agent-report.schema.json)) gives, per failure: job, check, file, line, rule or test, message, up to a few log lines, and a next command. It is capped at 4,000 bytes by default (`--max-report-bytes`); when it shrinks, log excerpts go first, then whole failures, and `omitted_failures` plus the record path say where the rest is.

## MCP server

```sh
claude mcp add probaci -- probaci mcp
```

`probaci mcp` speaks MCP over stdio using the official Go SDK, in the version `src/go.mod` names. Tools:

| Tool | Input | Output |
|---|---|---|
| `detect` | `path` | the `detect --json` document |
| `run` | `path`, `tier`, `jobs`, `changed_only`, `only_failed`, `staged`, `committed`, `max_report_bytes` | the compact report |
| `failures` | `path`, `run_id`, `max_report_bytes` | the compact report of a past run |
| `explain` | `path`, `topic` | what, why, fix, never |
| `status` | `path` | configuration and last run |
| `doctor` | `path` | environment checks with fixes |

Schemas are inferred from the same Go types the CLI prints, so they cannot drift. `run` sends a progress notification after each job and stops (killing processes, removing containers) when the client cancels. No tool takes a field that changes tiers, guardrails or limits.

## Agent docs

`probaci agent-docs` writes a section between `<!-- probaci:begin ... -->` and `<!-- probaci:end -->` into `AGENTS.md` and `CLAUDE.md`: which tier to run when, how to read failures, and that pushing without a passing pre-push run is not allowed. Nothing outside the markers is changed; an unmatched marker is an error, not a guess. Both files get the section because Claude Code reads `AGENTS.md` only when there is no `CLAUDE.md`, while Codex and Cursor read `AGENTS.md`.

## Hooks

`probaci init --agent-hooks` writes:

| Agent | File | Events |
|---|---|---|
| Claude Code | `.claude/settings.json` (merged; existing hooks kept) | `PostToolUse` on `Edit\|Write\|MultiEdit` runs pre-commit; `Stop` runs pre-push |
| Codex CLI | `.codex/hooks.json` (same shape as Claude Code's) | `PostToolUse`, `Stop` |
| Cursor | `.cursor/hooks.json` (`version: 1`, camelCase events) and `.cursor/rules/probaci.mdc` | `afterFileEdit`, `stop` |

Each hook calls `probaci hook <agent> <event>`, which reads the event JSON on stdin, runs the tier and, on failure, exits 2 with the compact report on stderr. Exit 2 is the documented blocking status for all three: Claude Code shows stderr to the model after `PostToolUse` and keeps working on `Stop`; Codex continues on `Stop`; Cursor treats 2 as deny. After three consecutive blocked stops the hook lets the agent stop so a person can look, and the pre-push git hook still blocks the push.

Unverified: the Codex `PostToolUse` matcher names its edit tools as `apply_patch|edit|write`; Codex documents matchers as regexes but the tool names were not confirmed. Codex also requires project hooks to be trusted with `/hooks` before they run.

---

[← Docs index](../README.md#documentation)
