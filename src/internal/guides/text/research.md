# Research

Facts checked against primary sources on 2026-11-04, and what each decided. Re-check before relying on a number; these move.

| Topic | Finding | Source | Decision |
|---|---|---|---|
| GitHub Actions pricing | Plans include a dollar allowance (Free $12, Pro/Team $18, Enterprise $300 per month); Linux 2-core $0.006/min, arm64 $0.005, Windows $0.010, macOS $0.062; standard runners free on public repos; prices fell up to 39% on 2026-01-01 | [billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions), [rates](https://docs.github.com/en/billing/reference/actions-runner-pricing), [2026 changes](https://github.com/resources/insights/2026-pricing-changes-for-github-actions) | cost model in `local-ci remote cost` |
| Self-hosted runner fee | $0.002/min announced for 2026-03-01, postponed in December 2025, no new date; not in effect | [2026 changes](https://github.com/resources/insights/2026-pricing-changes-for-github-actions) | noted in [trust](trust.md); local runs are not self-hosted runners |
| Docker Desktop | free only under 250 employees and under $10M revenue; Pro $9–11, Team $15–16, Business $24 per user per month | [FAQ](https://www.docker.com/pricing/faq/), [pricing](https://www.docker.com/pricing/) | never required; `doctor` warns; Colima (MIT), Podman and Rancher Desktop (Apache-2.0) documented first |
| OrbStack | commercial use needs Pro, $8/user/month | [pricing](https://orbstack.dev/pricing) | supported, licence noted |
| <a name="act"></a>act | v0.2.96 (2026-11-03), MIT; no OIDC, `timeout-minutes`, `concurrency`, `continue-on-error`, environments or step summaries; macOS/Windows only in host mode | [not supported](https://nektosact.com/not_supported.html), [runners](https://nektosact.com/usage/runners.html) | translate workflows instead of delegating ([architecture](architecture.md#existing-ci-import-translate-not-act)) |
| Dagger | v0.21.11 (2026-10-21), Apache-2.0, pre-1.0 | [releases](https://github.com/dagger/dagger/releases/latest) | not a dependency; a project can still call it from a job |
| Packer Parallels | plugin v1.2.8; builders `parallels-iso`, `parallels-pvm`, `parallels-ipsw`, `parallels-macvm` | [builders](https://github.com/hashicorp/packer-plugin-parallels/tree/v1.2.8/docs/builders) | `vm/packer` templates |
| Packer VMware | now `vmware/packer-plugin-vmware` (Broadcom), v2.1.7; `vmware-iso`, `vmware-vmx`; Fusion Pro 13.6+ / Workstation Pro 17.6+ | [repo](https://github.com/vmware/packer-plugin-vmware) | `source = "github.com/vmware/vmware"` |
| Vagrant | vagrant-parallels 2.4.10 (MIT); vagrant-vmware-desktop free (MPL-2.0); Vagrant 2.4.9 BUSL-1.1, `main` back on MIT since 2026-11-02 | [vagrant-parallels](https://github.com/Parallels/vagrant-parallels/releases/latest), [VMware FAQ](https://developer.hashicorp.com/vagrant/docs/providers/vmware/faq), [LICENSE history](https://github.com/hashicorp/vagrant/commits/main/LICENSE) | invoked, never vendored |
| MCP | spec 2026-07-28 (stateless, `server/discover`, progress and cancellation kept); Go SDK v1.8.0 supports it and earlier revisions | [changelog](https://modelcontextprotocol.io/specification/2026-07-28/changelog), [go-sdk](https://github.com/modelcontextprotocol/go-sdk) | `local-ci mcp` on the official SDK |
| Claude Code | reads CLAUDE.md; AGENTS.md only when no CLAUDE.md exists; hooks in `.claude/settings.json`; exit 2 blocks | [memory](https://code.claude.com/docs/en/memory#agents-md), [hooks](https://code.claude.com/docs/en/hooks) | section in both files; PostToolUse and Stop hooks |
| Codex CLI | AGENTS.md from git root to cwd; hooks in `.codex/hooks.json`, same shape as Claude Code; project hooks must be trusted | [AGENTS.md](https://learn.chatgpt.com/docs/agent-configuration/agents-md), [hooks](https://learn.chatgpt.com/docs/hooks) | `.codex/hooks.json` |
| Cursor | `.cursor/rules/*.mdc`, AGENTS.md; hooks in `.cursor/hooks.json`, `version: 1`, camelCase events, exit 2 denies | [rules](https://cursor.com/docs/context/rules), [hooks](https://cursor.com/docs/agent/hooks) | rule file and hooks |
| lefthook | v2.2.2, `lefthook.yml`, `lefthook install` | [releases](https://github.com/evilmartians/lefthook/releases/latest) | optional hook manager |
| Commit statuses | `POST /repos/{o}/{r}/statuses/{sha}` with `state`, `target_url`, `description`, `context`; 1,000 per SHA per context; no documented description limit (tools cap at 140) | [statuses](https://docs.github.com/en/rest/commits/statuses) | description kept under 140 characters |

Image digests and tool checksums in `images.go` and `image/Dockerfile` were resolved from Docker Hub, MCR, gcr.io and each tool's GitHub release on the same day.

---

[← Docs index](../README.md#documentation)
