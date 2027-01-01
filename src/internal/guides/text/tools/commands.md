# Commands and exit codes

Twenty-nine commands, each with `--help`, examples and `--json`.

| Command | Does |
|---|---|
| `detect [path]` | languages, package managers, tools, services, platforms, workspaces, importable workflows |
| `setup [path]` | `init`, `hooks install`, `agent-docs` and `doctor` in one, for a new project or a new computer. What is there stays; `--no-hooks`, `--no-agent-docs` |
| `init [path]` | `.probaci.yml`, devcontainer, `.probaci/Dockerfile`, agent docs, `.gitignore`; `--hooks`, `--agent-hooks`, `--remote-workflow`, `--force` (keeps the old file in `.probaci/backups/`), `--no-agent-docs`; `--interactive` (asks instead), `--with <name>` (`semgrep-registry`, `fs-scan`, `grype`, `osv`, `workflows`: [checks that are off until you ask](../configuration.md#checks-that-are-off-until-you-ask)), `--workflow <file>` (import one that is not in the usual folder), `--env-example` (list the `PROBACI_*` settings in `.env.example`) |
| `run [path...]` | `--tier pre-commit\|pre-push\|full` (default pre-push), `--changed-only`, `--tia` (while you work: [only the tests your change can break](../configuration.md#tia); not with `--tier full`), `--only-failed` (what has not passed in the last run's tier, and what failed in that run whatever its tier; with `--tier`, that tier only; of `go test`, pytest, Vitest, Jest, Pest and PHPUnit only the tests that failed), `--job <name>` (repeatable; runs in any tier unless `--tier` is given; `*` stands for any text, so `gha:ci:*` is one workflow), `--staged`, `--committed` (the last commit; git, hg, svn, fossil, bzr, sl), `--max-report-bytes`, `--quiet`, `--dry-run` (list the jobs, commands, images and networks, run nothing), `--events` (each event of the run as one line of JSON on stderr: `plan`, `start`, `line`, `finish` with the status, exit code and duration); with several paths, `--parallel-repos`. It says so when it tests uncommitted changes. Without a path, `PROBACI_PROJECTS` names the projects. `--pull` and `--oci-runtime` choose how containers start |
| `run`, narrowed or changed | `--reviewed-only` (refuse to run, exit 2, when anything below, a variable or `.env` changes what `.probaci.yml` asks for; the hooks use it), `--skip <name>`, `--config <file>` (its `ai:` section is not used: what a run may spend is in the project's own file), `--detect` (run what `init` would write), `--skip-unavailable` (leave out jobs that need a container runtime when there is none), `--no-container`, `--profile`, `--network`, `--allow-network`. **Each makes the run partial**: it says what was changed, never counts as the last passing run and cannot be posted |
| `failures [path]` | the last run's failures; `--run <id>`, `--max-report-bytes` |
| `explain <check>` | a job, kind, guardrail rule, or `tiers`, `tia`, `hooks`, `exit-codes`, `approvals` |
| `docs [topic]` | the pages of this documentation, which are in the program |
| `logs [path]` | where each job's log of the last run is; `--self` prints probaci's log about itself, kept for 14 days, with `--lines`. It has no output of a job. `-v` on any command puts more in it |
| `vendor lint [path]` | the CI files, checked by the vendor's own program: `circleci`, `drone`, `woodpecker-cli`, `gitlab-ci-local`, `jenkins-cli`, `travis`, where installed; `--platform` |
| `vendor run [path]` | the CI jobs in the vendor's own local runner, with arguments for it after `--`. These programs run as you, outside the sandbox, and their result is not a run: no hook or status counts it. Exit 1 when one fails, 4 when it is not installed |
| `hooks install\|uninstall [path]` | git hooks for the project in `path`; `--manager git\|lefthook\|auto` |
| `status [path]` | configuration and last run |
| `status post [path]` | Commit status for HEAD on GitHub or GitLab, wherever `origin` is; `--api-url` names a server of your own; `--dry-run`, `--if-configured`, `--api-url`, `--run` |
| `notify <hook> [path]` | show the message a [webhook](../hooks.md) would get, with made-up results; `--send` sends it |
| `privacy [path]` | what probaci keeps about the project, what leaves this computer, and what to change ([Privacy and compliance](../privacy.md)); `--older-than`, and `--strict` exits 1 when there is something |
| `verify <record.json>` | check a record's hash and signature, and whether this machine signed it |
| `vm build <template>` | `packer init` and `packer build` on `vm/packer/<template>`; `--only` |
| `vm start\|reset\|stop <name>` | lifecycle of a VM declared in the config |
| `vm list` | VMs known to installed providers and declared in the config |
| `vm incus find` | rank VMPal's Linux VMs as an Incus and Docker engine; `--vm`, `--user`, `--start` ([Incus engine VMs](incus.md)) |
| `vm incus setup` | install and turn on what the chosen VM lacks, then check SSH, the Docker context and both engines; `--alias`, `--key`, `--dry-run` |
| `serve [path...]`, or `ui` | the [web UI](web-ui.md) on 127.0.0.1; `--port`, `--addr`, `--no-open`, `--read-only`, `--allow-remote`, `--allow-host` |
| `tui [path...]` | `run`, followed full screen in a terminal; `--tier`, `--job`, `--only-failed`; with several paths, `--parallel-repos`. Arrow keys choose a job, PgUp and PgDn scroll, `q` cancels or leaves. Its marks are plain ASCII in a Linux locale without UTF-8, and it refuses `TERM=dumb` |
| `version` | the version, and the system and Go release it was built with; `--version` prints the version alone |
| `mcp` | the MCP server on stdio |
| `agent-docs [path]` | the marked section in AGENTS.md and CLAUDE.md |
| `doctor [path]` | `--strict` (exit 4 on a warning too); environment checks with fixes: the container runtime and whether it is rootless, disk, tools, VMs, unpinned images, more than 50 kept runs; and what the project has: languages, version control, CI platforms, and a usual linter it does not use |
| `clean [path]` | prune runs and the temporary folders of killed ones (`--keep`, `--older-than`), `--containers`, `--caches`, `--dry-run`; `--baselines` also removes the last run and the passing ones that later runs are compared with; `--all` also removes containers of other users and of runs still going, which then fail |
| `install` | copy this program to `~/.local/bin`; `--dir`, `--system` (for every user) |
| `uninstall` | remove it again; `--dir`, `--system`, `--dry-run`, `--purge` (your settings and probaci's own log too) |
| `config path\|show\|validate [path]` | which `.probaci.yml` applies; the configuration a run uses and its hash; schema check, exit 3 when it is not valid |
| `config init\|edit\|reset\|restore` | [your own settings](../configuration.md#your-own-settings) for this machine, with copies |
| `config migrate [file]` | `.probaci.yml` from the `probaci.json` of probaci 0.1, a `ci-local.config.json` or a `flowforge.toml`; lists every setting it could not carry over or carried over with a difference. It reads that one file: what those tools kept in your home folder or read from variables is not looked at; `--force` |
| `licenses` | the licences of the Go modules, Go itself and the web assets inside the binary |
| `schema <config\|agent-report\|run-record>` | print a published JSON Schema |
| `runners connect\|connections\|disconnect` | the places [your own runners](../runners.md) serve: `connect github <OWNER/NAME>` with `--org`, `connect gitlab <GROUP/PROJECT>` with `--group`, `connect gitea\|forgejo <OWNER/NAME>` with `--org`, `connect buildkite <ORGANISATION/CLUSTER>`, `connect azure <ORGANISATION/POOL>`, `connect circleci <NAMESPACE/CLASS>` with `--runner-token-from`, `connect woodpecker <OWNER/NAME>` with `--org` and `--agent-address`; `--token-from`, `--name`, `--api-url`, `--dry-run` |
| `runners pool add\|edit\|remove`, `runners pools` | groups of equal runners; `--on`, `--backend`, `--labels`, `--min`, `--max`, `--cpus`, `--memory`, `--timeout`, `--image`, `--vm`, `--i-understand`, `--dry-run`; with `--backend vm`, the [scripts around a job](../runners.md#scripts-around-a-job), `--before-job`, `--after-job`, `--on-start`, `--on-end`; with `--backend server`, which rents a [server for each job](../servers.md#a-server-for-each-job), `--server-type`, `--server-region`, `--server-token-from`, `--server-image` |
| `runners image build [name]` | make a VM image with every runner and the tools jobs call in it, for pools with `--backend vm`; `--system ubuntu\|centos\|windows\|macos`, `--processor`, `--only`, `--languages`, `--dry-run` |
| `runners image list`, `runners image show <name>` | the images, what is in them, and the pools that use them |
| `runners image check [name]` | whether they are there, shut down and up to date; exit 1 when not |
| `runners image refresh <name>`, `runners image remove <name>` | make one anew in its place; remove one, to the Trash on a Mac (`--yes`); both `--dry-run` |
| `runners vm prepare [vm]` | put the same into a VM that you made; `--only`, `--languages`, `--show`, `--dry-run` |
| `runners import ci-vm` | make the connection and pool that ci-vm served; `--repo`, `--org`, `--on`, `--token-from`, `--dry-run` |
| `runners up` | start runners when jobs wait, until Ctrl-C; `--pool`, `--once`, `--dry-run` |
| `runners service install\|uninstall\|status` | have this computer keep `up` running, also after a restart; `--dry-run` |
| `runners down` | let running jobs finish, remove every runner, and end `up` |
| `runners drain <pool\|runner>`, `runners remove <runner>` | remove a runner after its job; `remove` leaves one with a job alone, unless `--force` (`--yes`) |
| `runners show <runner>` | its stage, job, result, times and events |
| `runners status`, `runners doctor` | whether `up` is running and what it last saw; what is missing or broken, and how to fix it |
| `runners pause <pool>`, `runners resume <pool>` | take no new jobs, and take them again |
| `runners scale <pool>` | `--min` and `--max` runners; `--max` is also the limit of the web pages |
| `runners events`, `runners logs <runner>` | what `up` did (`--last`), and what a runner printed; `--follow` goes on |
| `runners usage` | the jobs that were done, how long they took and waited, by pool and day, and what GitHub's runners would have cost; `--days` |
| `runners pins` | versions and checksums that runners are made from; `--check` compares every download served from a GitHub release and names the rest |
| `runners clean` | remove what a killed `up` left; `--dry-run` |
| `runners list [connection]` | every runner registered there, probaci's and others |
| `runners check [path]` | jobs in GitHub, Gitea and Forgejo workflows and in `.gitlab-ci.yml` that a fork could send to a runner of your own |
| `runners snippet <pool>` | a workflow job that uses a pool and keeps forks away |
| `remote workflow\|protection\|cost` | trimmed workflow (`--gitlab`: the file for GitLab), branch ruleset, cost estimate |
| `remote logs` | the end of each failed job's log for HEAD, masked, and how many runs have not finished, on GitHub or GitLab, whichever `origin` is on; child pipelines at GitLab are followed, and `notes` in the JSON names those that were not; `--run`, `--lines`, `--api-url` (`https://HOST/api/v3` for GitHub Enterprise, `https://HOST/api/v4` for a GitLab server). GitLab needs `GITLAB_TOKEN` with the `read_api` scope, and gives a job's stage as its failed step |

## <a name="exit-codes"></a>Exit codes

| Code | Name | Meaning | Agent action |
|---:|---|---|---|
| 0 | `pass` | every selected check passed | done |
| 1 | `check_failed` | at least one check failed | `failures`, fix, `run --only-failed` |
| 2 | `usage` | bad flags or arguments | fix the call |
| 3 | `config_invalid` | `.probaci.yml` missing or invalid | report to a human (the file is protected) |
| 4 | `environment` | runtime, tool, VM, network or disk problem | `doctor`, report |
| 5 | `guardrail_violation` | checks weakened or protected files changed without approval | undo the weakening |
| 6 | `timeout` | a job or the tier exceeded its budget | find the hang |
| 7 | `cancelled` | interrupted | re-run |
| 70 | `internal` | a probaci bug | report it |

When several apply, the most serious wins: guardrail, then internal, cancelled, usage, config, environment, timeout, check failed.

---

[← Docs index](../../README.md#documentation)
