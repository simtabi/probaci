# Security policy

Where this file is silent, the [Simtabi security policy](https://github.com/simtabi/.github/blob/HEAD/SECURITY.md) applies.

## Reporting a vulnerability

Email **security@simtabi.com**. This repository is private, and GitHub private vulnerability
reporting is not available on a private repository, so there is no "Report a vulnerability" button
on its Security tab — email is the only channel here. If this repository is ever made public,
enable private vulnerability reporting and make it the preferred channel.

Do **not** open a public issue for a security report.

Include, where possible: a description of the issue, the affected version or commit, reproduction
steps, and any suggested remediation. We aim to acknowledge reports within a few business days.

## Supported versions

No version of this program is tagged yet; the first will be `v0.2.0`. Until then, fixes land on `main` only.

## Scope notes for this project

probaci runs other people's code and is trusted by reviewers to say whether it passed. These
invariants are security-load-bearing; please report any way around them:

- **Guardrails.** Any change that weakens checks (skipped or deleted tests, lowered thresholds,
  suppressions, widened ignores, config edits) and still exits 0, or any way to change tiers,
  guardrails or spending limits other than editing the protected `.probaci.yml`.
- **Approvals.** Any way for a commit by an agent identity, one probaci knows or one listed in
  `guardrails.agent_identities`, to produce an approval that applies. An agent that commits under
  your own name is not told apart unless `guardrails.require_signed_approvals` is on.
- **Secrets.** A declared secret reaching a log, run record, compact report, image or snapshot.
- **Isolation.** A container job reaching the host runtime socket, a path outside its snapshot, or
  the network when its mode is `none`; a sandbox session reaching a host off its allowlist.
- **Evidence.** A commit status posted for a run that failed, was partial, ran on a dirty tree or
  another commit, or whose record hash does not verify.
