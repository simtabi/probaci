# Commands and exit codes

Twenty commands, each with `--help`, examples and `--json`.

| Command | Does |
|---|---|
| `detect [path]` | languages, package managers, tools, services, platforms, workspaces, importable workflows |
| `init [path]` | `.local-ci.yml`, devcontainer, `.local-ci/Dockerfile`, agent docs, `.gitignore`; `--hooks`, `--agent-hooks`, `--remote-workflow`, `--force` (keeps the old file in `.local-ci/backups/`), `--no-agent-docs` |
| `run [path...]` | `--tier pre-commit\|pre-push\|full` (default pre-push), `--changed-only`, `--only-failed` (what has not passed in the last run's tier, and what failed in that run whatever its tier; with `--tier`, that tier only), `--job <name>` (repeatable; runs in any tier unless `--tier` is given; `*` stands for any text, so `gha:ci:*` is one workflow), `--staged`, `--committed` (the last commit; git, hg, svn, fossil, bzr, sl), `--max-report-bytes`, `--quiet`, `--dry-run` (list the jobs, commands, images and networks, run nothing), `--events` (each event of the run as one line of JSON on stderr: `plan`, `start`, `line`, `finish` with the status, exit code and duration); with several paths, `--parallel-repos`. It says so when it tests uncommitted changes |
| `failures [path]` | the last run's failures; `--run <id>`, `--max-report-bytes` |
| `explain <check>` | a job, kind, guardrail rule, or `tiers`, `exit-codes`, `approvals` |
| `hooks install\|uninstall [path]` | git hooks; `--manager git\|lefthook\|auto` |
| `status [path]` | configuration and last run |
| `status post [path]` | GitHub commit status for HEAD, on github.com or, with `--api-url`, on a GitHub Enterprise server; `--dry-run`, `--if-configured`, `--api-url`, `--run` |
| `verify <record.json>` | check a record's hash and signature, and whether this machine signed it |
| `vm build <template>` | `packer init` and `packer build` on `vm/packer/<template>`; `--only` |
| `vm start\|reset\|stop <name>` | lifecycle of a VM declared in the config |
| `vm list` | VMs known to installed providers and declared in the config |
| `vm incus find` | rank VMPal's Linux VMs as an Incus and Docker engine; `--vm`, `--user`, `--start` ([Incus engine VMs](incus.md)) |
| `vm incus setup` | install and turn on what the chosen VM lacks, then check SSH, the Docker context and both engines; `--alias`, `--key`, `--dry-run` |
| `serve [path...]`, or `ui` | the [web UI](web-ui.md) on 127.0.0.1; `--port`, `--addr`, `--no-open`, `--read-only` |
| `tui [path...]` | `run`, followed full screen in a terminal; `--tier`, `--job`, `--only-failed`; with several paths, `--parallel-repos`. Arrow keys choose a job, PgUp and PgDn scroll, `q` cancels or leaves. Its marks are plain ASCII in a Linux locale without UTF-8, and it refuses `TERM=dumb` |
| `version` | the version, and the system and Go release it was built with; `--version` prints the version alone |
| `mcp` | the MCP server on stdio |
| `agent-docs [path]` | the marked section in AGENTS.md and CLAUDE.md |
| `doctor [path]` | `--strict` (exit 4 on a warning too); environment checks with fixes: the container runtime and whether it is rootless, disk, tools, VMs, unpinned images, more than 50 kept runs; and what the project has: languages, version control, CI platforms, and a usual linter it does not use |
| `clean [path]` | prune runs (`--keep`, `--older-than`), `--containers`, `--caches`, `--dry-run` |
| `config path\|show\|validate [path]` | which `.local-ci.yml` applies; the configuration a run uses and its hash; schema check, exit 3 when it is not valid |
| `config migrate [file]` | `.local-ci.yml` from a `probaci.json`, `ci-local.config.json` or `flowforge.toml`; lists every setting it could not carry over or carried over with a difference. It reads that one file: settings in your home folder or in `PROBACI_*` and `FLOWFORGE_*` variables are not looked at; `--force` |
| `licenses` | the licences of the Go modules, Go itself and the web assets inside the binary |
| `schema <config\|agent-report\|run-record>` | print a published JSON Schema |
| `remote workflow\|protection\|cost` | trimmed workflow, branch ruleset, cost estimate |
| `remote logs` | the end of each failed job's log for HEAD, masked, and how many runs have not finished, on GitHub or GitLab, whichever `origin` is on; `--run`, `--lines`, `--api-url` (`https://HOST/api/v3` for GitHub Enterprise, `https://HOST/api/v4` for a GitLab server). GitLab needs `GITLAB_TOKEN` with the `read_api` scope, and gives a job's stage as its failed step |

## <a name="exit-codes"></a>Exit codes

| Code | Name | Meaning | Agent action |
|---:|---|---|---|
| 0 | `pass` | every selected check passed | done |
| 1 | `check_failed` | at least one check failed | `failures`, fix, `run --only-failed` |
| 2 | `usage` | bad flags or arguments | fix the call |
| 3 | `config_invalid` | `.local-ci.yml` missing or invalid | report to a human (the file is protected) |
| 4 | `environment` | runtime, tool, VM, network or disk problem | `doctor`, report |
| 5 | `guardrail_violation` | checks weakened or protected files changed without approval | undo the weakening |
| 6 | `timeout` | a job or the tier exceeded its budget | find the hang |
| 7 | `cancelled` | interrupted | re-run |
| 70 | `internal` | a local-ci bug | report it |

When several apply, the most serious wins: guardrail, then internal, cancelled, usage, config, environment, timeout, check failed.

---

[← Docs index](../../README.md#documentation)
