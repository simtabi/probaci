# Troubleshooting

Start with `probaci doctor`; every failing check has a fix line.

| Symptom | Cause and fix |
|---|---|
| Exit 3, `no .probaci.yml found` | run `probaci init` in the project root |
| Exit 3, `schema: /jobs/2/tiers/0: ...` | the field named in the message is invalid; `probaci schema config` prints the schema |
| Exit 4, `no container runtime found` | install a runtime, start it, or set `runner.isolation: host` inside the probaci image |
| Exit 4, `could not start the container` | the image could not be pulled or the daemon refused a flag; the job log has the runtime's message |
| Exit 4, `lets this address download no more images` | Docker Hub limits downloads without an account. Wait, run `docker login`, or name a mirror: `runner: {registry_mirror: mirror.gcr.io}` uses the one Google runs. probaci names its images by digest, so a mirror cannot hand over another one |
| Exit 4, `tool not found` | the job's `tool:` or command is missing from its image; set `image:` to a variant that has it |
| Exit 4, `network unreachable` | a job allowed network could not reach it: proxy, DNS or certificates; on macOS inside some sandboxes Go programs cannot verify TLS certificates |
| Exit 4, `not checked: no commit shared with the base branch` | fetch the base branch with its history, or set `guardrails.base_branch` to the branch changes merge into |
| `push refused` | the pre-push hook allows only the checked-out commit with no uncommitted changes; check that commit out, and commit or stash the rest |
| `GitLab answered 403: … insufficient_scope` | give `GITLAB_TOKEN` a token with the `api` scope; `read_api` can only read logs |
| `was not signed by this machine's key` | run the tier on this machine, then `probaci status post` |
| `nothing was sent: this hook … is not the same` | a [hook](hooks.md) that sends works once its change is merged into the base branch |
| Exit 5 | a guardrail tripped; `probaci failures` names the rule, `probaci explain <rule>` says what to do |
| Exit 5 `approval-invalid` | commit the approvals file yourself (not as an agent identity). After a squash merge of a bot's pull request the file is the bot's: see [Guardrails](guardrails.md#squash-merges-and-bot-pull-requests) |
| Exit 6 | a job hit `timeout` or the tier hit its budget; find the hang before raising either (a human edit). `probaci failures` names the Go tests that were still running, and says when the computer was busy: then run it again when it has less to do |
| `flky` | the job failed, and passed when it was tried again. The tests that failed at first are named under it; fix them, as the next run may fail twice |
| `service mongo did not start: it stopped: … Linux kernel versions 6.19.0 through 7.0.13` | MongoDB refuses these kernels ([SERVER-121912](https://jira.mongodb.org/browse/SERVER-121912)); update the kernel of the machine or VM that runs the containers, or name `mongo:7` as [a service of your own](configuration.md#services), which starts there |
| `missing-recording` | a test called a model API with no recording; mock it, or have a person record it |
| A job passes locally but not in the container | the host has a tool or env var the image lacks; containers get only declared variables |
| `--changed-only` ran nothing | the base branch has no merge base (shallow clone or no `origin/main`): `git fetch origin main` |
| Lock held by another run | another run is installing into the shared cache; it waits up to 15 minutes, and a lock older than 2 hours is broken |
| Disk filling up | `probaci clean --dry-run`, then `probaci clean --containers` |
| Tests needing a local port are skipped | the environment forbids binding local ports (some sandboxes); the egress proxy and AI replay server need it |

Run artifacts for any run are in `.probaci/runs/<id>/`: `record.json`, `report.json`, `junit.xml`, `results.sarif`, `summary.txt` and `jobs/<job>/log.txt`.

---

[← Docs index](../README.md#documentation)
