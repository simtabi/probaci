# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- `release.yml` calls simtabi/.github's shared `go-release.yml` at its `v1.0.0` release (`767e0c0`), pinned as `@<commit>  # v1.0.0` so Dependabot can advance the commit and the tag comment together. The release adds optional inputs only (`node-version` among them) and changes nothing a caller passes.
- Releases: a pushed `vX.Y.Z` tag, or `gh workflow run release.yml -f tag=vX.Y.Z`, now builds and
  publishes the binaries on the GitHub release, and nowhere else. `release.yml` calls
  simtabi/.github's shared `go-release.yml` under the `release` environment, replacing the
  `confirm=release-go` dispatch. The Homebrew cask and the `ghcr.io` image push are removed from
  the release and frozen (neither was ever published), and the macOS universal binary is now
  published, bare and as a `.tar.gz`, as the docs already said.
- The tools image is built locally and never pulled: it is `localhost/local-ci:tools`, built with
  `make tools-image`, and container jobs run it with `--pull never` after checking it exists,
  stopping with the build command when it does not. `local-ci init`'s Dockerfile and
  `bin/local-ci-sandbox` use the same name. Configs that still name the old
  `ghcr.io/simtabi/local-ci:tools` (never published) resolve to the local image.
- Build output follows the per-OS layout: `make build` writes `build/<os>/local-ci` (it was
  `build/local-ci`), GoReleaser writes into the ignored `.cache/goreleaser/` instead of
  `build/dist/`, and the new `make cross` and `make snapshot` copy the binaries into `build/<os>/`
  and the archives into `build/archives/`, each with a `checksums.txt`
  (`src/internal/tools/flatdist`). `make check-build` (`src/internal/tools/buildlayout`) fails
  on anything else in `build/`, and `make build`, `cross` and `snapshot` run it.

### Added

- `local-ci detect`: detectors for Node (npm, pnpm, yarn, bun), PHP/Composer/Laravel, Python (pip,
  uv, poetry, pipenv), Go, Rust, Java/Kotlin (Maven, Gradle), .NET, Ruby, Swift, Dart/Flutter,
  Elixir, Terraform/Helm/Pulumi/Ansible, Dockerfiles and shell; monorepo workspaces (pnpm/npm/yarn/
  bun workspaces, Turborepo, Nx, Lerna, Rush, Composer path repositories, Go and Cargo workspaces).
- GitHub Actions import: workflow jobs translated into local-ci jobs, with every untranslatable item listed.
- `.local-ci.yml` schema version 1, validated against a published JSON Schema.
- Runners: fresh containers on Docker, Podman or nerdctl; the host runner; VMs on Parallels,
  VMware and Vagrant reset to a clean snapshot before every job.
- Tiers pre-commit, pre-push and full; `--changed-only` with workspace dependencies, `--only-failed`,
  `--job`; one retry for flaky tests, always reported.
- Reports: run record (config hash, executed tests, ed25519 signature), compact agent report with a
  size cap, JUnit XML, SARIF, coverage, human summary; `local-ci failures`, `local-ci explain`.
- Guardrails: protected paths, human approvals pinned to content, and detection of deleted or
  skipped tests, focus markers, suppressions, lowered thresholds, widened ignores, edited
  recordings and test-count drops; exit code 5.
- MCP server (`local-ci mcp`) with detect, run, failures, explain, status and doctor tools,
  progress notifications and cancellation.
- `local-ci agent-docs`, agent hook configs for Claude Code, Codex and Cursor, git hooks (plain or
  lefthook), `local-ci status post`, `local-ci remote workflow|protection|cost`, `local-ci doctor`,
  `local-ci clean`, `local-ci verify`.
- Offline AI testing: replay of recorded responses, local-model mode, a capped opt-in eval job,
  golden/schema/rubric checks, and an egress guard for paid API hosts.
- Multi-arch tools image with ecosystem variants, an agent sandbox launcher with an egress
  allowlist, a devcontainer, and Packer templates for Ubuntu, Debian, Windows and macOS guests.
