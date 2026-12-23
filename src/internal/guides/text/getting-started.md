# Getting started

Two two-minute starts: one for a person at a terminal, one for an agent.

## For humans

```sh
cd ~/code/shop
local-ci detect                    # what local-ci sees: ecosystems, tools, services, workspaces
local-ci init --hooks              # .local-ci.yml, devcontainer, agent docs, git hooks
local-ci doctor                    # runtime, VMs, disk, licences, tools
local-ci run --tier pre-commit     # fast: changed files only
local-ci run --tier pre-push       # the gate a push must pass
```

Read `.local-ci.yml` once: it is generated, but every field is yours to change. Commit it. From now on `git commit` runs the pre-commit tier on staged files and `git push` runs pre-push and blocks on failure.

When something fails:

```sh
local-ci failures                  # file:line, test or rule, message, log paths
local-ci explain go:test           # what the job checks and how to satisfy it
local-ci run --only-failed         # re-run just what failed
```

## For agents

Add the MCP server once:

```sh
claude mcp add local-ci -- local-ci mcp
```

or call the CLI with `--json`. The contract:

1. After editing, call `run` with `tier: pre-commit` (CLI: `local-ci run --tier pre-commit --json`).
2. Before saying the task is done, call `run` with `tier: pre-push`.
3. Branch on `exit_code`: 0 done; 1 read `failures`, fix, `run` with `only_failed: true`; 3 report the config error to the human; 4 call `doctor` and report; 5 undo the weakening named in `guardrails`; 6 find the hang; 7 the run was cancelled, so run it again; 2 or 70 report the message to the human.
4. Never edit `.local-ci.yml`, recordings or `.local-ci/approvals.yml`, and never skip, delete or loosen a test. Guardrails exit 5 when you do, and only a person can approve it.

A compact report looks like this (capped at 4,000 bytes; `--max-report-bytes` raises it):

```json
{
  "status": "fail", "exit_code": 1, "exit_name": "check_failed", "run_id": "20261104T101500Z-a1b2c3", "tier": "pre-push",
  "summary": "8 passed, 1 failed of 9 jobs; 127 tests",
  "failures": [{"job": "test", "check": "test", "file": "calc_test.go", "line": 7, "test": "example.com/goapp/TestAdd",
                "message": "Add(2, 3) = -1, want 5", "next": "local-ci run --only-failed"}],
  "record": "/code/shop/.local-ci/runs/20261104T101500Z-a1b2c3/record.json",
  "logs": ["/code/shop/.local-ci/runs/20261104T101500Z-a1b2c3/jobs/test/log.txt"],
  "next": ["fix the failures above", "local-ci run --only-failed", "local-ci explain <job>"]
}
```

`local-ci agent-docs` writes these rules into `AGENTS.md` and `CLAUDE.md`; `local-ci init --agent-hooks` adds hooks so Claude Code, Codex and Cursor run the tiers automatically (see [agents](agents.md)).

---

[← Docs index](../README.md#documentation)
