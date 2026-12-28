# Servers that save CI minutes

Hosted runners are billed by the minute. This page lists where else jobs can run, what that costs, and how the result still gets to GitHub or GitLab. Prices were read on 2026-12-28 on each provider's own page, before VAT. They change, so look again before you buy.

![Three ways a result reaches GitHub or GitLab: your own runner, a managed runner, or a commit status without any job](assets/results.svg)

## Which one to take

```mermaid
flowchart TD
  start["A private repository<br/>needs CI"] --> own{"A Mac or PC<br/>that is on anyway?"}
  own -->|yes| here["probaci runners up<br/>on it: no cost"]
  own -->|no| many{"More than about 6,800<br/>Linux minutes a month?"}
  many -->|yes| rent["Rent a small server<br/>from about $9 a month"]
  many -->|no| managed["A managed runner<br/>from $0.00125 a minute"]
  here --> gpu{"A GPU or an x64<br/>processor needed?"}
  gpu -->|yes| managed
  gpu -->|no| done["Done"]
```

- **A public repository** gets GitHub's standard runners free. Keep it there: anyone can open a pull request that runs code on a runner of yours, and probaci refuses public repositories.
- **Checks alone, without a workflow,** need no runner at all: [the third way](#without-any-job).

## What the hosted minutes cost

| | GitHub | GitLab |
|---|---|---|
| Included each month, free plan | $12 of use, which is 2,000 minutes of Linux with 2 processors | 400 minutes |
| Linux x64 | $0.006 a minute | $10 for 1,000 more, so $0.010 |
| Linux arm64 | $0.005 | |
| Windows | $0.010 | |
| macOS | $0.062 | |
| Linux with a GPU | $0.052, not on the free plan | paid plans only |
| Your own runners | nothing, and the included use is not touched | the quota is for GitLab's own runners |

GitHub announced a charge of $0.002 a minute for runners of your own in December 2025, then postponed it without a new date. It would count for managed runners too.

> When GitHub refuses jobs because a payment failed, it is not documented whether a runner of your own still gets them, and reports in GitHub's forum disagree. Try one job before you rent anything. [The third way](#without-any-job) needs no job.

## Computers you can rent

"VM per job" says whether virtual machines can run inside. probaci makes VMs on a Mac only so far. On a Linux server it runs GitHub's jobs in containers, which was not yet tried on a rented one; what is missing is in [what comes next](roadmap.md).

| For | Take | Price | VM per job |
|---|---|---|---|
| Linux x64, small | OVHcloud VPS-2, 4 processors, 8 GB | from $8.50 a month | not known |
| | Hetzner CX33, 4 processors, 8 GB | €8.99 a month, €0.0144 an hour | no |
| Linux arm64 | Hetzner CAX21, 4 processors, 8 GB | €10.99 a month, €0.0176 an hour | no |
| Linux x64 with VMs | OVH Kimsufi, 4 cores, 32 GB | from $10 a month and the same once, rarely in stock | yes |
| | Hetzner Server Auction | from €84.70 a month | yes |
| | AWS `c7i.xlarge`, spot | about $0.084 an hour | yes |
| macOS | Scaleway M1 | €0.11 an hour, 24 hours at least, or €75 a month | yes, two |
| | Macly M4 | $14.99 a day, $119.99 a month | yes, two |
| Windows | Azure `D4as_v5`, spot, with its licence | about $0.075 an hour | not known |
| Free, arm64 | Oracle Always Free, 2 processors, 12 GB | nothing; taken back when idle, often full | no |

- **Hetzner's page showed CX33 and CAX21 as not available** on the day it was read.
- **Apple's licence** allows two more copies of macOS in VMs on each Mac, and leases of 24 hours or more. VMs with Linux or Windows are not limited by it.
- **Windows Server** can be tried free for 180 days. Read its terms before you use that for CI.

### When a server pays off

Divide its price by what a hosted minute costs, then add the included minutes.

| Server | Sum | Paid minutes a month |
|---|---|---|
| OVHcloud VPS-2, instead of GitHub | $8.50 ÷ $0.006 | 1,417 |
| the same, instead of GitLab | $8.50 ÷ $0.010 | 850 |
| the same, instead of Ubicloud | $8.50 ÷ $0.00125 | 6,800 |
| Kimsufi for $20 | $20 ÷ $0.006 | 3,333 |
| Macly M4, instead of GitHub's macOS | $119.99 ÷ $0.062 | 1,935 |

A server runs only so many jobs at once, while hosted runners start one for each. Many short jobs at the same moment wait longer on a small server.

## Managed runners

You change one line, `runs-on:`, and the company starts a new runner for each job. The result reaches GitHub like that of any job.

| Service | Linux x64, 2 processors | Linux arm64 | Windows | macOS | Free, or least to pay |
|---|---|---|---|---|---|
| Machine.dev | $0.00297; spot $0.00083 | $0.00241; spot $0.00058 | not found | not found | $10 once |
| Ubicloud | $0.00125 | $0.00125 | none listed | none listed | $2.50 of use a month, card needed |
| RunsOn, in your AWS account | about $0.001 on spot | about $0.0011 | about $0.0021 | not found | $350 a year, and AWS |
| Namespace | $0.002 to $0.003 | the same | twice Linux | $0.06 to $0.09 | trial of 30 days |
| Blacksmith | $0.004 | $0.0025 | $0.008 | $0.08 | 3,000 minutes a month |
| Avrea | $0.004 | $0.012 | $0.008 | $0.08 | $12 of use a month |
| WarpBuild | $0.004 | $0.003 | $0.016 | $0.08 | not found |
| AWS CodeBuild, for GitHub and GitLab | $0.005 | about $0.0034 | not found | 24 hours at least | 100 minutes a month |
| Depot | $0.006 | $0.006 | $0.008 | $0.08 | $20 a month |
| Bitrise Build Hub | $0.00625 | not found | not found | $0.03 | $15 a month |
| GetMac | none | none | none | about $0.012 | 100 minutes a month, then $11.99 for 1,000 |

- **Spot** machines can be taken away in the middle of a job.
- **BuildJet has closed**, and Cirrus Runners takes no new customers.
- **They need a GitHub App in your organisation.** Read what it may do first: Blacksmith's may write to your code and workflows.
- **For GitLab** only CodeBuild was found. For Gitea, Forgejo and Woodpecker none was; use a runner of your own.

## For AI

### Jobs that need a GPU

| Service | Price | Can a runner live there? |
|---|---|---|
| Machine.dev, T4G, arm64 | $0.014 a minute; spot $0.0036 | yes, by `runs-on:` |
| Machine.dev, L4, x64 | $0.0268 a minute; spot $0.0129 | yes, by `runs-on:` |
| RunsOn, T4, in your AWS account | about $0.0047 a minute | yes; a new AWS account may have to ask for GPUs first |
| Hyperstack, RTX A4000 | $0.15 an hour | a VM; probably |
| Vast.ai, RTX 4090 | from $0.23 an hour | a container of a stranger's computer; nothing private there |
| RunPod, L4 | $0.69 an hour | a container; no Docker in it |
| Hetzner GEX45, 24 GB | €214 a month, €209 once | yes, a whole server |

### Checks that ask a model

A model on your own computer costs nothing for each question. By the size of its download, `gpt-oss:20b` (14 GB) needs about 16 GB of memory and `qwen3-coder:30b` (19 GB) a GPU with 24 GB. [AI and paid APIs](ai.md) says how a job reaches a local model.

### Agents that use Actions minutes

| Tool | Uses minutes | On a runner of your own |
|---|---|---|
| Claude Code action, Codex action | yes, as any step does | yes, change `runs-on:` |
| Copilot's coding agent | yes | yes: Ubuntu x64 or Windows, one job each |
| Copilot code review | yes | yes |
| Claude Code Review, run by Anthropic | no workflow of yours runs | no |

They still cost tokens of the model.

## How the result gets back

### From a runner

There is nothing to set up. The runner connects out over HTTPS, takes the job, and sends its log and result. No port has to be open. Required checks work as before, because it is the same workflow.

1. Rent the server, install probaci and a container runtime, and sign in with a token that may manage runners.
2. `probaci runners connect github acme/widgets` and `probaci runners pool add fast --on widgets --backend container --labels linux,x64`.
3. `probaci runners service install`, and `sudo loginctl enable-linger $USER` so that it runs without you being logged in.
4. Put the pool's labels in the workflow. `probaci runners snippet fast` prints a job that also keeps forks away.
5. Unset or change the labels to go back.

[Your own runners](runners.md) has the rest, for GitLab, Gitea, Forgejo and Woodpecker too. Their jobs need a VM, so they need a Mac so far.

### Without any job

`probaci run` checks the commit on your computer, and `probaci status post` writes the result on it. GitHub shows it on the pull request, and a ruleset can require it. This uses no minutes.

```bash
probaci run --tier pre-push
probaci status post
```

| | GitHub | GitLab |
|---|---|---|
| Written with | `POST /repos/{owner}/{repo}/statuses/{sha}` | `POST /projects/:id/statuses/:sha` |
| Token | *Commit statuses: write*, or `repo:status` | `GITLAB_TOKEN` with the `api` scope and the Developer role |
| Can it be required? | yes, but not in private repositories of the free plan | not checked |
| In probaci | yes | yes |

[Trust after push](trust.md) says why a reviewer can believe such a status.

## Keep it safe

- **One job, one machine.** A VM or server for each job keeps the next job from finding what the last one left. A container shares the kernel of its server.
- **Give a rented server nothing it does not need**: a token for the runners of one repository, and no keys of yours.
- **Renew the runner.** GitHub asks for each new version within 30 days. The day it really refuses one comes later, and `probaci runners doctor` names a day shortly before it.

[← Docs index](../README.md#documentation)
