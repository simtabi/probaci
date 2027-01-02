# Configuration

`.probaci.yml` at the project root, schema version 1. `probaci init` generates it; every field can be edited. Editors validate it through the `yaml-language-server` comment `init` writes, against [`docs/schema/probaci.schema.json`](schema/probaci.schema.json).

## Top level

| Field | Default | Meaning |
|---|---|---|
| `version` | required, `1` | schema version |
| `project` | directory name | name in records and statuses |
| `runner` | see below | isolation defaults |
| `tiers` | 30s / 10m / 2h | the longest a tier may take, as `tiers: {pre-push: {budget: 15m}}`; a run that takes longer ends with exit 6 |
| `images` | from detection | image keys to references pinned by digest |
| `jobs` | required | the checks |
| `services` | from detection | backing containers for integration tests |
| `secrets` | none | where each secret comes from |
| `guardrails` | see below | anti-weakening rules |
| `coverage` | none | threshold for the `coverage` builtin |
| `hooks` | none | what happens before a run, after each job and after the run: [Hooks, events and reports](hooks.md) |
| `ai` | offline | paid-API protection |
| `personal_data` | none | what the `personal-data` job looks for and where: `regions` (`EU`, country codes; all when absent) and `exclude` (globs). See [Personal data](tools/personal-data.md) |
| `vms` | none | the VMs that jobs with `vm:` run in: [their fields](#vms) |
| `matrix` | none | accepted for older files, but nothing uses it: write one job per platform. `doctor` warns about it |
| `remote` | see below | the trimmed GitHub workflow |

## `runner`

| Field | Default | Values |
|---|---|---|
| `isolation` | `container` | `container`, `host`, `vm`; with `vm`, every job with a `run` must name its `vm` |
| `platform` | this machine's own | the platform of every container job that sets none, such as `linux/amd64`; jobs in the tools image, which is built for this machine, keep its own |
| `runtime` | `auto` | `auto` (docker, then podman, then nerdctl), `docker`, `podman`, `nerdctl` |
| `cpus`, `memory` | `2`, `4g` | per container |
| `timeout` | `15m` | default per job |
| `parallel` | `2` | concurrent jobs |
| `pids` | 1024 | processes in one container, 16 to 65536 |
| `registry_mirror` | none | a host, with an optional path, that Docker Hub's images are pulled from, such as `mirror.example/hub`. An image that names its own registry (`ghcr.io/…`) stays there |
| `unpinned_images` | `warn` | `warn`: `doctor` lists images without a digest; `refuse`: a job or service with one is a config error (exit 3) |
| `allow_unpinned` | none | images that need no digest and no signature, as `name`, `name:tag`, or a folder such as `ghcr.io/acme` |
| `image_signer` | none | `{identity, issuer}`: every image must carry a [cosign](https://docs.sigstore.dev/cosign/) signature by that identity, checked once per run before anything of it starts. It needs `cosign` and a digest on every image that `allow_unpinned` does not list; anything else is exit 4 |
| `image_signer.advice` | `false` | `true`: an image that is unsigned or signed by someone else is a warning, and the run goes on |
| `pull` | the runtime's own | when images are pulled: `missing`, `always`, `never` |
| `workspace` | `isolated` | `isolated`: each job gets its own copy of the project, taken after its install; `shared`: jobs use one folder and see what earlier ones wrote; `checkout`: jobs work in your checkout itself, and what they write stays there |
| `profile` | `standard` | `hardened`: no job has a network, whatever its own `network` says; installs still reach the registries |
| `allow_network` | `false` | under `hardened`, keep each job's own `network` |
| `oci_runtime` | none | what starts the containers: `runsc` for gVisor, `kata-runtime` for Kata ([Sandbox](sandbox.md#gvisor-and-kata)) |
| `apparmor` | the runtime's own | an AppArmor profile by name, such as `docker-default` |
| `tmp_noexec` | `false` | nothing in `/tmp` can be started. Compilers and test runners often do that |
| `max_timeout` | none | no job runs longer than this, whatever its own `timeout` |
| `clean_leftovers` | `false` | before a run, remove the containers a killed run of yours left behind |
| `allow_socket_mount` | `false` | lets a job set `socket: true`, which gives it control of this machine |
| `registry_allowlist` | npm, Packagist, PyPI, Go proxy, crates.io, Maven Central, Gradle, NuGet, RubyGems, pub.dev, Hex, Terraform, Debian, Alpine, OSV, and what [the project's own tools](#registries) need | hosts installs may reach; an empty list means none |

## `jobs[]`

| Field | Meaning |
|---|---|
| `name` | unique; used by `--job`, `explain`, `failures` |
| `kind` | `format`, `lint`, `typecheck`, `secrets`, `test`, `integration`, `build`, `audit`, `license`, `image-scan`, `sbom`, `coverage`, `guardrail`, `e2e`, `perf`, `migration`, `eval`, `golden`, `install`, `sast`, `custom` |
| `tiers` | any of `pre-commit`, `pre-push`, `full` |
| `run` / `builtin` | exactly one: a `sh -c` script, or a builtin (`secret-scan`, `guardrails`, `coverage`, `sbom`, `license`, `egress`, `golden`, `eval`, `versions`, `commitlint`, `personal-data`) |
| `dir` | package directory, relative to the project root; an absolute path or one that climbs out of the project (`../x`) is a config error (exit 3) |
| `install` | dependency install, run once per package per run with registry network. One that takes too long gives exit 6 and one that cannot reach the network exit 4, as for `run`; in a VM, before the job's script each time |
| `image` | image key or digest-pinned reference; a value starting with `-` is a config error (exit 3), as it is under `images:` and `services:` |
| `parser` | `generic`, `go-test`, `cargo-test`, `junit`, `sarif`, `eslint-unix`, `none` |
| `junit`, `sarif` | report globs; `junit` takes .NET's `.trx` files too. `$PROBACI_OUT` is the job's output directory. A declared report that is missing or unreadable fails the job |
| `needs` | jobs with `run:` that must pass before this one starts. If one does not, this job is skipped, and `--only-failed` runs it again. One that is not part of the run, because of its tier or `--job`, holds nothing back |
| `paths`, `affected_by` | globs for `--changed-only` (relative to `dir`, and to the root) |
| `timeout` | duration, e.g. `90s` |
| `tia` | the command `run --tia` uses in place of `run`; `$PROBACI_OUT/changed.txt` holds the changed files, with a NUL after each. [See below](#tia) |
| `retries` | 0 or 1; a pass on retry is reported as flaky |
| `secrets` | names declared under `secrets` |
| `services` | names under `services` or [built in](#services). A job starts once each of its services answers, or fails with exit 4 when one does not in time |
| `network` | `none` (default), `registry` (allowlist proxy), `open` (any host except paid APIs, and except this machine itself unless `registry_allowlist` names it; other computers on your network are not excluded) |
| `vm`, `platform` | run in a VM, or as another platform (`linux/amd64` on arm64 is emulated and flagged) |
| `tool` | executable that must exist; missing is an environment error, never a skip |
| `socket` | mount the container runtime's socket; needs `runner.allow_socket_mount` ([Sandbox](sandbox.md#jobs-that-need-containers)) |
| `env`, `explain` | extra variables; a note shown by `explain` |

### Checks that are off until you ask

`probaci init --with <name>` adds these to a new `.probaci.yml`:

| Name | Job | Does | Why it is not on by itself |
|---|---|---|---|
| `semgrep-registry` | `sast-registry`, tier full | Semgrep with its own `p/default` rules, telemetry off | the rules are fetched from `semgrep.dev` on each run, and may not be shipped with probaci |
| `fs-scan` | `fs-scan`, tiers pre-push and full | trivy on the project's files: vulnerable packages and misconfiguration, without a Dockerfile | the audit jobs read the same lockfiles |
| `osv` | `osv`, tiers pre-push and full | OSV-Scanner on every lock file it knows, against the OSV database | the audit jobs read the same lock files, and it sends the names and versions of packages to `api.osv.dev` |
| `workflows` | `workflows`, tiers pre-push and full | zizmor looks for security mistakes in GitHub workflows, offline | it reports much in older workflows |
| `grype` | `grype`, tiers pre-push and full | a second vulnerability scanner with its own database | it repeats what trivy does |

## <a name="registries"></a>Which registries a project can reach

Every project reaches the hosts in the table above. Some tools need one more, and get it only in a project where a job's `install` or `run` names the tool:

| Tool in a job | Hosts it opens |
|---|---|
| `buf` | buf.build |
| `cabal` | hackage.haskell.org |
| `cargo` | static.rust-lang.org |
| `clojure` | repo.clojars.org |
| `cpanm` | cpan.metacpan.org, cpanmetadb.plackperl.org, www.cpan.org |
| `deno` | deno.land, jsr.io, npm.jsr.io |
| `forge` | binaries.soliditylang.org, raw.githubusercontent.com, Soldeer |
| `hererocks`, `luarocks` | www.lua.org, luarocks.github.io; luarocks.org |
| `julia` | Julia's package servers |
| `kubeconform` | raw.githubusercontent.com |
| `meson` | wrapdb.mesonbuild.com |
| `mix` | builds.hex.pm |
| `nimble` | nim-lang.org, raw.githubusercontent.com |
| `opam` | opam.ocaml.org |
| `pwsh` | the PowerShell Gallery |
| `Rscript` | p3m.dev, rspm-sync.rstudio.com, cloud.r-project.org |
| `sbt` | repo.scala-sbt.org |
| `tofu` | registry.opentofu.org |

So a JavaScript project cannot reach CPAN, and a job that starts to use one of these tools needs no other change. A list of your own replaces all of it, tools included:

```yaml
runner:
  registry_allowlist: [registry.npmjs.org]
```

[Guardrails](guardrails.md) stop a branch that adds a host to such a list. `probaci privacy` prints the hosts that count for a project.

## <a name="services"></a>`services`

Name one of these in a job and it is there; `init` does so for what a project uses. All were started and used for real on 2026-12-28. MongoDB 8 refuses to start on Linux kernels 6.19.0 to 7.0.13, and a job then [says so](troubleshooting.md). It runs on 7.0.0-56 of Ubuntu 26.04, and `mongo:7` runs on all of them:

```yaml
services:
  mongo: {image: 'mongo:7', port: 27017, tmpfs: /data/db}
```

| For | Names |
|---|---|
| Databases | `postgres`, `pgvector`, `mysql`, `mariadb`, `mongo`, `cassandra`, `clickhouse`, `neo4j`, `mssql` (user `sa`), `dynamodb` |
| Caches | `redis`, `valkey`, `memcached` |
| Queues | `rabbitmq`, `kafka`, `nats`, `mosquitto` (MQTT) |
| Search | `elasticsearch`, `opensearch`, `meilisearch`, `typesense`, `qdrant`, `chroma` |
| Sign-in and secrets | `keycloak` (user `admin`), `openbao`, which also speaks Vault's API |
| Stand-ins | `mailpit` catches mail (port 1025, pages at 8025); `moto` answers like Amazon's services, S3 among them (port 5000); `elasticmq` like SQS alone (port 9324); `azurite` like Azure's storage: blobs at 10000, queues at 10001, tables at 10002 |

Two have a licence of their own:

- **`mssql`** starts only once you have read [Microsoft's licence](https://go.microsoft.com/fwlink/?linkid=857698) and accepted it for your project, with `ACCEPT_EULA: 'Y'` as below. Until then its jobs exit 4 and say so. It makes no database for you, and its image is for `linux/amd64`, so an Apple silicon Mac emulates it. It wants 2 GB of memory.
- **`dynamodb`** is Amazon's DynamoDB Local. Using it accepts [Amazon's licence](https://aws.amazon.com/dynamodb/dynamodblocallicense/). It sends no usage data, as it is started with `-disableTelemetry`.

```yaml
services:
  mssql:
    image: 'mcr.microsoft.com/mssql/server:2022-latest'
    platform: linux/amd64
    port: 1433
    env: {ACCEPT_EULA: 'Y', MSSQL_SA_PASSWORD: $PROBACI_SERVICE_PASSWORD}
```

The passwords, keys and tokens of all of them are `$PROBACI_SERVICE_PASSWORD`, which is new for each run.

One of your own is any image. `ready` is a command that succeeds inside its container once it can be used. `command` is what the image is started with, if its own default does not serve, and `platform` is for an image made for one platform only:

```yaml
services:
  broker:
    image: 'eclipse-mosquitto:2.0'
    port: 1883
    command: ['mosquitto', '-c', '/mosquitto-no-auth.conf']
    ready: ['nc', '-z', '127.0.0.1', '1883']
```

## <a name="tia"></a>Only the tests a change can break

`probaci run --tia` chooses the tests that files changed since the base branch can break. It is for while you work. Such a run is partial: it cannot be posted, is never compared with, and a push still needs the whole tier.

| Tests of | How it chooses |
|---|---|
| Go | the cache of `go test` leaves out packages that nothing changed for |
| Vitest | `vitest related` |
| Jest | `jest --findRelatedTests` |
| Bun 1.4 and newer | `bun test --changed`, which follows imports from the changed files |
| Playwright | the changed test files, when nothing else changed. Its own `--only-changed` follows what a test imports and not the pages it opens, so after any other change every test runs |
| Pest 5 and newer | `pest --tia`, with a map of which test uses which file. probaci keeps the map between runs, outside the project |
| pytest | testmon, where the project has `pytest-testmon` and runs in a container. probaci keeps its map of which test runs which line |
| Rust workspaces | cargo-nextest runs the packages that changed and those that use them, where the project has `.config/nextest.toml`. Tests in documentation all run |
| Elixir | `mix test --stale`. probaci keeps the build it compares with |
| Others | all of them run, or what the job's own `tia:` command chooses |

PHP projects with Pest 5 get an image with PCOV, which Pest needs to make its map. The first run with `--tia` runs every test to make it. After that a change to one class runs the tests of that class, and a change that no test uses runs none. A comment alone counts as no change. Pest compares with a git history of its own that probaci keeps beside the map; your repository is not touched. With Pest 4 or older, or PHPUnit, every test runs.

A run without `--tia` gives Pest 5 `--no-tia`, so a project whose `tests/Pest.php` says `pest()->tia()->always()` still runs every test before a push. Without a `composer.lock`, that needs a constraint that allows no older Pest.

`init` writes that command once and never rewrites it. Where `tests/Pest.php` says `always()` and a saved job runs Pest without `--no-tia`, `probaci doctor` warns.

With testmon and mix, too, the first run is a whole one, a change that no test uses runs none, and a test that failed is chosen again until it passes. What probaci keeps for them is thrown away when a file other than their source code changed, such as a template or a data file, as neither sees which test reads it. testmon leaves out coverage from `pytest-cov`, since some of the tests cannot reach a project's minimum. On the host every pytest test runs, because the project is at a new path each time.

Tried on 2026-12-28 with one large open-source project each, on Linux arm64. A mistake was put into one file, and what `--tia` found was compared with a whole run. networkx got `pytest-testmon` for it, and clap a `.config/nextest.toml`:

| Project | Whole run | First run with `--tia` | Nothing changed | One file changed | Failures found |
|---|---|---|---|---|---|
| spatie/laravel-data, Pest 5.5 | 1,411 tests, 21 s | 30 s | under 1 s | 116 tests, 5 s | 7 of 7 |
| networkx, pytest | 9,792 tests, 134 s | 332 s | 3 s | 49 tests, 8 s | 49 of 49 |
| phoenix, Elixir 1.18 | 1,205 tests, 57 to 113 s | 106 s | 5 s | 629 tests, 22 to 75 s | 145 of 145 |
| clap, Rust | 1,412 tests, 48 s | no map is made | not tried | 9 tests, 29 s, in a package that no other uses | 5 of 5, in one that all others use, so every test ran |

testmon makes the first run about two and a half times as long. In Rust most of the time is the compiler's.

Everything runs when a lock file, a setting or a container file changed. When a whole run later fails in a test that the choice left out, probaci says so.

## `secrets`

```yaml
secrets:
  STRIPE_TEST_KEY: {from: env}                                  # an environment variable of the same name
  DB_URL:          {from: dotenv, ref: DATABASE_URL, file: .env}
  NPM_TOKEN:       {from: keychain, ref: npm-token}             # security find-generic-password -s npm-token -w
  OPENAI_KEY:      {from: 1password, ref: op://CI/OpenAI/key}   # op read
  SIGNING:         {from: sops, ref: signing_key, file: secrets.enc.yaml}  # sops --decrypt --extract
```

A secret reaches only the job that lists it, is held in memory only, and is masked in logs, test reports, the record and the files the job leaves in `$PROBACI_OUT`. Its XML and JSON escaped forms and each line of a multi-line value are masked too; other encodings, such as base64, are not. With a `dotenv` secret, the other values of that file are masked as well when their name or shape is that of a credential. A short or plain word under such a name is masked only where it stands alone, and `true`, short numbers, names, paths and addresses without a password stay readable. Declare a value to have it masked everywhere.

## `guardrails`

| Field | Default | Meaning |
|---|---|---|
| `protected` | always includes the defaults (`.probaci.yml`, approvals, recordings, test files, snapshots, lint/format/coverage configs, workflows, agent hook configs) | extra globs |
| `approvals_file` | `.probaci/approvals.yml` | human approvals |
| `agent_identities` | none | git author names/emails whose commits cannot approve, besides those that never can: GitHub bots (`[bot]`), Claude, Cursor and OpenHands under their own addresses |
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

## `vms`

```yaml
vms:
  win11: {provider: parallels, name: Windows 11, snapshot: "{0b2c}", os: windows, ssh: ci@10.211.55.7}
jobs:
  - {name: windows, kind: test, run: dotnet test, vm: win11, tiers: [full]}
```

| Field | Values |
|---|---|
| `provider` | required: `parallels`, `vmware` or `vagrant` |
| `name` | required: the VM's name there, the path of its `.vmx` file, or the machine in the `Vagrantfile` |
| `snapshot` | required: the clean state it goes back to before each job |
| `os` | required: `linux`, `windows` or `macos` |
| `ssh` | how to reach it, as `user@address`. Parallels needs it; without it, VMware is asked for the address and `ci` signs in, and Vagrant uses `vagrant ssh` |
| `workdir` | the folder in the VM that a job runs in: `/tmp/probaci`, or `C:/probaci` in Windows |
| `dir` | for Vagrant, the folder of the `Vagrantfile` |

[Virtual machines](vms.md) says how to make one.

## `remote`

`status_context` (default `probaci/pre-push`) and `quick_test` (the fast subset the trimmed workflow runs, such as `npm run lint && npm test`; without it the workflow runs none).

## <a name="your-own-settings"></a>Your own settings

What is checked belongs to the project, in `.probaci.yml`. How fast it runs on your machine, and with which programs, is yours. `probaci config init` writes a file for that in which every line is a comment; `config edit`, `config reset` and `config restore` change it and keep copies.

| Setting | Values |
|---|---|
| `runtime` | `auto`, `docker`, `podman`, `nerdctl` |
| `oci_runtime` | `runsc`, `kata-runtime`, or another your runtime has |
| `pull` | `missing`, `always`, `never` |
| `cpus`, `memory`, `parallel` | as under `runner` |
| `state_dir` | a full path that keeps runs there instead of in each project's `.probaci/` |
| `vcs` | `git`, `hg`, `svn`, `fossil`, `bzr`, `sl`, `p4`, `cvs`: look for this one only |
| `banner` | `false` leaves out the banner of the bare command |
| `tui.theme`, `tui.refresh_hz` | `auto`, `mono` or `ascii`; 1 to 60 redraws a second |

Later wins:

1. the file for every user: `/etc/probaci/config.yml`, `/Library/Application Support/probaci/config.yml` on macOS, `%ProgramData%\probaci\config.yml` on Windows;
2. your file, whose path `probaci config init` prints;
3. the project's `.probaci.yml`;
4. the lines of the project's `.env` that begin with `PROBACI_`;
5. the environment;
6. a flag.

## Environment variables

These set the same as your own settings. A run that uses them is an ordinary run.

| Variable | Sets |
|---|---|
| `PROBACI_RUNTIME`, `PROBACI_PULL`, `PROBACI_CPUS`, `PROBACI_MEMORY`, `PROBACI_PARALLEL` | the setting of that name |
| `PROBACI_OCI_RUNTIME` | `oci_runtime`. If the project names another one, the run is partial, as with `PROBACI_PULL` and `pull` |
| `PROBACI_STATE_DIR` | `state_dir`; not read from a project's `.env` |

These change what the reviewed configuration says. **A run that uses one is partial**: it says which, never counts as the last passing run, and cannot be posted as a commit status. The git and agent hooks refuse such a run (`run --reviewed-only`), so a push needs the run the file asks for.

| Variable | Flag of `run` | Does |
|---|---|---|
| `PROBACI_NO_CONTAINER=true` | `--no-container` | runs every job on this machine |
| `PROBACI_PROFILE` | `--profile` | `standard` or `hardened` |
| `PROBACI_NETWORK` | `--network` | `none`, `registry` or `open` for every job |
| `PROBACI_ALLOW_NETWORK=true` | `--allow-network` | keeps each job's network under `hardened` |
| `PROBACI_TIMEOUT` | | the timeout of jobs without their own |
| `PROBACI_VERIFY_IMAGES` | | `off` skips `image_signer` and `unpinned_images: refuse`; `on` makes a bad signature stop the run, and leaves it a full one |

Guardrails, coverage and spending limits are in the reviewed file only. `init --env-example` lists the variables, as comments, in `.env.example`.

These say where probaci looks or writes:

| Variable | Default | What it sets |
|---|---|---|
| `PROBACI_PROJECTS` | none | the projects of a `run` without a path, separated as in `PATH` |
| `PROBACI_CACHE_DIR` | the user cache dir plus `probaci` (`~/Library/Caches/probaci` on macOS) | holds `probaci-projects`, one dependency cache per project; installs hold its lock |
| `PROBACI_CONFIG_DIR` | the user config dir plus `probaci` | where the run-record signing key and your own settings live |
| `PROBACI_LOG_DIR` | `probaci/logs` in the user state dir (`~/.local/state` on macOS and Linux) | the logs of probaci about itself and of your own runners |
| `PROBACI_NO_BANNER` | unset | any value leaves out the banner of the bare command |
| `PROBACI_PACKER_DIR` | `share/probaci/packer` beside the binary, else `vm/packer` | the Packer templates `probaci vm build` uses |
| `PROBACI_ISOLATION` | unset | `host` runs jobs on the host, honoured only inside probaci's own image (see [Installation](installation.md)) |

The install script reads `PROBACI_INSTALL_DIR` ([where it goes](installation.md#script)) and `PROBACI_NO_COMPLETIONS=1`, which leaves out the completions of your shell. The [sandbox](sandbox.md) has variables of its own.

A job finds these in its environment, beside the variables and secrets it declares:

| Variable | Holds |
|---|---|
| `PROBACI_OUT` | the folder for reports and files to keep |
| `PROBACI_SERVICE_PASSWORD` | with `services`, the password of all of them, new for each run |
| `PROBACI_AI_MODE` | with the [AI proxy](ai.md), its mode: `offline`, `local` or `live` |

[Hooks](hooks.md#commands) find more.

---

[← Docs index](../README.md#documentation)
