# Configuration

`.local-ci.yml` at the project root, schema version 1. `local-ci init` generates it; every field can be edited. Editors validate it through the `yaml-language-server` comment `init` writes, against [`docs/schema/local-ci.schema.json`](schema/local-ci.schema.json).

## Top level

| Field | Default | Meaning |
|---|---|---|
| `version` | required, `1` | schema version |
| `project` | directory name | name in records and statuses |
| `runner` | see below | isolation defaults |
| `tiers` | 30s / 10m / 2h | wall-clock budget per tier |
| `images` | from detection | image keys to references pinned by digest |
| `jobs` | required | the checks |
| `services` | from detection | backing containers for integration tests |
| `secrets` | none | where each secret comes from |
| `guardrails` | see below | anti-weakening rules |
| `coverage` | none | threshold for the `coverage` builtin |
| `ai` | offline | paid-API protection |
| `vms` | none | VM targets |
| `matrix` | none | accepted for older files, but nothing uses it: write one job per platform. `doctor` warns about it |
| `remote` | see below | the trimmed GitHub workflow |

## `runner`

| Field | Default | Values |
|---|---|---|
| `isolation` | `container` | `container`, `host`, `vm` |
| `runtime` | `auto` | `auto` (docker, then podman, then nerdctl), `docker`, `podman`, `nerdctl` |
| `cpus`, `memory` | `2`, `4g` | per container |
| `timeout` | `15m` | default per job |
| `parallel` | `2` | concurrent jobs |
| `pids` | 1024 | processes in one container, 16 to 65536 |
| `registry_mirror` | none | a host, with an optional path, that Docker Hub's images are pulled from, such as `mirror.example/hub`. An image that names its own registry (`ghcr.io/…`) stays there |
| `unpinned_images` | `warn` | `warn`: `doctor` lists images without a digest; `refuse`: a job or service with one is a config error (exit 3) |
| `allow_unpinned` | none | images that need no digest and no signature, as `name`, `name:tag`, or a folder such as `ghcr.io/acme` |
| `image_signer` | none | `{identity, issuer}`: every image must carry a [cosign](https://docs.sigstore.dev/cosign/) signature by that identity, checked once per run before anything of it starts. It needs `cosign` and a digest on every image that `allow_unpinned` does not list; anything else is exit 4 |
| `workspace` | `isolated` | `isolated`: each job gets its own copy of the project, taken after its install; `shared`: jobs use one folder and see what earlier ones wrote |
| `registry_allowlist` | npm, Packagist, PyPI, Go proxy, crates.io, Maven Central, Gradle, NuGet, RubyGems, pub.dev, Hex, Terraform, Debian, Alpine, OSV | hosts installs may reach |

## `jobs[]`

| Field | Meaning |
|---|---|
| `name` | unique; used by `--job`, `explain`, `failures` |
| `kind` | `format`, `lint`, `typecheck`, `secrets`, `test`, `integration`, `build`, `audit`, `license`, `image-scan`, `sbom`, `coverage`, `guardrail`, `e2e`, `perf`, `migration`, `eval`, `golden`, `install`, `sast`, `custom` |
| `tiers` | any of `pre-commit`, `pre-push`, `full` |
| `run` / `builtin` | exactly one: a `sh -c` script, or a builtin (`secret-scan`, `guardrails`, `coverage`, `sbom`, `license`, `egress`, `golden`, `eval`, `versions`, `commitlint`) |
| `dir` | package directory, relative to the project root; an absolute path or one that climbs out of the project (`../x`) is a config error (exit 3) |
| `install` | dependency install, run once per package per run with registry network; in a VM, before the job's script each time |
| `image` | image key or digest-pinned reference; a value starting with `-` is a config error (exit 3), as it is under `images:` and `services:` |
| `parser` | `generic`, `go-test`, `junit`, `sarif`, `eslint-unix`, `none` |
| `junit`, `sarif` | report globs; `$LOCAL_CI_OUT` is the job's output directory. A declared report that is missing or unreadable fails the job |
| `needs` | jobs with `run:` that must pass before this one starts. If one does not, this job is skipped, and `--only-failed` runs it again. One that is not part of the run, because of its tier or `--job`, holds nothing back |
| `paths`, `affected_by` | globs for `--changed-only` (relative to `dir`, and to the root) |
| `timeout` | duration, e.g. `90s` |
| `retries` | 0 or 1; a pass on retry is reported as flaky |
| `secrets` | names declared under `secrets` |
| `services` | names under `services` or built in (`postgres`, `mysql`, `redis`, `mongo`, `rabbitmq`, `elasticsearch`) |
| `network` | `none` (default), `registry` (allowlist proxy), `open` (any host except paid APIs) |
| `vm`, `platform` | run in a VM, or as another platform (`linux/amd64` on arm64 is emulated and flagged) |
| `tool` | executable that must exist; missing is an environment error, never a skip |
| `env`, `explain` | extra variables; a note shown by `explain` |

## `secrets`

```yaml
secrets:
  STRIPE_TEST_KEY: {from: env}                                  # an environment variable of the same name
  DB_URL:          {from: dotenv, ref: DATABASE_URL, file: .env}
  NPM_TOKEN:       {from: keychain, ref: npm-token}             # security find-generic-password -s npm-token -w
  OPENAI_KEY:      {from: 1password, ref: op://CI/OpenAI/key}   # op read
  SIGNING:         {from: sops, ref: signing_key, file: secrets.enc.yaml}  # sops --decrypt --extract
```

A secret reaches only the job that lists it, is held in memory only, and is masked in logs, test reports, the record and the files the job leaves in `$LOCAL_CI_OUT`. Its XML and JSON escaped forms and each line of a multi-line value are masked too; other encodings, such as base64, are not. With a `dotenv` secret, the other values of that file are masked as well when their name or shape is that of a credential. A short or plain word under such a name is masked only where it stands alone, and `true`, short numbers, names, paths and addresses without a password stay readable. Declare a value to have it masked everywhere.

## `guardrails`

| Field | Default | Meaning |
|---|---|---|
| `protected` | always includes the defaults (`.local-ci.yml`, approvals, recordings, test files, snapshots, lint/format/coverage configs, workflows, agent hook configs) | extra globs |
| `approvals_file` | `.local-ci/approvals.yml` | human approvals |
| `agent_identities` | none | git author names/emails whose commits cannot approve |
| `base_branch` | `main`; `init` writes the default branch | the branch changes merge into; the diff base |
| `max_test_drop` | `0` | tests allowed to disappear versus the last passing run |
| `require_signed_approvals` | `false` | approvals must be in a signed commit |
| `extra_skip_markers`, `extra_lint_disables` | none | project-specific markers |

## `coverage`

`{min: 80, report: coverage.out, format: go}`; formats `go`, `lcov`, `cobertura`. When several jobs write the report, the lowest figure counts. A report that came with the project does not count: a job of this run must write it, and the same holds for `junit`, `sarif` and golden outputs.

## `ai`

See [AI and paid APIs](ai.md). `mode` (`offline`, `local`, `live`), `egress` (`fail`, `block`, `warn`), `paid_hosts`, `recordings`, `record`, `local_model`, `eval`, `goldens`.

## `vms`

```yaml
vms:
  win11: {provider: parallels, name: "Windows 11 CI", snapshot: "{a1b2c3d4-...}", os: windows, ssh: ci@10.211.55.5}
  linux: {provider: vmware, name: /vms/ubuntu.vmx, snapshot: clean, os: linux}
  box:   {provider: vagrant, name: default, snapshot: clean, os: linux, dir: vm}
```

## `remote`

`status_context` (default `local-ci/pre-push`) and `quick_test` (the fast subset the trimmed workflow runs).

## Environment variables

Four variables change where local-ci looks or writes. None of them can relax a tier, a guardrail or a cap.

| Variable | Default | What it sets |
|---|---|---|
| `LOCAL_CI_CACHE_DIR` | the user cache dir plus `local-ci` (`~/Library/Caches/local-ci` on macOS) | holds `local-ci-projects`, one dependency cache per project; installs hold its lock |
| `LOCAL_CI_CONFIG_DIR` | the user config dir plus `local-ci` | where the run-record signing key lives |
| `LOCAL_CI_PACKER_DIR` | `share/local-ci/packer` beside the binary, else `vm/packer` | the Packer templates `local-ci vm build` uses |
| `LOCAL_CI_ISOLATION` | unset | `host` runs jobs on the host, honoured only inside local-ci's own image (see [Installation](installation.md)) |

---

[← Docs index](../README.md#documentation)
