# What comes next

It lists what was researched on 2026-12-28, what of it is built, and what comes next. What is marked as built works; the rest does not yet. [Limitations](limitations.md) says what is missing in the parts that do work.

```mermaid
flowchart LR
  p1["1 Better results<br/>for today's languages"] --> p2["2 Only the tests<br/>a change can break"]
  p1 --> p5["5 More services"]
  p5 --> p6["6 More languages"]
  p1 --> p3["3 More CI services"]
  p3 --> p4["4 Runners on<br/>Linux servers"]
  p6 --> p7["7 More tools"]
  p3 --> p8["8 CI servers that<br/>need more work"]
```

| Part | What you get | State |
|---|---|---|
| 1 | results for each test in Bun, Node.js, Playwright, Rust and .NET; file and line for errors of Rust, .NET, Maven, Kotlin and Dart; known vulnerabilities in Swift, Dart and Elixir; commit statuses at GitLab | built |
| 2 | `--tia`: only the tests a change can break | built for Go, Vitest and Jest; not for Pest |
| 3 | Buildkite, Azure Pipelines and CircleCI; a quicker way to hear of GitHub's jobs | needs an account at each |
| 4 | a VM or a rented server for each job on Linux | a rented server is built, for GitHub; VMs are not |
| 5 | more services for tests, each with a check that it is ready | 14 more are built, 20 in all |
| 6 | more languages | 16 more are built |
| 7 | more linters and scanners in languages probaci already knew | built, but for mutation tests |
| 8 | Jenkins, TeamCity, GoCD, Semaphore, Bitbucket, OneDev, Crow CI, HCP Terraform | next |

## Only the tests a change can break

![A full run leaves a map of tests and files; a change then runs only the tests that use the changed file, and everything when in doubt](assets/test-selection.svg)

[Pest calls it TIA](https://pestphp.com/docs/tia), test impact analysis. Its own documentation says to use it while you work, and to run every test in CI. probaci does the same ([how to use it](configuration.md#tia)):

- `probaci run --tia` selects. Such a run is *partial*, as `--changed-only` is today: it cannot be posted as a status, and is never the run that later ones are compared with.
- The `full` tier never selects.
- Everything runs when a lock file, a setting, `.env` or a container file changed, or a file was deleted.
- The report says for each job what was chosen, or why everything ran.
- When a full run fails in a test that the last selection left out, probaci says that the selection missed it.

Built are Go, Vitest and Jest. The others could use:

| Language | What it would use | Chooses |
|---|---|---|
| PHP | Pest 5 `--tia`, with PCOV or Xdebug | tests |
| JavaScript, TypeScript | `vitest related`, `jest --findRelatedTests`, `playwright test --only-changed`, `bun test --changed` | test files |
| Python | `pytest --testmon` | tests |
| Go | the cache of `go test` | packages |
| Rust | `cargo nextest run -E 'rdeps(…)'` | crates |
| Java, Kotlin | Gradle's build cache; for Maven, its build cache extension | tasks, modules |
| Scala | sbt `testQuick`, Mill `selective.run` | classes, modules |
| .NET | `dotnet affected` | projects |
| Swift | `xcode-selective-test` | targets |
| Elixir | `mix test --stale` | test files |
| Dart, Flutter | `melos exec --diff` | packages |
| Monorepos | Nx, Turborepo, Bazel, Pants, Mill | tasks, packages |
| Ruby, C, C++, Haskell, R, Lua and others | nothing maintained was found; whole packages, as `--changed-only` does today | packages |

## CI services

### Work today

GitHub Actions, GitLab, Gitea, Forgejo and Woodpecker: see [your own runners](runners.md).

### Fit as they are

| Service | One job per runner | How to see waiting jobs | To try it |
|---|---|---|---|
| Buildkite | `--acquire-job`, with a token for that job only | its Stacks API | an account |
| Azure Pipelines | `run.sh --once` | an address that Microsoft does not document | an account; one job at a time is free |
| CircleCI | `single-task` mode | a count for each resource class | an account; free plan |

### Fit with more work

| Service | What is in the way | Its server can run in a VM |
|---|---|---|
| Semaphore | no way found to see which jobs wait | yes |
| Jenkins | no mode for one job; needs a plugin on the server | yes |
| TeamCity | no mode for one job | yes, free for 3 agents |
| GoCD | no mode for one job | yes |
| Bitbucket | no mode for one job, and none found to see which jobs wait | no |
| OneDev, Crow CI | their source has to be read first | yes |
| HCP Terraform | runs Terraform only; its agent has a mode for one run | no |

### Do not fit

| Why | Which |
|---|---|
| closed, archived or closing | Cirrus CI, JetBrains Space, Earthly, Vela, Agola, Brigade, Strider, AWS CodeCatalyst, Bamboo for new customers |
| the company runs the machines | Google Cloud Build, AWS CodeBuild, Xcode Cloud, Depot, Codemagic, Expo EAS, Nx Cloud |
| Kubernetes is the runner | Tekton, Argo Workflows, Prow, Codefresh, Actions Runner Controller, env zero, Screwdriver |
| a runner stays for many jobs, or is made by the server itself | Concourse, Drone, Harness, Buildbot, AppVeyor, Travis CI Enterprise, OVH CDS |
| there is no runner to register | SourceHut, Laminar, Radicle CI, Zuul, AWS CodePipeline |
| a tool inside a job | Dagger |
| paid plans only | Spacelift, Pulumi's runner, Appcircle |

Bitrise, Octopus, Kraken CI and Scalr have agents too; none has a known mode for one job.

## Languages

| When | Which |
|---|---|
| Work today | [36 kinds of project](detectors.md#what-is-recognised), from JavaScript, PHP, Python and Go to C++, Kubernetes, Scala and SQL |
| By demand | Meson, PowerShell (its image is not made for arm64), GraphQL, Groovy, OCaml, Zig, Solidity, Lua, CloudFormation, Bicep, Nix, Bazel |
| A job of your own is enough | Nim, D, Fortran, Ada, COBOL, Haxe, V, Mojo, Lean, Move, Prolog |

Any language works today with a job you write yourself: a command, an image, and `junit:` if the tool writes such a file. [Configuration](configuration.md) shows the fields. A language counts as supported only after a real project ran with its real tools.

## Tools

| Language | Next |
|---|---|
| PHP | Pest's TIA, Infection |
| Python | tox, nox |
| Rust | cargo-nextest, cargo-deny |
| Java, Kotlin | detekt, ktlint, Checkstyle, SpotBugs, Spotless |
| Any | `pre-commit` |

## Services for tests

| When | Which |
|---|---|
| Work today | [20 services](configuration.md#services), and any image of your own with `ready:` |
| Then | DynamoDB Local, ElasticMQ, Azurite, SQL Server, Mosquitto, Typesense, Chroma, Keycloak, OpenBao |

- **LocalStack** would be a choice, not the default: it needs an account, and its free plan forbids commercial use.
- **MinIO** is no longer maintained.

[← Docs index](../README.md#documentation)
