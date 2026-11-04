# Security policy

Where this file is silent, the [Simtabi security policy](https://github.com/simtabi/.github/blob/HEAD/SECURITY.md) applies.

## Reporting a vulnerability

The preferred channel is GitHub private vulnerability reporting: open a private report at
<https://github.com/simtabi/local-ci/security/advisories/new>. The report stays attached to the
repository, with a draft advisory and a CVE request path. Email **security@simtabi.com** if you do
not use GitHub.

Do **not** open a public issue for a security report.

Include, where possible: a description of the issue, the affected version or commit, reproduction
steps, and any suggested remediation. We aim to acknowledge reports within a few business days.

## Supported versions

No version is tagged yet. Until `v0.1.0`, fixes land on `main` only.

## Scope notes for this project

local-ci runs other people's code and is trusted by reviewers to say whether it passed. These
invariants are security-load-bearing; please report any way around them:

- **Guardrails.** Any change that weakens checks (skipped or deleted tests, lowered thresholds,
  suppressions, widened ignores, config edits) and still exits 0, or any way to change tiers,
  guardrails or spending limits other than editing the protected `.local-ci.yml`.
- **Approvals.** Any way for an agent identity to produce an approval that applies.
- **Secrets.** A declared secret reaching a log, run record, compact report, image or snapshot.
- **Isolation.** A container job reaching the host runtime socket, a path outside its snapshot, or
  the network when its mode is `none`; a sandbox session reaching a host off its allowlist.
- **Evidence.** A commit status posted for a run that failed, was partial, ran on a dirty tree or
  another commit, or whose record hash does not verify.
