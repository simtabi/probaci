# Architecture

probaci is five parts around one data model: detectors read a project, the config records what to run, the planner selects jobs, runners execute them in clean environments, and reporters turn results into evidence.

```mermaid
flowchart LR
  detect --> init --> config[".probaci.yml<br/>protected"]
  config --> plan["plan<br/>picks the jobs"]
  plan --> builtin["built-in checks<br/>on the host"]
  plan --> container["container<br/>new for each job"]
  plan --> host["host<br/>in the snapshot"]
  plan --> vm["VM<br/>reset to its snapshot"]
  builtin --> report
  container --> report
  host --> report
  vm --> report
  report --> record["record.json<br/>signed"]
  report --> others["report.json, JUnit,<br/>SARIF, summary"]
```

| Part | What it does |
|---|---|
| Built-in checks | guardrails, secret scan, SBOM, licences, coverage, goldens, evals and egress, in probaci itself |
| Container | a fresh `run --rm` for each job, with Docker, Podman or nerdctl |
| Host | the snapshot of the run on this machine, or inside the probaci image |
| VM | reset to a snapshot, start, copy in over SSH, run, copy out |
| Hooks | commands and messages before a run, after each job and after the run ([Hooks](hooks.md)) |
| Web UI, MCP server, `tui` | other ways to start a run and read it; they call the same code as `run` |
| Personal data | `internal/personal` finds likely personal data in files; it knows the forms, check digits, words and laws, and never returns a value ([Personal data](tools/personal-data.md)) |
| Your own runners | a part of its own, `internal/fleet`: it waits for jobs of a CI service and starts a VM, a container or a rented server for each ([Your own runners](runners.md)) |

Source layout: `src/` is the Go module (`github.com/simtabi/probaci/src`), `src/cmd/probaci` is the entry point and every package lives in `src/internal/`.

## Detectors

`internal/detect` walks the project (depth 6, skipping dependency, build and fixture directories) and asks every registered `Detector` about every directory. A detector returns a `Package`: languages, package managers, lockfiles, version files, frameworks, test frameworks, linters, formatters, build commands, backing services, target platforms, LLM SDKs and suggested checks. Detectors that implement `WorkspaceDetector` also report monorepo tooling.

| Detector | Recognises |
|---|---|
| node | npm, pnpm, yarn, bun; vitest, jest, mocha, playwright, cypress, `node --test`, `bun test`; eslint, biome, oxlint, xo, standard, prettier; React, Next, Vue, Svelte, Angular, Express, Nest, Electron, React Native; pnpm/npm/yarn/bun workspaces, Turborepo, Nx, Lerna, Rush |
| php | Composer, Laravel, Symfony; Pest, PHPUnit; Pint, PHP-CS-Fixer, PHPStan/Larastan; migrations; Composer path repositories |
| python | pip, uv, poetry, pipenv; pytest; ruff, black, mypy, pyright; Django, FastAPI, Flask, Airflow, dbt |
| go | modules, `go.work`, `replace => ../x`; gofmt, vet, golangci-lint, govulncheck |
| rust | Cargo, workspaces; rustfmt, clippy, cargo-audit |
| jvm | Maven (and `mvnw`), Gradle (and `gradlew`), Kotlin, Spring Boot, Android |
| dotnet | solutions and projects in C#, F# and Visual Basic (a project under a solution is not double-counted) |
| ruby | Bundler, Rails, RSpec, minitest, RuboCop, bundler-audit |
| swift | SwiftPM, Xcode projects; trivy on `Package.resolved`; iOS/macOS targets flagged as needing macOS |
| dart | Dart and Flutter; trivy on `pubspec.lock` |
| elixir | Mix, Phoenix, Credo, mix_audit; trivy on `mix.lock` |
| infra | Terraform (fmt, validate, tflint), Helm, Pulumi, Ansible |
| docker | Dockerfiles: hadolint, trivy, and a warning for any base image not pinned by digest |
| shell | shellcheck, shfmt |
| deno, scala, clojure, haskell, erlang, gleam, crystal, julia, r, perl | the format, check and test commands of each |
| cmake, meson | C and C++: the build, tests, clang-format, clang-tidy |
| zig, nim, ocaml, lua, powershell, solidity | formatter or linter, build and tests, with a toolchain from PyPI, LuaRocks or an image where there is no official one |
| kubernetes, opentofu | kubeconform and other checks of manifests; format, validation and tests |
| protobuf, sql, openapi | Buf, SQLFluff, Redocly |
| repo | CI files of 12 platforms: actionlint for GitHub, Gitea and Forgejo, YAML syntax only for the others, a Jenkinsfile only detected; `versions`; yamllint, pre-commit and commitlint where the project configures them |
| semgrep | the project's own Semgrep rules (`.semgrep.yml`, `.semgrep/`); none are shipped |

Workspace-internal dependencies (`workspace:*`, Composer path repositories, Go `replace` to a path) become `affected_by` globs, so `--changed-only` rebuilds dependents of a changed package. The modules of a Maven or Gradle build and the members of a Cargo workspace have no jobs of their own, as the root's commands check them; `probaci detect --json` shows the root as `covered_by`. Adding an ecosystem is [one file and one line](detectors.md).

## Existing CI import: translate, not act

`internal/ghimport` translates each job in `.github/workflows`, `.gitea/workflows` and `.forgejo/workflows` into a probaci job in the full tier, named `gha:<workflow>:<job>`, `gitea:...` or `forgejo:...`:

- Each `run:` step runs in a shell of its own with its `env`, `working-directory` and `continue-on-error`, and with its `timeout-minutes` where the image has `timeout`.
- A composite action in the project (`uses: ./path`) becomes its steps, with its inputs and their defaults. A reusable workflow in the project becomes its jobs in place of the job that calls it, named after both, such as `gha:ci:tests:unit`, with the inputs and secrets that are passed. They may call others, up to 10 deep and 500 calls in all; one that calls itself is refused. A workflow that only others call is not imported a second time by itself.
- `${{ }}` with a value that is known at `init` is written out in commands, `env`, `with`, directories and the matrix. `github.workspace` and `runner.temp` become the variables of the run. After a step that writes to `GITHUB_ENV`, `env` counts as unknown.
- Aliases and merge keys are written out first.
- Each combination of a matrix, after `exclude` and `include`, becomes a job, up to 32. Combinations that do the same here are imported once. Those for macOS or Windows are left out when others run on Linux. Values keep their YAML type, so `false` is false in an `if:`.
- Setup actions choose the image, with the version they name; one for a second language is listed, as a job has one image. The options of the golangci-lint and hadolint actions are used where they have a counterpart, and listed where not. A job whose `working-directory` is outside the project, or known only on GitHub, is left out and listed. Service containers become services, and `${{ secrets.X }}` becomes a declared secret read from the environment.
- Every job has `GITHUB_ACTIONS`, `GITHUB_JOB`, `GITHUB_WORKFLOW`, `GITHUB_WORKSPACE`, `RUNNER_OS`, `RUNNER_TEMP` and the files behind `GITHUB_ENV`, `GITHUB_OUTPUT` and `GITHUB_PATH`. What a step, or a script it starts, writes to `GITHUB_ENV` and `GITHUB_PATH` reaches the steps after it. `RUNNER_OS` is `Linux` unless a step of a Windows or macOS job names it.
- `needs` becomes `needs`. An `if:` that is false for a pull request leaves its step or job out. A workflow that others call is read as for a pull request.

The jobs are a copy. When a workflow changes, `probaci doctor` names the jobs that are new or gone, and those whose steps, directory, image, platform, `env`, `needs`, service names or secrets differ, or that may take longer than the workflow lets them; `probaci detect --json` prints the new ones. A workflow that lets a job take longer than before is not one of them, and the job keeps its shorter limit. It cannot tell a change in the workflow from one made to the job in `.probaci.yml`, except for lines put before the steps, a shorter timeout, and an image where the workflow has none it can use, nor a new job from one left out on purpose, so such a project gets the warning each time and `doctor --strict` exits 4. The image of a service is not compared.

Everything that cannot be translated is listed, never dropped: actions and reusable workflows of other repositories with no local equivalent, local actions that are not composite, non-POSIX shells, `${{ }}` expressions whose value is not known, and macOS or Windows `runs-on`, which need a VM.

The research for this ([research](research.md#act)) found act v0.2.96 current and maintained, but without OIDC, `timeout-minutes`, `concurrency`, `continue-on-error`, environments or cross-run artifacts, with no VM for macOS or Windows, and needing the host Docker socket. Delegating to act would also put the job outside probaci's isolation, secret masking, guardrails and reports. So probaci translates, lists what it could not, and leaves act as something a user may still call from a job of their own.

## Config

`.probaci.yml` (schema version 1, [reference](configuration.md)) is validated twice: against the JSON Schema in `docs/schema/probaci.schema.json` (also embedded and printed by `probaci schema config`), then by strict decoding and cross-field checks (unknown services, undeclared secrets, retries above 1). Its sha256 over the effective config goes into every run record and commit status.

Tiers, guardrails and spending caps exist only in this file. No flag, environment variable or personal setting changes them. A few flags and variables do change how jobs run, such as `--skip` and `--no-container`; a run that uses one is partial, says so, and never counts as a pass that can be posted ([Configuration](configuration.md#environment-variables)). The file is a protected path, so changing them is a diff the guardrails flag and a person has to approve.

## Runners

Every run starts clean:

- **Snapshot.** The working tree (tracked plus untracked-not-ignored files) or, with `--staged`, exactly the git index, is copied into `.probaci/runs/<id>/work`. Jobs never run in the user's checkout, and the snapshot is deleted when the run ends.
- **Submodules.** Git submodules are part of the copy, nested ones too. One that is at its recorded commit without changes is written from that commit, so an edit hidden from git is not tested. One with changes is copied as it is on disk, the run says so, and its result cannot be posted. `--staged` and `--committed` always take the recorded commit. Everything is read from local git; when the commit is not there, the run stops and names the command that fetches it.
- **Tools that do not know the proxy are told in their own way**: Java by its settings, Maven by a settings file, and sbt, which cannot send a password, by a small relay inside the job's container.
- **Hooks are jobs or messages.** A command runs in the same sandbox as a job. A message is sent by probaci itself, and only when the hook is the same in the commit the branch started from, so a branch cannot send results or secrets elsewhere.
- **A service is asked whether it is ready** before a job that needs it starts. One that stops says why at once.
- **Install once per package per run** with `network: registry` (through the egress proxy) and the shared cache lock; checks then run with `network: none` by default.
- **A copy per job.** After its install a job gets its own copy of the snapshot and works there, as on a hosted CI service, so it cannot change what another job tests. On APFS, Btrfs and XFS the copy shares its disk blocks until something changes. Hand files over through `$PROBACI_OUT` or build them again; a project whose jobs need one folder sets `runner.workspace: shared`.
- **Container.** Each job is a fresh `run --rm` named `probaci-<run>-<job>`, with `--cap-drop ALL`, `--security-opt no-new-privileges`, `--pids-limit` (1024 by default), CPU and memory limits, the host user's uid, a tmpfs `/tmp`, the job's copy at `/work` and `$PROBACI_OUT` at `/out`. The host runtime socket is mounted only into a job with `socket: true`, which also needs `runner.allow_socket_mount`. Services run on a per-run `--internal` network.
- **VM.** Reset to the configured snapshot (`prlctl snapshot-switch`, `vmrun revertToSnapshot`, `vagrant snapshot restore`), start, copy the snapshot in over SSH as a tarball, run, copy outputs back, stop.
- **Host.** Inside the probaci image, or when configured; only the variables a job declares reach it.

Concurrency: each git worktree has its own `.probaci/`, every run has a unique ID and directory (`O_EXCL` creation), container and network names carry the run ID, and each project's dependency cache and each VM are guarded by a lock the operating system drops when the process ends. Cancelling (Ctrl-C, SIGTERM or MCP cancellation) kills the job's process group or removes its container, and still writes a record with exit code 7.

## Reporters

| Output | Where | For |
|---|---|---|
| Run record | `runs/<id>/record.json` | reviewers: config hash, commit, dirty flag, images, every job, every executed test, guardrails, egress, AI spend, record hash, ed25519 signature |
| Compact agent report | `runs/<id>/report.json`, stdout with `--json` | agents: capped size, file/line/rule/test/message/next |
| JUnit XML | `runs/<id>/junit.xml` | CI dashboards |
| SARIF 2.1.0 | `runs/<id>/results.sarif` | editors, code scanning |
| Coverage | per job, checked by the `coverage` builtin | Go profiles, lcov, Cobertura |
| Human summary | stdout, `runs/<id>/summary.txt` | people |
| Status, comment, webhook | GitHub, GitLab, a chat or sange, through [hooks](hooks.md) and `probaci status post` | reviewers and teams |
| Web pages | [`probaci serve`](tools/web-ui.md) | people, while a run goes on and afterwards |

Parsers turn tool output into failures: JUnit XML, TRX (.NET), SARIF, `go test -json`, the text of `cargo test`, and a generic `file:line[:col]: message` parser that covers go vet, eslint (unix), ruff (concise), phpstan (raw), shellcheck (gcc), tsc, rubocop (emacs), oxlint, xo, standard, rustc, clippy, rustfmt, MSBuild, `dotnet format`, Maven, Kotlin, `dart analyze` and most other compilers. Warnings are listed only when there is no error. A failing job with no recognisable lines still yields a failure with the tail of its log, so nothing fails silently. A job whose network access failed (DNS, TLS, refused connections) is reported as an environment error, because fixing code would not help.

## Why the guardrails are diff-based

A weakening is a change, so probaci compares the working tree with the commit it forked from the base branch, file by file, under the settings that were in force there, and checks the test count against the last passing run of the same tier. See [guardrails](guardrails.md).

---

[← Docs index](../README.md#documentation)
