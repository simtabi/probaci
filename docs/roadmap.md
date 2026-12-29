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
| 2 | `--tia`: only the tests a change can break | built for Go, Vitest, Jest, Bun, Playwright, Pest 5, pytest, Rust and Elixir |
| 3 | Buildkite, Azure Pipelines and CircleCI | built, and tested with stand-ins; a real job needs an account at each |
| 4 | a VM or a rented server for each job on Linux | built: a rented server, for GitHub, and VMs of Incus. No VM has been made with it yet, only containers |
| 5 | more services for tests, each with a check that it is ready | 23 more are built, 29 in all |
| 6 | more languages | 29 more are built |
| 7 | more linters and scanners in languages probaci already knew | built |
| 8 | Jenkins, TeamCity, GoCD, Semaphore, Bitbucket, OneDev, Crow CI, HCP Terraform | looked at, and [not built](#do-not-fit-one-job-per-machine) |

## Follow-ups

These parts are built and tested with stand-ins or in small. Each still needs something that only a person can give. "Done when" is what to look for; then its line in [Limitations](limitations.md) goes away.

| Follow-up | What it needs | How | Done when |
|---|---|---|---|
| A real job at Buildkite | an account and a token | [connect it](runners.md#connect-buildkite) | a job of a pool ends there, and `probaci runners usage` counts it |
| A real job at Azure Pipelines | an organisation and a token | [connect it](runners.md#connect-azure-pipelines) | the same |
| A real job at CircleCI | an account and a token | [connect it](runners.md#connect-circleci) | the same |
| A real rented server | an account at Hetzner, about €0.02 | [a server for each job](servers.md#a-server-for-each-job) | the job ends, and Hetzner's console shows no server left |
| A comment on a merge request | a project at GitLab with a token | [reports to GitLab](hooks.md#github-and-gitlab) | a second run changes the comment of the first |
| sange starting probaci | a released sange, and a person who approves probaci in sange with a typed phrase | [sange](hooks.md#sange) | a push starts the run |
| An image of macOS | a Mac with 78 GB free | [jobs in a VM](runners.md#jobs-in-a-vm) | a job of GitHub, GitLab, Gitea and Woodpecker each ends in one |
| A real job in a Windows image | a repository with a Windows workflow | [jobs in a VM](runners.md#jobs-in-a-vm) | a GitHub job ends in it; jobs of GitLab and Gitea did |
| VMs on Linux | a Linux computer with `/dev/kvm` | [VMs on Linux with Incus](runners.md#vms-on-linux-with-incus) | `runners image build` makes one, and a job ends in a clone of it |
| PowerShell on Windows | a Windows without Git for Windows | `probaci run` in a project with a plain `go test ./...` | the job runs, and one with a pipe is refused |
| The file for GitLab | a project at GitLab with a token | [the remote workflow](trust.md#the-trimmed-remote-workflow) | a merge request without the status fails |
| Bazel, `nix flake check`, Microsoft.Testing.Platform | a real project of each | [what is recognised](detectors.md#what-is-recognised) | each passes once and fails once for a planted mistake |
| Fedora | finding out what its setup waits for | `runners vm prepare` works in a VM that you set up | an image is made without anybody there |
| Debian, Kali, Arch, Omarchy, Pop!_OS, Ubuntu 24.04, macOS before 27 | one try of each, from its installer to a job | [`runners vm prepare`](runners.md#other-systems-in-a-vm-of-your-own) works in the first three and in Ubuntu 24.04 | `image build` makes an image of each, and it has run a job |
| Images for x64 | a Mac with an Intel processor | the same | an x64 image has run a job |
| The first release | GitHub running jobs again for the organisation, then a release day | [Release](release.md) | `install.sh` and `install.ps1` download it, instead of building from the source |

## Only the tests a change can break

![A full run leaves a map of tests and files; a change then runs only the tests that use the changed file, and everything when in doubt](assets/test-selection.svg)

[Pest calls it TIA](https://pestphp.com/docs/tia), test impact analysis. Its own documentation says to use it while you work, and to run every test in CI. probaci does the same ([how to use it](configuration.md#tia)):

- `probaci run --tia` selects. Such a run is *partial*, as `--changed-only` is today: it cannot be posted as a status, and is never the run that later ones are compared with.
- The `full` tier never selects.
- Everything runs when a lock file, a setting, `.env` or a container file changed, or a file was deleted.
- The report says for each job what was chosen, or why everything ran.
- When a full run fails in a test that the last selection left out, probaci says that the selection missed it.

Built are Go, Vitest, Jest, Bun, Playwright, Pest 5, pytest with testmon, Rust workspaces with cargo-nextest, and Elixir. The others could use:

| Language | What it would use | Chooses |
|---|---|---|
| Java, Kotlin | Gradle's build cache; for Maven, its build cache extension | tasks, modules |
| Scala | sbt `testQuick`, Mill `selective.run` | classes, modules |
| .NET | `dotnet affected` | projects |
| Swift | `xcode-selective-test` | targets |
| Dart, Flutter | `melos exec --diff` | packages |
| Monorepos | Nx, Turborepo, Bazel, Pants, Mill | tasks, packages |
| Ruby, C, C++, Haskell, R, Lua and others | nothing maintained was found; whole packages, as `--changed-only` does today | packages |

## CI services

### Work today

GitHub Actions, GitLab, Gitea, Forgejo, Woodpecker, Buildkite, Azure Pipelines and CircleCI: see [your own runners](runners.md). The last three wait for their first job from a real account.

### Do not fit one job per machine

probaci starts a clean machine for each job and deletes it afterwards. That is what keeps one job's files and secrets from the next. A service fits when its agent can do one job and leave, and when something outside can ask which jobs wait.

| Service | Does one job and leaves | Says which jobs wait | What would change the answer |
|---|---|---|---|
| Jenkins | no | yes | a plugin on the server, which probaci would have to write and maintain |
| GoCD | no | yes | an elastic agent plugin on the server |
| TeamCity | no | yes | a cloud plugin on the server |
| Bitbucket | no | no | Atlassian adding both |
| Semaphore | yes | no | an address that lists waiting jobs |
| HCP Terraform | yes | not known | nothing: it runs Terraform, not a project's checks |
| OneDev | not known | not known | a look at a running server; its API is described only there |
| Crow CI | as Woodpecker | as Woodpecker | a try with its agent, as it grew out of Woodpecker |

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
| Work today | [49 kinds of project](detectors.md#what-is-recognised), from JavaScript, PHP, Python and Go to C++, Kubernetes, Scala and SQL |
| By demand | Haxe, Prolog, D, Fortran, Ada |
| A job of your own is enough | COBOL, V, Mojo, Lean, Move |

Any language works today with a job you write yourself: a command, an image, and `junit:` if the tool writes such a file. [Configuration](configuration.md) shows the fields. A language counts as supported only after a real project ran with its real tools.

## Tools

Every tool that was planned here is built: see [what is recognised](detectors.md#what-is-recognised). A tool that is missing needs a project that uses it, to try it on.

## Services for tests

| When | Which |
|---|---|
| Work today | [29 services](configuration.md#services), and any image of your own with `ready:` |

- **LocalStack** would be a choice, not the default: it needs an account, and its free plan forbids commercial use.
- **MinIO** is no longer maintained.

[← Docs index](../README.md#documentation)
