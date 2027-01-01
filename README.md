# simtabi/probaci

<!-- One badge, not the usual four: probaci has no release yet (binaries are
     published on the GitHub release only, and none has been cut), and CI last ran on GitHub on
     2026-11-17, before most of what is here, so a Tests or Static analysis badge would mislead. -->
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

> Run a project's full CI locally, in clean containers and VMs, so nothing is pushed until it passes, with a compact, cheat-resistant interface built for AI coding agents.

Works on macOS (Apple Silicon and Intel), Linux and Windows, with Docker, OrbStack, Colima, Podman or Rancher Desktop, and Parallels, VMware or Vagrant for full-OS jobs.

![probaci checks a project before you push, and runs the jobs of a CI service in a new VM or container](docs/assets/overview.svg)

## Install

One script downloads or builds probaci, checks it and puts it in `~/.local/bin`. It never asks for root. Read it first, then run it:

```sh
curl -fsSLo /tmp/install-probaci.sh https://raw.githubusercontent.com/simtabi/probaci/main/src/scripts/install.sh && less /tmp/install-probaci.sh && bash /tmp/install-probaci.sh
```

Then, in any project:

```sh
probaci setup
```

The script takes the newest [release](https://github.com/simtabi/probaci/releases). Where there is none, it builds from the source, with your Go or one it fetches from go.dev and removes again. It works on macOS, Linux and FreeBSD; `install.ps1` is for Windows. Binaries come from the GitHub release and from nowhere else. [Installation](docs/installation.md) has the other ways.

## Quick start guide and usage

### Getting started

`probaci setup` finds out what the project is made of, writes `.probaci.yml`, a devcontainer, a pinned CI Dockerfile and a marked section in `AGENTS.md`/`CLAUDE.md`, installs the git hooks, and says what is missing on this computer and how to get it. A configuration that is there stays as it is.

```sh
cd ~/code/shop && probaci setup
```

### Usage

For humans: run the fast tier while editing, the full gate before pushing, and read failures.

```sh
probaci run --tier pre-commit     # < 30 s: format, lint, types, secrets, guardrails on changed files
probaci run --tia                 # while working: only the tests your change can break
probaci run --tier pre-push       # < 10 min: tests, services, build, audit, SBOM, coverage
probaci failures                  # what failed last time, without re-running
```

For agents: every command takes `--json`, never prompts unless you ask it to, and exits with a stable code (0 pass, 1 check failed, 2 usage, 3 config invalid, 4 environment, 5 guardrail violation, 6 timeout, 7 cancelled, 70 internal; see [Commands and exit codes](docs/tools/commands.md)). The loop is run, read, fix, re-run what failed:

```sh
probaci run --tier pre-push --json      # compact report: job, file, line, rule, message, next command
probaci explain <job-or-rule> --json    # why the check exists and how to satisfy it
probaci run --only-failed --json        # fast retry of just the failures
claude mcp add probaci -- probaci mcp  # or use the MCP tools: detect, run, failures, explain, status, doctor
```

The full walkthrough is [docs/getting-started.md](docs/getting-started.md); everything else is under [Documentation](#documentation).

## <a name="documentation"></a>Documentation

The pages below are the documentation. `probaci docs` prints them too, without a network.

### Guides

- [Installation](docs/installation.md) — the script, a download, from source, the image, the devcontainer
- [Getting started](docs/getting-started.md) — two-minute starts for humans and for agents
- [Configuration](docs/configuration.md) — every `.probaci.yml` field, your own settings, and environment variables
- [Architecture](docs/architecture.md) — detectors, runners, reporters, and why probaci translates workflows instead of calling act
- [Agents](docs/agents.md) — JSON contract, MCP server, agent docs and hooks
- [Guardrails](docs/guardrails.md) — what counts as weakening a check, and human approvals
- [AI and paid APIs](docs/ai.md) — offline replay, local models, the capped eval job, goldens
- [Hooks, events and reports](docs/hooks.md) — do something before, during and after a run, and tell GitHub, GitLab, a chat or sange
- [Privacy and compliance](docs/privacy.md) — what is kept, what can leave, and what helps with HIPAA, FERPA and the GDPR
- [Trust after push](docs/trust.md) — commit statuses, the trimmed remote workflow, branch protection, cost
- [Release](docs/release.md) — how a release is cut (a version tag, or on request)

### Reference

- [Commands and exit codes](docs/tools/commands.md) — every command, flag and exit code
- [Web UI](docs/tools/web-ui.md) — start runs in a browser, watch them, read earlier ones
- [JSON and MCP schemas](docs/tools/schemas.md) — the published schemas in `docs/schema/`
- [Personal data](docs/tools/personal-data.md) — likely personal data in files, by country and law
- [Go and Python](docs/tools/api.md) — run the checks from your own program
- [Detector authoring](docs/detectors.md) — add an ecosystem
- [Images](docs/images.md) — base images, digests, musl vs glibc, multi-arch
- [Your own runners](docs/runners.md) — run the jobs of GitHub, GitLab, Gitea, Forgejo, Woodpecker, Buildkite, Azure Pipelines and CircleCI on this computer, in VMs or containers, and keep strangers out
- [Coming from ci-vm](docs/coming-from-ci-vm.md) — move over, what works differently, and the tools its VM had
- [Servers that save CI minutes](docs/servers.md) — where jobs can run, what it costs, with and without AI, and how the result gets back
- [Virtual machines](docs/vms.md) — Parallels, VMware, Vagrant, their settings, and the Packer templates
- [Incus engine VMs](docs/tools/incus.md) — find a VMPal Linux VM, set it up as an Incus and Docker engine, and check it
- [Sandbox](docs/sandbox.md) — the agent image as a sandbox
- [Research](docs/research.md) — the facts checked on 2026-11-04 and what they decided
- [Troubleshooting](docs/troubleshooting.md)
- [What comes next](docs/roadmap.md) — CI services, languages, tools and services that are planned, and those that do not fit
- [Limitations](docs/limitations.md) — what probaci cannot do yet, and what it would take
- [Migration parity](docs/migration-parity.md) — every feature of probaci 0.1 and FlowForge, and where it is now

## Community

Questions and ideas: [issues](https://github.com/simtabi/probaci/issues). See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

MIT. See [LICENSE](LICENSE).
