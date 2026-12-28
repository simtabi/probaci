# simtabi/probaci

<!-- One badge, not the usual four: probaci has no release yet (binaries are
     published on the GitHub release only, and none has been cut), and no CI run exists
     until the repository is published, so a Tests or Static analysis badge would have no target. -->
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

> Run a project's full CI locally, in clean containers and VMs, so nothing is pushed until it passes, with a compact, cheat-resistant interface built for AI coding agents.

Works on macOS (Apple Silicon and Intel), Linux and Windows, with Docker, OrbStack, Colima, Podman or Rancher Desktop, and Parallels, VMware or Vagrant for full-OS jobs.

![probaci checks a project before you push, and runs the jobs of a CI service in a new VM or container](docs/assets/overview.svg)

## Install

Download the binary for your platform from the [GitHub release](https://github.com/simtabi/probaci/releases) once one is published, and check it against that release's `checksums.txt`; there is no package-manager or `go install` channel. `src/scripts/install.sh` and `install.ps1` do both. Or build from source, which needs Go (the version `src/go.mod` names), `git` and `make`:

```sh
git clone https://github.com/simtabi/probaci ~/src/probaci
make -C ~/src/probaci build      # -> build/<os>/probaci (build/macos/ on a Mac)
install -m 0755 ~/src/probaci/build/macos/probaci ~/.local/bin/probaci   # build/linux/ on Linux
probaci doctor
```

## Quick start guide and usage

### Getting started

In any project, `init` detects the stack and writes `.probaci.yml`, a devcontainer, a pinned CI Dockerfile and a marked section in `AGENTS.md`/`CLAUDE.md`. Nothing else is required: a container runtime is used when present, and `probaci doctor` says what is missing and how to fix it.

```sh
cd ~/code/shop
probaci init --hooks          # config, devcontainer, agent docs, git hooks
probaci doctor
```

### Usage

For humans: run the fast tier while editing, the full gate before pushing, and read failures.

```sh
probaci run --tier pre-commit     # < 30 s: format, lint, types, secrets, guardrails on changed files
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

Hosted docs will live at <https://opensource.simtabi.com/documentation/simtabi/probaci/> once the repository is published; until then the pages below are the documentation.

### Guides

- [Installation](docs/installation.md) — build from source, the image, the devcontainer
- [Getting started](docs/getting-started.md) — two-minute starts for humans and for agents
- [Configuration](docs/configuration.md) — every `.probaci.yml` field, your own settings, and environment variables
- [Architecture](docs/architecture.md) — detectors, runners, reporters, and why probaci translates workflows instead of calling act
- [Agents](docs/agents.md) — JSON contract, MCP server, agent docs and hooks
- [Guardrails](docs/guardrails.md) — what counts as weakening a check, and human approvals
- [AI and paid APIs](docs/ai.md) — offline replay, local models, the capped eval job, goldens
- [Trust after push](docs/trust.md) — commit statuses, the trimmed remote workflow, branch protection, cost
- [Release](docs/release.md) — how a release is cut (a version tag, or on request)

### Reference

- [Commands and exit codes](docs/tools/commands.md) — every command, flag and exit code
- [Web UI](docs/tools/web-ui.md) — start runs in a browser, watch them, read earlier ones
- [JSON and MCP schemas](docs/tools/schemas.md) — the published schemas in `docs/schema/`
- [Go and Python](docs/tools/api.md) — run the checks from your own program
- [Detector authoring](docs/detectors.md) — add an ecosystem
- [Images](docs/images.md) — base images, digests, musl vs glibc, multi-arch
- [Your own runners](docs/runners.md) — run the jobs of GitHub, GitLab, Gitea, Forgejo and Woodpecker on this computer, in VMs or containers, and keep strangers out
- [Servers that save CI minutes](docs/servers.md) — where jobs can run, what it costs, with and without AI, and how the result gets back
- [Virtual machines](docs/vms.md) — Parallels, VMware, Vagrant and the Packer templates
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
