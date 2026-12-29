# Privacy and compliance

probaci runs on your computer. It has no account, no server of its own and no telemetry. This page says what it keeps, what can leave, and which of its controls help with HIPAA, FERPA and the GDPR.

> **No tool makes a project compliant.** That depends on your data, contracts, people and processes. This page is not legal advice. It has not been reviewed by a lawyer or an auditor.

## Look first

```sh
probaci privacy                              # what is kept, what leaves, and what to change
probaci privacy --older-than 720h --strict   # fail when there is something to change
```

It reads the configuration and the folders, sends nothing and changes nothing. With `--strict` you can make it a job of your own.

## The rule that matters most

**Do not test with real records.** Use made-up data. A patient's or student's record in a test file, a snapshot or a database dump is in git, in each copy of the repository and in each log, and no setting of probaci takes it out again. The [`personal-data` job](tools/personal-data.md) of the full tier finds likely personal data in files, before it is pushed when you run that tier; it cannot find all of it.

## What is kept

| What | Where | For how long |
|---|---|---|
| Results, logs and reports of runs | `.probaci/runs/` in the project, in folders only you can open | until `probaci clean` |
| Recorded answers of AI services | the project's recordings, in git | as long as the repository |
| probaci's log about itself | `~/.local/state/probaci/logs` | 14 days |
| Downloaded packages | the cache folder | until `probaci clean --caches` |
| The key that signs records | your configuration folder | until you remove it |
| Jobs of your own runners | the logs beside probaci's own; the VM or container is removed after its job | until you delete them |

To keep nothing longer than 30 days:

```sh
probaci clean --keep 0 --older-than 720h --baselines
```

Without `--baselines` the last run and the last passing ones stay, because later runs compare their number of tests with them. Encrypt the disk (FileVault, BitLocker or LUKS): probaci does not encrypt its files.

## What can leave

| By | To | When |
|---|---|---|
| Installs | the package registries on the list | always; they see the names of your packages |
| A job with `network: open` | any address | only where the configuration says so |
| Webhooks, statuses and comments | the address you named | only with [hooks](hooks.md) or `probaci status post`; without messages of failures unless `details: true` |
| Tests that ask a model | that company | only with `ai: {mode: live}`; by default recordings answer |
| `runners` | GitHub, GitLab, Gitea, Forgejo, Woodpecker, Buildkite, Azure Pipelines or CircleCI | the log and result of each job, as with any runner |
| A rented server | Hetzner | the job runs there, with its code and data |

## Which control helps with what

The references are to 45 CFR Part 164 (HIPAA's Security and Privacy Rules), 34 CFR Part 99 (FERPA) and Regulation (EU) 2016/679 (GDPR).

| Control in probaci | HIPAA | FERPA | GDPR |
|---|---|---|---|
| Jobs run in containers or VMs with no network by default | access control, §164.312(a) | keeps records from others, §99.30 | security, Art. 32; by default, Art. 25 |
| Allowlist for downloads, refusal of paid APIs | transmission security, §164.312(e) | disclosure, §99.30 | transfers, Chapter V |
| Secrets held in memory and masked in logs | access control, §164.312(a) | | security, Art. 32 |
| Signed run records, `hooks.jsonl`, log of the runners | audit controls, §164.312(b); integrity, §164.312(c) | | accountability, Art. 5(2) |
| Guardrails and approvals by a person | integrity, §164.312(c) | | security, Art. 32 |
| `probaci clean`, `probaci privacy` | | destruction of records after a study, §99.31(a)(6) | storage limitation, Art. 5(1)(e) |
| Messages without details | minimum necessary, §164.502(b) | | data minimisation, Art. 5(1)(c) |
| Signed webhooks over HTTPS | transmission security, §164.312(e) | | security, Art. 32 |

## What is yours to do

- **Contracts.** A company that gets protected health information for you needs a business associate agreement (HIPAA), and one that gets personal data a processing agreement (GDPR, Art. 28). That includes a chat service, a model's provider and the company you rent a server from.
- **People.** Who may read the repository, the logs and the pull requests. A comment on a pull request can be read by all who can read the pull request.
- **Place.** For the GDPR, choose the region of a rented server: `--server-region`.
- **Requests.** Deleting a person's data also means deleting it from test files, git history, recordings and backups.
- **Records.** A retention rule of your own, and proof that you follow it.

## A strict configuration

```yaml
runner:
  profile: hardened            # no job has a network
  unpinned_images: refuse      # only images named by digest
  registry_allowlist: [registry.npmjs.org]
ai: {mode: offline, egress: fail}
guardrails: {require_signed_approvals: true}
```

---

[← Docs index](../README.md#documentation)
