# Hooks, events and reports

probaci can do something at three moments: before a run, after each job, and after the run. It can start a command, send a message to a web address, or tell GitHub, GitLab or sange how the run went.

```mermaid
sequenceDiagram
  participant You
  participant probaci
  participant Out as Webhook, GitHub, GitLab or sange
  You->>probaci: probaci run
  probaci->>Out: at: before, run.started
  Note over probaci: a command that fails here ends the run
  loop each job
    probaci->>probaci: the job
    probaci->>Out: at: job, job.finished
  end
  probaci->>probaci: the result is fixed and signed
  probaci->>Out: at: after, run.finished
  probaci-->>You: the same result, whatever the hooks did
```

These are not the git hooks. `probaci hooks install` sets up the checks before a commit and a push; [Trust after push](trust.md) describes them.

## In the configuration

```yaml
secrets:
  CHAT:    {from: keychain, ref: probaci-chat}
  SIGNING: {from: env}

hooks:
  - {name: seed,     at: before, run: ./scripts/make-test-data.sh}
  - {name: state,    at: before, report: status}
  - {name: result,   at: after,  report: status}
  - {name: summary,  at: after,  report: comment}
  - {name: chat,     at: after,  when: fail, webhook: 'secret:CHAT', format: slack}
  - {name: board,    at: after,  webhook: 'https://ci.example.com/probaci', sign: SIGNING}
  - {name: coverage, at: after,  run: ./scripts/keep-report.sh}
```

| Field | Meaning |
|---|---|
| `name` | small letters, digits and `-`; once in the file |
| `at` | `before`, `job` (after each one) or `after` |
| `when` | `always` (default), `pass` or `fail`; not with `at: before` |
| `run` | a shell command, in the same sandbox as a job |
| `webhook` | an `https://` address, or `secret:NAME` where the address is itself a secret, as a chat's is |
| `report` | `status`, `comment` or `sange`; for the whole run only |
| `dir`, `image`, `network`, `timeout`, `secrets` | with `run`, as in a job. `network` is `none` or `registry`. A command before the run gets no secrets, because every job sees what it writes |
| `format` | with `webhook`: `json` (default), `slack` (Mattermost and Rocket.Chat read it too) or `discord` |
| `sign` | with `webhook`: the secret that signs each message |
| `api_url` | with `report`: a server of your own |
| `details` | `true` names the file, test and message of up to 20 failures. Off by default, because a message can hold data from a test |

Exactly one of `run`, `webhook` and `report` goes in each hook.

## Commands

A command before the run changes the copy of the project that every job starts from, never your files. If it fails, no job starts. Commands at the other moments get a copy of their own, and what they do cannot change the result.

| It finds | What |
|---|---|
| `PROBACI_EVENT`, `PROBACI_RUN_ID`, `PROBACI_TIER`, `PROBACI_STATUS` | the event, the run, its tier and the result so far |
| `PROBACI_JOB` | the job, with `at: job` |
| `$PROBACI_OUT/event.json` | the event as a webhook would get it |
| `$PROBACI_OUT/report.json`, `junit.xml`, `results.sarif` | with `at: after`, the reports of the run |

What it writes to `$PROBACI_OUT` stays in the run's folder, with your secrets masked.

## Messages

```sh
probaci notify board            # show a message with made-up results
probaci notify board --send     # and send it
```

A `json` message has these fields:

```json
{"version": 1, "event": "run.finished", "delivery": "20261228T101500Z-a1b2c3d4e5/board", "time": "2026-12-28T10:16:02Z",
 "run_id": "20261228T101500Z-a1b2c3d4e5", "project": "shop", "commit": "…", "branch": "main", "tier": "pre-push",
 "partial": false, "dirty": false, "status": "fail", "exit_code": 1, "exit_name": "check_failed", "duration_ms": 61840, "tests": 127,
 "jobs": [{"name": "test", "kind": "test", "status": "fail", "duration_ms": 8120}]}
```

`run.started` has no result yet, and `job.finished` has one `job` in place of `jobs`. No message names a person or a path on this computer.

| Header | Holds |
|---|---|
| `X-Probaci-Event` | the event |
| `X-Probaci-Delivery` | the same when a message is sent again, so a receiver can drop the second |
| `X-Probaci-Timestamp` | seconds since 1970; with `sign` |
| `X-Probaci-Signature-256` | `sha256=` and HMAC-SHA256 of the timestamp, a dot and the body; with `sign` |

A receiver checks a message like this, and refuses one whose time is more than five minutes off:

```python
import hashlib, hmac

def genuine(key: bytes, timestamp: str, body: bytes, signature: str) -> bool:
    want = "sha256=" + hmac.new(key, timestamp.encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, signature)
```

probaci waits 10 seconds for an answer, tries once more when the server failed or could not be reached, and follows no redirect. `format: slack` works with Mattermost too: both a passed and a failed run arrived in a real server on 2026-12-28.

## GitHub and GitLab

- **`report: status`** shows the commit as running, passed or failed. A pass needs the same proof as [`probaci status post`](trust.md).
- **`report: comment`** writes on each open pull or merge request whose newest commit was tested. The next run changes that comment and adds none.

Both speak only of a commit the server has, so run them after a push, or push again. A run of a part of the tier, or with changes that are in no commit, is not reported. The tokens are those of [Trust after push](trust.md); a comment at GitHub needs *Pull requests: write* as well.

## <a name="sange"></a>sange

It works in both directions:

| Direction | How |
|---|---|
| sange starts probaci | `sange hooks add probaci` makes probaci's pre-push tier one of the checks sange runs before a push, and `sange ready` asks for it |
| probaci tells sange | `report: sange` hands the result to `sange deploy ci record`. sange's promotions read it like the run of any CI service |

Where sange guards a repository, `probaci setup` and `probaci hooks install` write no git hooks of their own, because each check would run twice. `report: sange` needs `sange` on the `PATH` and otherwise only prints a warning. It was tried with the real sange on 2026-12-28: `sange deploy ci runs` listed a run that passed and one that failed. sange also asks a person to approve a program it is to start, with `sange trust approve` and a phrase typed at a terminal, so the first direction needs you once. That approval was not tried.

sange takes the result of a whole tier only. A run with `--skip` or `--tia` is refused, because sange would read it as proof.

## What keeps it safe

- **A branch cannot send your results elsewhere.** A webhook or report works only if it, and the secrets it names, are the same in the commit the branch started from. A new one works once its change is merged; until then probaci says so and sends nothing.
- **Secrets are masked** in every message, comment and log, and an address in a secret is never printed.
- **Nothing after the run changes the result.** What went wrong is printed and kept in `hooks.jsonl` in the run's folder.
- **`probaci privacy`** lists everything the hooks send, and where. See [Privacy and compliance](privacy.md).

---

[← Docs index](../README.md#documentation)
