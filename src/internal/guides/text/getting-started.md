# Getting started

Two two-minute starts: one for a person at a terminal, one for an agent.

## For humans

```sh
cd ~/code/shop
probaci setup                     # configuration, git hooks, agent docs, and what is missing here
probaci run --tier pre-commit     # fast: changed files only
probaci run --tia                 # while working: only the tests your change can break
probaci run --tier pre-push       # the gate a push must pass
```

`setup` does what `init`, `hooks install`, `agent-docs` and `doctor` do one by one, and `probaci detect` shows what it found.

Read `.probaci.yml` once: it is generated, but every field is yours to change. Commit it. From now on `git commit` runs the pre-commit tier on staged files and `git push` runs pre-push and blocks on failure.

When something fails:

```sh
probaci failures                  # file:line, test or rule, message, log paths
probaci explain go:test           # what the job checks and how to satisfy it
probaci run --only-failed         # re-run just what failed, down to the test
```

## For agents

Add the MCP server once:

```sh
claude mcp add probaci -- probaci mcp
```

or call the CLI with `--json`. The contract:

1. After editing, call `run` with `tier: pre-commit` (CLI: `probaci run --tier pre-commit --json`).
2. Before saying the task is done, call `run` with `tier: pre-push`.
3. Branch on `exit_code`: 0 done; 1 read `failures`, fix, `run` with `only_failed: true`; 3 report the config error to the human; 4 call `doctor` and report; 5 undo the weakening named in `guardrails`; 6 find the hang; 7 the run was cancelled, so run it again; 2 or 70 report the message to the human.
4. Never edit `.probaci.yml`, recordings or `.probaci/approvals.yml`, and never skip, delete or loosen a test. Guardrails exit 5 when you do, and only a person can approve it.

A compact report looks like this (capped at 4,000 bytes; `--max-report-bytes` raises it):

```json
{
  "status": "fail", "exit_code": 1, "exit_name": "check_failed", "run_id": "20261104T101500Z-a1b2c3d4e5", "tier": "pre-push",
  "summary": "8 passed, 1 failed of 9 jobs; 127 tests",
  "failures": [{"job": "test", "check": "test", "file": "calc_test.go", "line": 7, "test": "example.com/goapp/TestAdd",
                "message": "Add(2, 3) = -1, want 5", "next": "probaci run --only-failed"}],
  "record": "/code/shop/.probaci/runs/20261104T101500Z-a1b2c3d4e5/record.json",
  "logs": ["/code/shop/.probaci/runs/20261104T101500Z-a1b2c3d4e5/jobs/test/log.txt"],
  "next": ["fix the failures above", "probaci run --only-failed", "probaci explain <job>"]
}
```

`probaci agent-docs` writes these rules into `AGENTS.md` and `CLAUDE.md`; `probaci init --agent-hooks` adds hooks so Claude Code, Codex and Cursor run the tiers automatically (see [agents](agents.md)).

---

[← Docs index](../README.md#documentation)
