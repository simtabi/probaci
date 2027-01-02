# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

The first release. probaci runs a project's whole CI on your own computer before you push, and can run the jobs of GitHub and
other CI services there too.

- **Checks before a push**: `probaci setup` prepares a project in one step, for 49 kinds of project; `probaci run` runs it in containers, VMs or directly.
- **Guardrails** that notice when a check was weakened to make it pass, for people and coding agents alike.
- **Your own runners** for GitHub, GitLab, Gitea, Forgejo and Woodpecker, and, not yet tried with a real account, Buildkite, Azure Pipelines and CircleCI.
- **A web UI, an MCP server and hooks** that send the results on.
- [Limitations](https://github.com/simtabi/probaci/blob/main/docs/limitations.md) says what it cannot do yet. Everything below is the full record.

### Whole runs of Pest

- **A run without `--tia` gives Pest 5 `--no-tia`**, so a project that turns TIA on for every run replays no results before a push.

### More checks

- **composer-dependency-analyser and Pest's type coverage** where a PHP project requires them.
- **typos, markdownlint-cli2 and lychee** where a project has their configuration.
- **`probaci doctor` warns of a saved Pest job that can replay results.**

### Scripts around a job

- **A pool of VMs takes `--before-job`, `--after-job`, `--on-start` and `--on-end`**, scripts run in each clone or on this
  computer when a clone starts and ends.

### Taking over from ci-vm

- **The page Coming from ci-vm** has the steps, the differences and the set-up of the tools ci-vm's VM had.
- **A VM that probaci never readied is not cloned**, for GitHub either. A VM from ci-vm needs `probaci runners vm prepare`
  once, which also takes away what ci-vm's jobs left in it.
- **Linux images have SQLite, autoconf, automake and file**, and with `--languages` PHP's SQLite, bcmath and intl
  extensions.
- **`runners import ci-vm` refuses a value ci-vm cannot have**, and shortens a limit over 22 hours to 22 hours.
- **`vm prepare`, `image refresh` and `image remove` take `--dry-run`.**
- **`runners pins --check` compares every download that a GitHub release serves**, and names those it cannot compare.

### Weakened checks and failed tests

- **A squash merge of a bot's pull request no longer fails the base branch with `approval-invalid`.** An approvals file that does not count fails a run only when there is a finding it could lift, or when it is not what the base branch holds. It still approves nothing.
- **A rule switched off in a tool's own configuration fails the guardrails** (`check-switched-off`): ESLint's `off`, mypy's `strict = false`, a cop that is not enabled, a linter taken out of a list, and the same in Biome, stylelint, TypeScript, Ruff, Flake8, PHPStan, golangci-lint, Dart and Cargo.
- **A weakened script that a job calls does too** (`job-script-weakened`): shell scripts, targets of a Makefile, and scripts of `package.json` and `composer.json`, with what they call. Limits written as a list, such as `max-lines: [error, 300]`, and RuboCop's `Max` are compared.
- **`probaci run --only-failed` runs only the tests that failed** in jobs that are a plain call of `go test`, pytest, Vitest, Jest, Pest or PHPUnit. When one of them does not run by its name, the whole job runs.
- **`run --tia` works in Elixir projects with dependencies that have a `priv` or `src` folder**, such as Phoenix. The job failed there after all tests passed.
- `make container-check` also covers services, installs and replayed AI calls.
- The tools image builds without the `SHELL` warning of Podman and the `debconf` warnings of apt.

### Personal data, submodules, and more of your workflows

- **Likely personal data in files is found** by the new `personal-data` job, which `config init` adds to the full tier: identity, tax, social security, health and bank numbers of the United States, the EU, the United Kingdom and more than 30 other countries, by form, check digit and a word nearby, and columns of contact details, birth dates or health in CSV, JSON and SQL files. Each finding names the country and the laws, never the value. `personal_data.regions` and `personal_data.exclude` narrow it.
- **The import of GitHub, Gitea and Forgejo workflows follows local composite actions and local reusable workflows**, with inputs, defaults, secrets and nesting, and works out more `${{ }}` expressions: inputs, `env`, `format`, `join`, `fromJSON`, `toJSON` and lists in `contains`. `probaci doctor` may name jobs that were imported before as changed, until they are imported again.
- **Git submodules are part of a run**, each at its recorded commit, or as it is on disk when it has changes. Nothing is fetched.

### GitLab, Linux and Windows

- **GitLab: `runners check` reads `.gitlab-ci.yml`**, with included files, child pipelines, `extends`, `!reference`, `default` and `parallel: matrix`, and names tags that no pool has.
- **GitLab: `remote logs` follows child pipelines**, also those of a parent that GitLab calls passed, and says which it did not follow.
- **GitLab: `remote workflow --gitlab`** prints a file that verifies the posted status and repeats the cheap checks.
- **Windows without Git for Windows.** Jobs of plain commands run in PowerShell; a job that needs sh ends with exit 4 before a part of it ran. The checks of free disk space work on Windows too. Neither was run on a real Windows yet.
- **VMs for jobs on Linux come from [Incus](https://github.com/simtabi/probaci/blob/main/docs/runners.md#vms-on-linux-with-incus)**: images, clones and pools, as with VMPal on a Mac. A clone reaches the internet, but not the computer, its network or other clones.
- **`runners vm prepare` takes Debian, Ubuntu 24.04, Kali and Arch** too, and systems built on them.
- Docker starts in an image or VM of CentOS Stream or Fedora that had no `iptables`.

### More tests chosen by a change

- **Six more kinds of project** in `init`: GraphQL, Groovy scripts and Jenkinsfiles, CloudFormation and SAM, Bicep, Nix and Bazel.
- **`probaci run --tia` chooses tests of Bun and Playwright too**: Bun's by what they import, Playwright's among the changed test files when nothing else changed.
- **`--changed-only` knows more of a JavaScript workspace**: dependencies with a plain version, peers, `paths` of tsconfig.json, imports by path, tasks and shared files of turbo.json, and Nx's `implicitDependencies`, tags and `namedInputs`. In every language, a change now also reaches the packages that use it through another.
- **.NET tests on Microsoft.Testing.Platform give a result for each test**, and so do several projects without a solution, which failed before because `dotnet` asked which one was meant.
- **`probaci run --tia` chooses tests of Python, Rust and Elixir too**: with testmon, with cargo-nextest in a workspace, and with `mix test --stale`. A failing test is chosen again until it passes, and everything runs when a file changed that the tool does not follow.
- **The hooks of `pre-commit`** run as a job of their own where a project has `.pre-commit-config.yaml`, whose changes the guardrails watch.

### More tools and services

- **More tools run by themselves** where a project sets them up: cargo-nextest and cargo-deny, tox and nox, Infection, and Checkstyle, SpotBugs, Spotless, ktlint and detekt with Gradle or Maven. A failure names the file and line where the tool does.
- **Seven more services for tests**: ElasticMQ, Azurite, Mosquitto, Typesense, Chroma, Keycloak and OpenBao.
- **SQL Server and DynamoDB Local**, each under its maker's licence. SQL Server starts only once a project accepts it with `ACCEPT_EULA: 'Y'`.
- A service can have a `command`, which its image is started with, and a `platform`.
- The settings files of these tools are protected like those of the others, and a lower `minMsi` or `minCoveredMsi` of Infection fails the guardrails.

### Found by trying the release

- probaci compiles for 32-bit Linux and Windows again. A number too large for them had broken it, and a test now builds both.
- The documentation was read against the program: the architecture page has every detector and the parts for runners and the browser, and [Configuration](https://github.com/simtabi/probaci/blob/main/docs/configuration.md) the fields of `tiers` and `vms` and every environment variable, which a test now checks.
- The help of `runners`, `status` and `remote` names all the services they work with, not only GitHub.
- `SECURITY.md` names GitHub's private vulnerability reporting, which is on, and `docs/release.md` every system that is built.

### Failures that say more

- **A flaky job names the tests that failed at first**, instead of only saying that some did.
- A job that times out says so when the computer was busy with other work, as another try may be enough then.
- A job that fails without printing anything says that.
- `runners image build`, `image refresh` and `vm prepare` start a VM once more when it did not start, before they give up.
- shellcheck reads `install.sh` and the two scripts that fill a VM image, for Linux and macOS, before each commit.
- Comments on pull requests were tried at GitHub: the second run changed the comment of the first.
- [Follow-ups](https://github.com/simtabi/probaci/blob/main/docs/roadmap.md#follow-ups) lists what is built and still waits for an account, a computer or a decision.

### Three more CI services, seven more languages, and Pest's test selection

- **Your own runners serve [Buildkite](https://github.com/simtabi/probaci/blob/main/docs/runners.md#connect-buildkite), [Azure Pipelines](https://github.com/simtabi/probaci/blob/main/docs/runners.md#connect-azure-pipelines) and
  [CircleCI](https://github.com/simtabi/probaci/blob/main/docs/runners.md#connect-circleci)**: `runners connect buildkite|azure|circleci`, in the terminal and in the browser, one job for each
  VM. Images hold CircleCI's runner too. They were tested with stand-ins for the servers; no job of a real account has run yet.
- **Seven more kinds of project** in `init`: Lua, Meson, Nim, OCaml, PowerShell, Solidity and Zig. Each ran with its real tools and with a planted mistake.
- **`probaci run --tia` works with Pest 5.** probaci brings an image with PCOV and keeps Pest's map between runs.
- **Changed: a project reaches only the registries its own tools need.** Hosts such as CPAN or Hackage are open only where a job uses their
  tool ([list](https://github.com/simtabi/probaci/blob/main/docs/configuration.md#registries)).
- Failures are read from the output of Zig, Nim, dune, Alcotest, Foundry, `forge fmt` and gosec.
- **A job of Go tests that is cut off names the tests that were still running**, so a hang is found without reading the log.
- **Tried for real:** webhooks with Mattermost, results in sange, MongoDB, and `install.ps1` building from the source on Windows 11.
- The docs say why Jenkins, TeamCity, GoCD, Bitbucket, Semaphore, HCP Terraform, OneDev and Crow CI [cannot be connected](https://github.com/simtabi/probaci/blob/main/docs/runners.md#other-services).

### Hooks, one-step setup, more languages, and rented servers

- **[Hooks](https://github.com/simtabi/probaci/blob/main/docs/hooks.md)**: `hooks:` starts commands, sends webhooks (JSON, Slack or Discord, signed if you want) or reports to GitHub,
  GitLab and sange before a run, after each job and after the run. A hook that a branch adds or changes sends nothing until it is merged.
  `probaci notify` shows or sends a test message.
- **`probaci setup`** prepares a project in one step, and the install scripts build probaci from the source while there is no release.
  FreeBSD, and Linux on riscv64, ppc64le and s390x, are new.
- **`probaci run --tia`** runs only the tests a change can break, for Go, Vitest and Jest. It is for while you work and never enough to push.
- **16 more kinds of project** in `init`: C and C++ with CMake, Clojure, Crystal, Deno, Erlang, Gleam, Haskell, Julia, Kubernetes, OpenAPI, OpenTofu, Perl,
  Protobuf, R, Scala and SQL. Each ran with its real tools ([list](https://github.com/simtabi/probaci/blob/main/docs/detectors.md#what-is-recognised)).
- **More tools**: Psalm, PHP_CodeSniffer, Deptrac, Rector, stylelint, knip, ty, pyrefly, Bandit, Brakeman, Sorbet and Dialyzer where a project uses
  them; OSV-Scanner and zizmor with `init --with osv,workflows`.
- **20 services for tests**, 14 of them new, each with a check that it is ready. `ready:` does the same for an image of your own. MariaDB and
  OpenSearch projects are tested with those, no longer with MySQL and Elasticsearch.
- **[A rented server for each job](https://github.com/simtabi/probaci/blob/main/docs/servers.md#a-server-for-each-job)** of GitHub: `runners pool add --backend server`, at Hetzner Cloud.
- **[Privacy and compliance](https://github.com/simtabi/probaci/blob/main/docs/privacy.md)**: `probaci privacy` lists what is kept and what leaves this computer. `clean --baselines` removes every
  run. The page names the controls that help with HIPAA, FERPA and the GDPR.
- **Fixed: Maven, Gradle, Poetry, Pipenv, uv, Ruby and Elixir projects could not install in a container**, as their images lacked the tool, a
  compiler or certificates, or the tool did not know of probaci's proxy.
- **Fixed: PHP projects needed an image of their own**, because the default one has no Composer.
- **Fixed: images with a program of their own as entry point** (Terraform, Buf) could not run a job.
- Failures are read from the output of RSpec, ExUnit, RuboCop, Sorbet, Gleam, Erlang, Clojure, Julia, Perl, R, SQLFluff, Terraform, OpenTofu and Redocly.
- **Fixed: a service that stops** is reported at once with its last words, not after two minutes.
- When a registry's download limit stops a job, probaci says so and names the ways out.

### Better results in more languages, and statuses at GitLab

- **`probaci status post` works with GitLab**, on gitlab.com or, with `--api-url`, on a server of your own. It needs `GITLAB_TOKEN`
  with the `api` scope.
- **A result for each test** of Bun, Node's own test runner, Playwright, `cargo test` and .NET. `parser: cargo-test` is new, and
  `junit:` takes `.trx` files.
- **File and line for the errors** of rustc, clippy, rustfmt, MSBuild, `dotnet format`, Maven, Kotlin, `dart analyze`, oxlint, xo and
  standard. The same line is listed once, and warnings only when there is no error.
- `init` runs oxlint, xo and standard where a project uses them, checks the lock files of Swift, Dart and Elixir for known
  vulnerabilities, finds Visual Basic projects, and finds the services that .NET, Swift and Dart projects need.
- **Fixed: .NET and Swift could not download their packages in a container.** probaci's proxy did not ask for the job's name the way
  they expect, so every download was refused with status 407.
- **Fixed: `cargo fmt` and `cargo clippy` could not run in a container.** The official Rust image has neither, so the install step
  fetches them once.
- `probaci runners doctor` asks GitHub until when it accepts the runner probaci uses, instead of only estimating it.

### Where jobs can run, and what comes next

- **[Servers that save CI minutes](https://github.com/simtabi/probaci/blob/main/docs/servers.md)** lists hosted prices, servers to rent and managed runners, with and without AI,
  when one pays off, and how the result reaches GitHub or GitLab.
- **[What comes next](https://github.com/simtabi/probaci/blob/main/docs/roadmap.md)** lists CI services, languages, tools, services and test selection that are planned or do not
  fit. The guides have diagrams now.

### How long jobs wait for a runner

- **`probaci runners usage`** and the *Usage* page say how long jobs waited for a runner, on average and at most, by pool, by day
  and for each job. It is known for GitHub and GitLab; a job where it is not is left out of the average.
- The docs say what is not there yet: connections to Buildkite, Azure Pipelines and Bitbucket, a macOS image made from start to
  end, and the systems that were not tried.

### Images of CentOS Stream, and runners from Go

- **`probaci runners image build --system centos`** makes an image of CentOS Stream with the same runners and tools as Ubuntu's,
  and Docker from its makers. `runners vm prepare` takes a VM of yours with CentOS Stream or Fedora.
- **`ServeRunners`** and **`Pools`** in the Go package `pkg/probaci` serve your pools from a program of your own.

### Your own runners stay up by themselves

- **`probaci runners service install`** has this computer start `probaci runners up` now, whenever you log in, and again after a
  failure: with launchd on macOS, systemd on Linux and the Task Scheduler on Windows. It needs no administrator, and refuses a
  token kept in a variable. `service status` says how it is doing, `service uninstall` lets running jobs finish first.
- While a job runs, `up` keeps a Mac from going to sleep by itself.
- **`probaci runners usage`** adds up the jobs that were done, by pool and day, and what GitHub's own runners would have cost.
- **New pages**: *Home* shows what needs a look, the projects and the runners; under *Runners* are *Activity*, *Usage* and
  *Health*. The page of a project moved from `/` to `/project`, and old addresses with `?project=` lead there.

### Your own runners do the jobs of Woodpecker

- **`probaci runners connect woodpecker acme/widgets`** adds a private repository, or an organisation with `--org`, on a
  server you name with `--api-url` and `--agent-address`. Pools, `up`, `doctor`, the logs, `usage` and the web pages work as
  they do for the others, and each workflow runs in a new clone of a VM with Ubuntu or macOS.
- Labels are `KEY=VALUE` there. The agent's token is gone from the clone before the workflow begins, and an agent gets no
  more work before it is removed.

### Your own runners do the jobs of Gitea and Forgejo

- **`probaci runners connect gitea acme/widgets`** and **`connect forgejo`** add a private repository, or a private
  organisation with `--org`, on a server you name with `--api-url`. Pools, `up`, `doctor`, the logs and the web pages work as
  they do for GitLab, and each job runs in a new clone of a VM.
- The runner's registration is gone from the clone before the job begins, and an idle runner is removed only once it is sure
  to have no job; for Forgejo, [as far as it can say](https://github.com/simtabi/probaci/blob/main/docs/limitations.md).
- `runners check` reads `.gitea/workflows` and `.forgejo/workflows` too.

### Your own runners do GitLab's jobs

- **`probaci runners connect gitlab acme/widgets`** adds a private GitLab project, or a group with `--group`, on gitlab.com or
  a server of your own (`--api-url`). Pools, `up`, `doctor`, the logs and the web pages work as they do for GitHub.
- Each job runs in a new clone of a VM, which holds GitLab's runner since images do. Containers are for GitHub only.
- The runner's registration is gone from the clone before the job begins, and a runner is paused before it is removed, so
  no job is cut off. Tokens of GitLab's runners (`glrt-`) are masked in what probaci prints.

### Images with every runner in them

- **`probaci runners image build` makes the VM that jobs get a clone of.** It holds the runners of GitHub, GitLab, Gitea,
  Forgejo, Buildkite, Azure Pipelines and Woodpecker, Docker, and the checkers of the tools image. Each download has the
  checksum its makers published, and each runner is started once before the image counts as ready. Images are for arm64 or
  x64. probaci hands jobs to the runners of GitHub, GitLab, Gitea, Forgejo and Woodpecker so far.
- **`--system windows` and `--system macos`** make images of those systems, with every runner and tool there is for them.
  A pool that uses one gets jobs for that system. The pools together keep to the two macOS VMs a Mac runs at once.
- **`image list`, `show`, `check`, `refresh` and `remove`** look after them. `refresh` makes the new one beside the old one,
  so jobs go on, and a failure changes nothing. Work on an image stops, and tidies up, before the disk is full. `remove` uses the Trash, and only for images that probaci made.
- **Images have a page of their own**, with what is in each, the pools that use it and how work on one goes. With
  `probaci serve --manage-runners` it makes, refreshes and removes them, and a new pool can choose one.
- A download that fails is tried up to five times more, also when a name could not be looked up.
- `runners vm prepare` puts the same into a VM of your own. It installs all runners now, not only GitHub's; `--only github`
  is as before. They are in `/opt/probaci`; a VM with GitHub's runner in `~/actions-runner` still works.
- `runners doctor` says what is in the VM a pool uses, and when this probaci has other versions. `runners pins` lists every
  download.

### Fixed by a test on Windows and against a GitLab server

- **In container mode, recorded AI answers did not reach a job without a network or with a service**: the relay container stopped while reading a settings file it may not open. A relay that does not start now says why.
- **On macOS another program could take over the replay server or the egress proxy** of a run with containers, for what connects through `127.0.0.1`: jobs then got its answers, and it saw their token. probaci now holds that address too.
- The random part of a run ID is longer, 10 characters and not 6, so two runs of the same second do not get the same one.
- **Jobs run on Windows with nothing but Git for Windows installed.** probaci finds the shell that comes with Git, which
  its installer leaves off the PATH. Before, a job without a container ended with "host runner needs sh on PATH". A job
  also sees the `Path` of Windows, and the folders where programs there keep their caches and settings. `probaci doctor`
  checks for the shell, and no longer proposes Homebrew on Windows.
- **`probaci remote logs` says so when it cannot read `.probaci.yml`.** The secrets that file declares are then masked
  only by their shape. Before, nothing said that.
- **On Windows, what a job leaves running in the background ends with the job.** Before, only a job that ran out of time
  took its processes with it. A job there also runs in `sh`, as on other systems, no longer in `bash`.
- On Windows, `probaci uninstall` can remove the copy that is running, and `--purge` the log of the day. `probaci clean`
  no longer takes a run that ended for one that still goes on.
- `install.ps1` no longer reports that its folder is missing from the PATH just before it adds it.

### Fixed and tightened after the third audit

- **Hidden edits.** A filter, attributes, a file monitor or loose settings for file times and modes in the repository's
  own git folder could make an edited file look unchanged, so an untested commit got a green status. probaci now compares
  the files without that folder's settings, and an edit they hide counts as a `hidden-edit`. Git LFS, filters of your
  global configuration that a committed `.gitattributes` names, and files that are the commit's own bytes are not
  affected.
  - **`core.autocrlf` and `core.eol` count only from your global or system configuration.** If a clone sets one itself and
    has files that end lines in that way, set it with `git config --global`.
  - **A file whose lines end in CRLF, or partly so, where neither the commit nor git would have that, counts as a
    `hidden-edit`**, although `* text=auto` makes git call it unchanged. Delete it and run `git checkout -- FILE`.
    Files in UTF-16, and `text` files that git takes for binary, are looked at too. A file with a filter is left to that
    filter.
  - An attributes file that a conditional include of your global configuration names counts.
  - Only the run state of the project itself is left out of the check for uncommitted changes. A file in another folder
    named `.probaci/runs` counts, and so does one that was moved there.
  - A repository that git cannot read is an error, no longer taken for a project without git.
- **Sparse checkouts.** A run left out the files that a sparse checkout leaves out, so a test could be missing from a
  passing run. They are now part of every run, as the git index has them, and a partial clone fetches what it lacks. A
  file that cannot be written ends the run with exit 4.
- **Signed approvals.** `require_signed_approvals` accepted whatever signing program the repository named. Now only your
  own git configuration says which program and keys count, and a key must be fully trusted.
- probaci runs gosec on itself in the pre-push and full tiers, as its CI does.
- **Runners.** Runners that wait for a job are removed when their repository becomes public.
  - `up` never removes a registration by number alone, so a connection that was changed to another place cannot cost
    someone else their runner. One place can be connected once.
  - A job that GitHub's list leaves out keeps its time limit. A runner that an earlier version started is stopped after
    six looks at a list without it.
  - A change to the runner settings during a look counts at once; it could wait 30 seconds or more.
  - One incomplete list from GitHub no longer stops a running job, and a deleted run no longer ends a look. Runs with more
    than 100 jobs are read to the end.
  - An idle VM is renewed before its day is over, instead of ending in the middle of a job. A new or changed VM pool may
    have a time limit of 22 hours at most, and a pool may not have more memory than the computer.
  - VM pools go on while the container runtime is off. A job keeps the time limit its runner started with, also when the
    pool is changed or removed. A runner that ends
    without a job counts as a failure, so a broken pool waits instead of starting one after another.
  - `up` no longer ends while GitHub cannot be asked and something may be left. `up --once` exits 4 when its runner fails.
    Ctrl-C and `runners down` stop the download of an image. A job's very long line no longer breaks `runners events`.
  - New commands: `runners pool edit`, `drain`, `remove`, `down`, `show` and `pins`. `logs` and `events` take `--follow`,
    and every command that changes something takes `--dry-run`, `up` too. A page can remove one runner, after its job or
    at once, with `serve --manage-runners`.
  - `runners doctor` also looks at the free space, the clock, and how long GitHub still accepts the runner in use.
  - `PROBACI_RUNTIME` counts here too. `runners check` reads expressions around a matrix value, and warns of workflows
    called from another repository.
- **Guardrails and hooks.** The skip, focus and lint-disable rules know more documented forms: pytest module marks, RSpec's `skip` and `xit`, `test.concurrent`, Elixir's `@moduletag`, `# ruff: noqa`, `//lint:ignore` and others; and `.test.mjs`, `.spec.mts`, `.cy.ts`, `_test.rb` and `_test.cc` are test files. **This is stricter: a change that adds one now needs an approval.** Laravel's `->skip(10)` and `->only([...])`, a React hook's `skip` option and Python's `def fit(` are no longer taken for one. A tool's configuration in a test folder keeps its limits, an entry added to a multi-line ignore list is reported, a file name with brackets is no longer read as a pattern, and `log.showSignature` no longer breaks approvals.
- `hooks install` works for a project in a subfolder, refuses a second project, leaves husky's hooks alone and names the lines to add, and writes nothing where sange already runs probaci. The pre-push hook says to run `probaci status post` after pushing a new commit, which GitHub does not have while the hook runs, and the status goes to the repository that `origin` pushes to.
- The workflow from `remote workflow` also runs when a draft is marked ready, and reads files that `.gitattributes` marks as binary. **Generate it again to get both.**
- **Jobs.** An `ai.eval` that is enabled needs both `price_per_mtok_in` and `price_per_mtok_out`, above 0; without them
  `max_usd` stopped nothing. Such a config is now invalid (exit 3).
  - A VM job's `install` runs in a shell of its own. **An `export` or `cd` in it no longer reaches `run`**; repeat it there.
  - Masking long output is much faster. What is masked is the same.
  - A test that a retry reports again under another file name counts once.
  - An install that takes too long ends the run with exit 6, and one that cannot reach the network with exit 4. Both gave
    exit 1. Two installs that start with the same word no longer share one log.
  - A `network: open` job cannot use the proxy to reach this computer's own services, unless `registry_allowlist` names
    them.
  - PostgreSQL, RabbitMQ and Elasticsearch are asked in a way that shows they are ready, and a service may take two
    minutes. The log says when a service of your own is not checked. Its generated password is no longer on a command line.
  - Expected model outputs in subfolders are compared too. They were passed over without a word.
  - A retry is judged by its own reports, and by the passed ones of the first try with tests that it did not run again. That holds for reports in `$PROBACI_OUT` too. The end of a job no longer waits for a slow AI answer.
  - What an eval writes to `$PROBACI_OUT` is masked, and so is a secret in a very long line, wherever it sits.
  - `**/` in `junit:` and `sarif:` means folders of any depth. It meant exactly one.
  - The `egress` check says when it could see nothing, and fails when a paid answer could not be recorded.
  - The `node` image of the Dockerfile installs pnpm and Yarn from npm, because Node's images have no corepack.
- **`init`** works when two languages share a folder: jobs with the same name get the language in front, such as
  `php-audit` and `node-audit`. Members of a pnpm, Yarn, Bun or npm workspace are installed and run with the workspace's
  package manager and lock file, and a change of that file runs their jobs. npm installs them once, from the root. The format jobs of Python, .NET and Elixir
  install the formatter first.
- **Detection** gives projects jobs that work:
  - The modules of a Maven or Gradle build and the members of a Cargo workspace are checked once, by the root, which
    reads their test reports and has the services they need. Modules of a Maven profile keep their own jobs, with the
    Maven wrapper of the folder above.
  - Gradle's install downloads what every project is compiled with (for Android, it resolves the root only), and its `check` job may use the registries.
  - pip installs the extras and dependency groups that hold pytest, Ruff and the like, and, where the two usual
    requirements files and `pyproject.toml` do not name pytest, one other that does, such as `requirements-test.txt`. Tests written for
    `unittest`, in a project that names pytest nowhere, run with that.
  - A folder name with a space or an accent no longer makes a configuration that probaci refuses. The hadolint and shellcheck
    jobs of a file with a space in its name have new names.
  - Biome's linter, `.slnx` solutions and Composer's `^7.3|^8.0` are understood. `Dockerfile.dockerignore` is no
    Dockerfile.
- **The import of workflows** says more of what it cannot do. A job whose folder is outside the project or known only on
  GitHub is left out, instead of making the whole configuration invalid. The options of the golangci-lint and hadolint
  actions are used, and such an action runs in the root, as on GitHub; other options, a second language or version and
  Flutter's missing image are listed. A workflow's service no
  longer replaces the one the project's own tests need.
- **Settings that did nothing** are used or refused. **These can fail a configuration that passed before (exit 3):**
  - `runner.isolation: vm` with a job that names no `vm`; it ran in a container.
  - A time limit of zero, and a second YAML document in the file, which was ignored.
  - `status` and `remote workflow` with a broken `.probaci.yml`; they went on as if there were none.
- A run that runs out of its tier's time ends with exit 6 (timeout). It ended with exit 5 and a list of the tests it did
  not reach, as if somebody had weakened them.
- `runner.platform` applies to every job without its own, except those in the tools image, which is built here, and an empty `registry_allowlist` allows no host. Both had no
  effect. `doctor` warns that a service's `port` has none.
- `init` counts the jobs of a configuration it keeps and says that `--with` and `--workflow` changed nothing.
  `status post --if-configured` without a run exits 0. `config restore` works when your settings file is a link.

- **The web UI** says when a page no longer follows what happens: after 12 hours, when the server has stopped, or while
  something new waits for you to leave a part of the page. The clocks of a run then stop.
  - *Cancel* on an old page cannot cancel a newer run, and *Save size* on an old page cannot undo a newer size.
  - *Connections* no longer shows a failure of an earlier `runners up` as today's. The pages of a pool and a runner say
    when the runners' state cannot be read. *Configuration* names an address that can be opened.
  - Fields and the ring around what has the focus stand out more (3:1), scrolling text has a role and a name, and the
    theme button works with the space bar.
- `probaci tui` keeps showing output while you read the start of a very long one, and its finished screen ends on a
  signal.

- **Installs keep to the lock file** of Cargo, Bundler, Poetry, .NET, Mix and pub projects, and fail when it does not fit
  the manifest. For Poetry, `poetry check --lock` also refuses other mistakes in `pyproject.toml`. Bundler does so only
  where the lock file names Linux on both kinds of processor. This applies to configurations that `init` writes from now on.
- **An approval committed by a bot or a coding agent under its own name** no longer counts, also when
  `guardrails.agent_identities` is empty.
- `remote workflow` has no test step unless `remote.quick_test` is set. It had one that only printed a hint and passed.
- YAML is read by `go.yaml.in/yaml/v3`, which continues the archived `gopkg.in/yaml.v3`.

### Changed: the program is called probaci

- local-ci is now **probaci**, from Latin *probāre*, "to test, to prove". The command, `.probaci.yml`, `.probaci/`,
  `PROBACI_*` variables, the `probaci/pre-push` status, container labels, the Go and Python packages and the folder of
  your own settings all changed. The old names are not read: a project that has only `.local-ci.yml` gets a message
  saying what to rename. The guardrails still judge the renaming change by the old file, so it cannot loosen a check.
- The first release is 0.2.0. Version 0.1.0 of this Go module was an earlier tool of the same name, called
  probaci 0.1 here, and is retracted.

### Changed: the pages of the web UI

- The pages are built from Tabler's own tabs, cards, status labels, breadcrumbs and progress bars, and almost none of
  our own style is left. A tab is part of the address and opens without JavaScript.
- *Runs* can show only the runs that failed or passed. A run opens with the jobs that have something to read, and a run
  in progress has a bar. *Environment* opens with what needs a look.
- *Runners* has a card for each pool, and one for each connection.
- The theme is now chosen in a menu, which needs JavaScript. Without it the pages follow the system.

### Added: your own runners

- `runners up` starts a runner in a container when a job waits for a pool, and removes it after that one job.
  `--once` takes one job and ends; Ctrl-C waits for running jobs. A container gets no folder of the computer, no
  runtime socket and no added rights. A supervisor that was killed is picked up by the next one. Jobs
  directly on the computer cannot be started yet.
- **Jobs in VMs.** `pool add --backend vm` runs each job in a new clone of a VM of VMPal's, which is deleted after it.
  `runners vm prepare` installs GitHub's runner, git and Docker in that VM.
- The web UI has *Runners* pages: pools and their state, each runner and its log, what happened, the connections and
  the workflow check, which follow `runners up` as it works. `serve --manage-runners` lets them pause, resume and
  resize a pool within the limit of the terminal, and add a pool of containers or VMs; without it they change nothing.
- `runners up` starts runners for the waiting jobs of a whole organisation too, and asks GitHub less often when that
  would use more than half of the token's hourly limit. `runners doctor` says how often it looks.
- `runners import ci-vm` makes the connection and pool that ci-vm served.
- `runners pause`, `resume` and `scale` change a pool while `up` runs. `runners status` shows what `up` last saw, and
  `runners doctor` checks everything the runners need.
- `runners events` and `runners logs` show what happened; `runners clean` removes what a killed `up` left.
- `runners connect`, `connections`, `disconnect`, `pool add`, `pool remove`, `pools` and `list` keep the GitHub
  repositories and organisations your own runners serve, and show the runners registered there. Only where a
  token is gets kept. A public repository is refused.
- `runners check` reports jobs that a fork's pull request could run on your computer, labels no pool has, and jobs
  without a time limit. `runners snippet` prints a job that passes it.

### Added: the features first left out of the port

- **Settings of your own.** `config init`, `edit`, `reset` and `restore` keep a file for this machine: container
  runtime, processors, memory, parallel jobs, where runs are kept, version control, banner and the look of
  `tui`. A system file, `PROBACI_*` variables and those lines of a project's `.env` work too.
- **A run can be changed for once**, with `--skip`, `--config`, `--detect`, `--skip-unavailable`,
  `--no-container`, `--profile`, `--network` and `--allow-network`, or variables. Such a run is partial: it
  names the change, never counts as passing and cannot be posted. The hooks use `run --reviewed-only`, which
  refuses it. **Run `probaci hooks install` again**; `doctor` says when a hook is an old one.
- `runner` takes `pull`, `oci_runtime` (gVisor, Kata), `profile: hardened`, `allow_network`, `apparmor`,
  `tmp_noexec`, `max_timeout`, `clean_leftovers`, `allow_socket_mount`, `workspace: checkout` and
  `image_signer.advice`; a job takes `socket`. Guardrails report a change that loosens any of them, and
  `config migrate` carries the old tools' settings over.
- `init --with semgrep-registry`, `fs-scan` or `grype` adds a check that is not on by itself. The tools image
  has grype.
- `init --interactive`, `--workflow FILE` and `--env-example`.
- `vendor lint` and `vendor run` start a CI vendor's own program where it is installed.
- `docs` prints the documentation, and `logs` says where a run's logs are. `logs --self` prints probaci's log
  about itself; `-v` puts more in it.
- `install` and `uninstall`, and the scripts `install.sh` and `install.ps1`, which check the download.
- `clean --all`, and `PROBACI_PROJECTS` for a run without a path.
- `serve --allow-remote` and `--allow-host`, and `/healthz` with a token of its own.
- A Go package, `pkg/probaci`, and a Python module, `src/python/probaci.py`.
- An image with the Docker client, `make socket-image`.
- `checksums.txt` of a release is signed with cosign. CodeQL, Scorecard and a keepalive wait for the
  repository to be public. CI runs gosec.
- `doctor` warns about a daemon with root rights on Linux, and about approvals whose author is not verified.

### Fixed

- Two flags that exclude each other, or none of a group that needs one, now exit 2 (usage) instead of 70.
- `vm incus setup` could join the new key to the last one in `authorized_keys`, which broke both.
- The network proxy read a request's own `Authorization` as its own and refused it, lost bytes sent together
  with CONNECT, cut a tunnel when one side was done, left tunnels open at the end of a run and opened a
  connection for every plain request.
- An import noticed fewer secrets in single quotes than there were: inside `"$( )"`, after a shift in
  `(( ))`, in backticks, a `case` or `$'...'`, and in a heredoc whose word has a dash.
- `init`, `agent-docs`, `hooks install` and `config migrate` wrote through a link in the repository to a file
  outside it. They refuse now.
- A private key printed in lines shorter than 40 characters could show in a log: a line without a digit, and
  everything after the eighth line.
- `ignore-widened` took each new step and schedule in `.github/workflows/` for an exclusion.
- Trivy ran out of space in a container, as its database does not fit in `/tmp`. It is kept in the project's
  cache now, and so is grype's. Jobs in the tools images no longer begin with a warning from tini.
- Python programs such as pip and semgrep could not use the network proxy: they sign in only when its address
  has a password.
- The Windows VM script takes Git from its own release, checked, since Windows Server Core has no winget.

### Added to finish the port of probaci 0.1 and FlowForge

- `docs/migration-parity.md` lists every feature of both tools and where it is now.
- `runner.unpinned_images: refuse` stops a run whose jobs or services use an image without a digest;
  `runner.allow_unpinned` names exceptions. `runner.image_signer` asks for a cosign signature by one
  identity on every image. `runner.registry_mirror` pulls Docker Hub's images from a mirror, and
  `runner.pids` sets the process limit, 1024 until now. `config migrate` carries these over from
  `probaci.json` and `flowforge.toml`, and guardrails report a change that loosens them.
- `remote logs` reads GitLab too, on gitlab.com or a server of your own.
- The web UI can run every project at once, and `tui` takes several paths.
- `run --events` writes each event of a run as a line of JSON to stderr.
- `run --job` takes `*`, so `--job 'gha:ci:*'` runs one workflow. **A named job runs whatever its tier**
  unless `--tier` is given. It was skipped, and the run passed, when it was not in tier pre-push; a run
  that leaves a named job out is now a usage error, as is a file where a project belongs.
- **`doctor` says when a workflow has changed since its jobs were imported**, and which jobs are new, gone
  or different in their steps or settings. Jobs imported by an earlier version differ too: import them again.
- An imported job always has GitHub's variables, so a script it starts can read them.
- **govulncheck, golangci-lint, pip-audit and cargo-audit are fetched when neither the image nor the
  machine has them.** Their jobs ended in an environment error in the default images. pip-audit now checks
  the project's virtualenv under uv and Poetry too, not its own. A project that uses flake8 gets a job.
- pnpm and yarn are fetched when the container image lacks them, as the default Node image does.
- `run --only-failed` also runs what failed in the last run when it is in another tier. It was left out, and
  the run could pass.
- `doctor --strict` exits 4 on a warning.
- A release has `.deb`, `.rpm` and `.apk` files, and binaries for Linux on 386, armv6 and armv7 and for
  Windows on 386.

### Fixed after the second audit of the port

- **A GitHub import lists every key it does not use.** `needs`, `environment`, `permissions`,
  `concurrency`, `outputs`, options of a service and of `actions/checkout` disappeared without a word.
  A workflow's own `defaults` are now used.
- **Yarn 1 projects get commands Yarn 1 has.** They got `--immutable` and `yarn npm audit`. Their
  lockfile is now audited with trivy, as are Ruby projects without `bundler-audit`; a Ruby or Rust
  project without a lockfile gets a warning. **Run `probaci init` in a new folder, or correct these
  jobs by hand, in a config generated earlier.**
- **`clean --containers` uses the configured `runner.runtime`.** It always used the first one installed.
- **`doctor` lists unpinned images of jobs and services**, not only those under `images:`.
- **`init --force` and `config migrate --force` keep a copy** of each file they replace, in
  `.probaci/backups/`.
- **Run folders and logs can be read by their owner only.** Other users of the machine could read them.
- **`status post` and `remote logs` work with GitHub Enterprise** when `--api-url` names the server. They
  read its token from `GH_ENTERPRISE_TOKEN` or `gh`, and no longer send it a github.com token. For
  `*.ghe.com` they read `GH_TOKEN`, as `gh` does.
- The web UI's licences page said that everything in it is under the MIT licence.

### Added from the second audit

- `run --dry-run` takes several projects.
- `run` says when it tests uncommitted changes.
- `init` and `doctor` name the usual linter a project does not use.
- With a `dotenv` secret, the other credentials in that file are masked too, in `remote logs` as well. A
  short or plain word is masked only where it stands alone.
- `doctor` says whether the container runtime is rootless, lists the project's languages, version control
  and CI platforms, and mentions more than 50 kept runs.
- `probaci version`, and `probaci ui` as another name for `serve`.
- Web UI: runs in progress are in the lists, also those from a terminal; each running job shows its time;
  the configuration page shows the server's address and the run folder. `serve --addr` takes a port, and
  says when the default port was taken.
- **Jobs can name what they need.** `needs: [build]` starts a job after `build` has passed, and skips it
  when `build` does not pass. Every report names the jobs that did not run for that reason.
- **Workflows are imported more faithfully.** Every combination of a matrix becomes a job, `needs` is kept,
  a setup action's version chooses the image, and an `if:` that is false for a pull request leaves its step
  or job out. `timeout-minutes` of a step and `path` of `actions/checkout` are applied.
- Workflows of Gitea and Forgejo are imported too.
- A release carries its source and an SBOM for each archive.
- `src/scripts/refresh-digests.sh` moves the images pinned in the job defaults and the tools image to their
  tags' current digests.
- The sandbox page maps its controls to the CIS Docker Benchmark and NIST SP 800-190.
- `doctor` warns about `matrix:` in the configuration, which nothing has ever used.
- `tui` uses ASCII marks where the locale is not UTF-8, and nothing is coloured with `TERM=dumb`.

### Changed

- **Each job works in its own copy of the project**, taken after its install, as on a hosted CI service.
  Jobs used to share one folder, so one could rewrite a script that a later one ran. **A job that read
  files another job left in the project must use `$PROBACI_OUT` or build them itself**, or the project
  sets `runner.workspace: shared`, which needs an approval.
- **Reports must be written by the run.** A committed `junit`, `sarif` or coverage report, or a committed
  golden output, used to count when no job wrote one. A test report that lists no tests is a warning.
- **`ai.egress: block` no longer fails the run**, as its documentation always said, and `warn` now adds a
  warning. The paid call is refused under every setting.
- **A refused paid call is reported even when the config has no `egress` job.** The check is added by itself.
- **AI recordings cover the query string**, so `?alt=sse` and a plain call no longer share an answer.
  **A recording of a call with a query must be made again.** Failed calls are no longer recorded.
- **Anthropic prompt-cache tokens count towards the eval's spend cap.**
- **More weakenings are reported.** Skip, focus and lint-disable markers in more spellings (`t.Skipf`,
  Playwright's `test.describe`, the `.each` forms, a Rust ignore with a reason, comments without a space);
  every threshold on a line and every one of a name, not the first or last; and an `allow-secret` marker
  beside a credential in text files, docs and `testdata/`.
- **`run --staged` and `--committed` take `.probaci.yml` from git's index or commit**, and the guardrails
  and the list of changed files come from there too. Other version-control systems still use the file on disk. A config edited only on disk used to choose the jobs.
- **A file moved to another package affects the one it left** in `--changed-only` and `pre-commit`.
- **A commit that only deletes files runs the jobs those files belong to** in `pre-commit`.
- **`--only-failed` runs jobs that were skipped in the last run**, which never passed.
- **The secret scan reads lock files and files up to 64 MB**, and its log names what it did not read.
- **The `eval` script runs in a copy of the reviewed files.** Files that other jobs added, installed
  packages too, are not there. **An eval that used another job's install must install for itself.**

- **Guardrails run on every run**, whether or not the config declares the `guardrails` job. Removing
  the job, or dropping a tier from it, used to turn off every rule. **A project without the job starts
  getting the checks.**
- **A change can no longer choose what it is compared with or relax its own rules.** The `guardrails`
  settings come from the commit the change forked from, and `base_branch` from the default branch's
  config, so a change to them takes effect after it merges. Unpushed commits on the base branch are now
  compared with origin's copy.
- **`pre-push` and `full` exit 4 when guardrails have no base to compare with**: outside git, before the
  first commit, or when the base branch is missing. They used to pass without checking anything.
  `pre-commit` reports the job as `not checked`. If your base branch is not `main`, set
  `guardrails.base_branch`; `init` now writes the default branch's name.
- **Any change to `.probaci.yml` that is not known to be harmless or stricter is now `config-weakened`.**
  Only a fixed list used to be reported, so `env: {GOFLAGS: "-run=NONE"}`, another `dir`, image or
  `install`, a `*` registry allowlist or a 9-hour budget passed. **New image versions and similar edits
  now need an approval**; `docs/guardrails.md` lists what does not.
- **Removing a threshold is `threshold-lowered`**, as lowering it already was.
- **Generated jobs name the program they start as `tool`** (`npx`, `uv`), or none for `vendor/bin`.
  They named the linter, which is installed inside the project and never on `PATH`, so the job always
  stopped with "tool not found". **In a config generated earlier, correct or delete those `tool:` lines.**
- **`status post` accepts only a record signed by this machine's key.** An edited record with its
  signature removed used to be accepted. `verify` now reports `signed_by_this_machine`.
- **The pre-push hook refuses a push of anything but the checked-out commit in a clean tree.** Run
  `probaci hooks install` again to get this. A `lefthook.yml` you wrote by hand needs
  `use_stdin: true` and `probaci hook git pre-push` before the tier.
- **A tracked file marked `assume-unchanged` or `skip-worktree` is now a `hidden-edit` violation**
  (exit 5) and makes the run dirty. Git hides edits to such a file, so a run could pass on content
  that was in no commit. If you use either flag on purpose, clear it with
  `git update-index --no-assume-unchanged --no-skip-worktree <file>`, or have a person approve it.
  Files that a sparse checkout leaves out do not count: a run takes them from the index.
- **`$PROBACI_OUT` reaches a job only as an environment variable.** Its value used to be pasted into
  the script, so a project path with a space lost the output or overwrote a neighbouring file, a path
  with shell characters ran as shell, and VM jobs wrote to a path that exists only on the host.
  **Inside single quotes the variable is no longer expanded**; use double quotes. Generated configs
  now quote it.
- **A declared `junit` or `sarif` path that is a link out of the run, or not a regular file, is not
  read.** A named pipe there used to hang the run.
- **The eval spend cap stops an eval whose cost it cannot read.** A successful paid answer with no
  token usage, or a call the client cancelled, used to count as free. For an OpenAI chat stream, send
  `stream_options.include_usage`. With `max_usd` set, paid calls now go one at a time.
- **An approval committed by an agent identity no longer counts, even when it names a person as the
  author.** The committer is checked as well as the author.
- **A blank `install`, `extra_skip_markers` or `extra_lint_disables` value is a config error** (exit 3).
  Each used to crash the run.
- **`run --changed-only` exits 4 when git cannot list the changed files**, for example outside a git
  repository. It used to skip every job and could pass.
- The Go toolchain is 1.27.5, which fixes GO-2026-7038, GO-2026-7049, GO-2026-7051 and GO-2026-7052.
- **A job's `dir` must stay inside the project, and no image may start with `-`.** `dir` went into
  `filepath.Join(snapshot, dir)` unchecked, so `dir: ../other` or `dir: /etc` ran the job outside
  the snapshot, and an `image:` (job, `images:` or `services:`) starting with `-` reached docker as
  a flag (`--privileged`). Both are now config errors, exit 3. **A config that relied on either stops
  loading.**
- **A tier with no jobs is a config error** (exit 3). It used to run only the guardrails and pass.
- **A job that declares `junit` or `sarif` fails when the report is missing or unreadable**, even if its
  command exited 0. **A job whose report path was wrong all along starts failing; correct the path.**
- **`run --staged` judges the index in the guardrails too**, not the work tree. An approval covers a
  staged file only while it is the same as the one on disk.
- **Coverage takes the lowest of several reports**, so one package no longer stands for a monorepo.
- **`network: open` jobs go through the egress proxy**, which lets every host through except paid APIs.
- **The container's root filesystem is read-only.** Jobs write to `/work`, `/out`, `/cache` and `/tmp`.
  **A job that installs into the image while it runs must do it in an image instead.**
- **Each project has its own dependency cache**, so one project's job cannot change what another
  installs. The first run after this downloads everything again.
- **`clean --caches` honours `PROBACI_CACHE_DIR`** and removes only `probaci-projects` inside it.
- **`clean` leaves runs, containers and networks that are still in use**, other users' containers, and
  the runs that test counts are compared with.
- **`hooks install` refuses a hooks folder outside the repository** (a global `core.hooksPath`), and a
  second install over a hook that was put back by hand; it used to overwrite the saved original.
- **The agent stop hook blocks when `.probaci.yml` no longer loads or was deleted.** It used to let
  the agent finish.
- **The eval refuses to run when another job of the run changed the project's files**, because it has
  live credentials. Its recordings go to the run's folder, not to the checkout.
- **`init` generates different commands for pip and pipenv** (a virtualenv in the project), ESLint
  (no `unix` formatter), and `dotnet` audits, which now fail when a package is vulnerable. Existing
  configs keep their commands.
- **Job defaults use the tools image's pins:** node:26, python:3.15 and php:8.5 (from Dependabot #3)
  in place of node:24, python:3.13 and php:8.4. A test fails when `image/Dockerfile`'s stages
  disagree with `src/internal/config/images.go`.

### Fixed

- The generated Poetry install keeps its virtualenv in the project, so jobs in containers find it.
- After a private key header in a log, paths and test names no longer keep hiding the lines that follow.
- An AI recording made in container mode held the run's token in place of the provider's name, and the
  query of a call, where Gemini takes its key, was dropped before it reached the provider.
- A process that a job left behind and that keeps printing no longer holds the job past its timeout.
- Text that built-in checks quote from commits and files is masked in reports, events and logs; a secret
  split by a colour code and the lines of a private key are masked in logs.
- `commitlint` says it checked nothing when the configuration turns on no rule it reads, and no longer
  passes every `revert:` subject. `config show --json` no longer fails on a URL with a password.
- `remote logs` reads every page of runs and jobs. `run --committed` exports a sparse checkout whole and
  ignores a `GIT_DIR` set by another repository's hook. `tui` closes when a signal ends the run.
- `init` lists a workflow secret inside single quotes, which a shell does not fill in.
- **The end of a job's output is no longer lost on the host runner.** Two seconds after the job's
  process ended, whatever had not been read was dropped, so a long log on a busy machine could miss
  the lines that say what failed. Output is now read for as long as it keeps coming.
- **`run --tier pre-commit` works in a folder that is not a git repository.** It asked git what changed and
  exited 4. It now runs every job of the tier there; `--changed-only` still exits 4.
- **An imported workflow job sees `GITHUB_ACTIONS`, `GITHUB_JOB` and `GITHUB_WORKFLOW`** when its steps use them.
- **A misspelt subcommand (`probaci config nope`) exits 2.** It printed the help and exited 0.
- **The first commit of a repository is checked.** `pre-commit` and `--changed-only` did not count staged
  files as changed before there was a commit, so every job was skipped and the run passed.
- **An imported GitHub workflow does what the workflow does.** Each step gets its own shell, `env`,
  `working-directory` and `continue-on-error`; `GITHUB_ENV`, `GITHUB_PATH` and `GITHUB_OUTPUT` work; the
  first matrix value is filled in; and one job that cannot be read no longer drops the whole file.
  Whatever is lost is listed.
- **Declared secrets and the service password stay off command lines**, where other users could read
  them. GitLab tokens, JSON web tokens, bearer tokens and passwords in URLs are masked too.
- **A service that does not start is an environment error (exit 4) with the runtime's own words**, not
  a failed test. A job with both `services` and `network: registry` now reaches both.
- **A background process no longer hangs a host job, or outlives it.**
- **VM jobs:** one job at a time per VM, `install:` runs in the guest, a guest that is still starting is
  waited for, a lost SSH connection is an environment error, and `vagrant ssh` runs beside its
  Vagrantfile. A snapshot must match its whole name.
- **Locks are held by the operating system**, so a killed run no longer blocks installs, and waiting for
  one stops when the run is cancelled.
- **The AI server accepts only this run's jobs.** In container mode it listens on the local network.
- Goldens are read before any job runs, may sit beside their rubric, and tell large whole numbers apart.
- Jobs whose names differ only in punctuation or case no longer share a log or a container name.
- `failures --run` and the MCP `failures` tool refuse a run ID that is a path.
- The licence check reads the SBOM job's own file and fails when it cannot be read.
- `--json` prints one document for flag errors, `remote workflow` and `status post --if-configured`.
- `doctor` checks the runtime the config names, and a stopped one only warns under host isolation.
- The generated GitHub workflow finds a secret in a diff that also deletes a file, accepts a weakening
  a person approved, and quotes the values it takes from the config.
- Setup errors in `init` exit 3 or 4, not 70. The compact report's size limit covers guardrails.
- **The builtin secret scan read no files in a full run** once `.probaci/runs/` was in `.gitignore`,
  which `init` adds. It now reads the snapshot. **A project without gitleaks may see findings for the
  first time.**
- **A project in a subdirectory of its repository** is now checked properly: guardrails compared paths
  from the repository's top with paths from the project, so config changes and added skip markers
  passed; `--staged` ran jobs in the wrong layout; its own run state made every run dirty.
- **File names outside ASCII** no longer escape the guardrails, `--changed-only` and the secret scan.
- **Declared secrets are masked in JUnit and SARIF reports, test names, timed-out jobs and the files a
  job leaves in `$PROBACI_OUT`**, including each line of a multi-line secret and its XML and JSON
  escaped forms. They used to reach the record and the reports.
- **Eval caps hold** for streamed and compressed answers, for Gemini's usage format, and for parallel
  requests: 20 at once used to pass a cap of 2. Compressed answers are also recorded as text.
- **Approvals are read from the commit, not from disk**, so an edit hidden from git cannot forge one.
- **An approval on a branch works.** The documented entry, which names a path, was itself reported as
  `ignore-widened`, and approvals for `test-count-dropped` and `tests-not-executed` never applied.
- **The diff rules see what git can be told to hide:** files with a `-diff` or `textconv` attribute,
  lines starting with `++` or `--`, new text files over 2 MiB, and commits swapped with `git replace`.
- **A container job with `network: registry` reaches the AI replay server.** The egress proxy refused its
  address, so recorded tests failed in containers. Only that address on the host is let through.
- **So does a job with `network: none` or `services`,** through a relay container that adds no route: the
  job reaches the replay server and still nothing else. It needs a tools image built from this version.
- **`bin/probaci-sandbox` starts.** It exited with 141 and no message before creating anything. It also
  works with the bash 3.2 that macOS ships, and removes its proxy container and network when the
  session ends.
- Several first runs at once now share one signing key, and a signing key that cannot be read is reported
  instead of silently leaving records unsigned.
- Several MCP runs at once no longer race on shared caches.
- A record no longer says clean when the tree changed while it was being copied, or when `git status`
  failed.
- `make test`, and so `make ci`, runs the suite under `-race` (6.5s becomes 11s). The registry-proxy
  race fixed in #5 passed every plain run. The `test` job in `.probaci.yml` runs under `-race`
  too, so `probaci run` and CI catch the same races; that edit carries a person's approval in
  `.probaci/approvals.yml`.
- **VM jobs now copy their outputs back.** The guest sends `$PROBACI_OUT` as
  `tar -czf - -C <wd>/out .`, whose first entry is `./`; `untar` refused it as an escape and
  `VMExec` dropped the error, so no VM job's reports ever reached the host. A failed copy-back is
  now an environment error.
- **VM paths are quoted** for the remote shell: the workdir and the job's `dir` went into `rm -rf`,
  `cd` and `tar -C` unquoted.
- **A data race on the registry proxy:** parallel installs read the proxy outside the engine lock
  while another set it (`go test -race` reported it); it is now read and started under the lock.
- **`status post` refuses a repository that is not `owner/name` or a SHA that is not hex**, before
  any request (`acme/../orgs/x` was sent as a path). `gh auth token` (10s) and `lefthook install`
  (1m) are bounded.
- A builtin job whose log could not be written is an error, and `clean --containers` reports a
  failed `rm -f`.
- Docs: `commands.md` said sixteen commands (there are fifteen; a test now compares it with the
  command tree); the exit-code lists in the README and getting-started gained 2, 7 and 70; the
  four `PROBACI_*` environment variables are documented in `docs/configuration.md`.
- **The `self` job is green again: three failures, three unrelated causes.** Every pull request in
  this repository was red, and the Dependabot PR was the only one of four across the estate that
  could not merge. None of the three was a flaky runner.
  - **The golden check read the wrong directory.** `findOutDir` searched the run for any directory
    named `out`, but every job is given a `jobs/<slug>/out` whether it writes anything or not, so
    the walk matched whichever sorted first -- in the llm-app fixture the empty `jobs/egress/out`,
    since `egress` sorts before `summarise` -- and reported a perfectly good output as "output not
    produced". Which job won that race depended on scheduling, so the failure came and went. It now
    resolves against the golden file names and ignores a directory that holds none of them; a job
    writing to `$PROBACI_OUT` is still found. Five tests cover it in
    `internal/runner/golden_outdir_internal_test.go`, three of which go red against the old code.
    They need no listener, unlike `TestLLMAppRunsOfflineFromRecordings`, which was the only previous
    coverage of this path and skips wherever local port binding is refused.
  - **A test asserted on a directory probaci deliberately does not stage.**
    `TestNothingPullsTheRegistryToolsImage` walked `../.probaci`, but `internal/runner/snapshot.go`
    skips `.probaci` (with `.git`, `vendor`, `build` and friends) when it snapshots the tree for a
    job, so running this suite *through probaci* -- which is how CI runs it -- failed the whole
    test with `lstat ../.probaci: no such file or directory`. That root is now optional, the other
    two stay required, and each root must contribute files, so an absent directory cannot quietly
    shrink what the test inspects.
  - **The vulnerability scan fetched its own tool through the egress proxy.** Reaching
    `proxy.golang.org` and `sum.golang.org` from inside the job failed intermittently
    (`remote error: tls: ...`): it passed on `eded4a7` and failed on `294ca3e` with identical
    config. `golang.org/x/vuln` is now a `tool` dependency, so it is in `go.sum` and therefore in
    setup-go's module cache before the job starts, and `go run` resolves it without a fetch. The
    command in `.probaci.yml` is **byte-identical** on purpose: the `config-weakened` guardrail
    flags any change to a job's command and has no approval path, so editing it would fail every
    run until the change reached main. The network stays `registry`, because the scan still fetches
    the vulnerability database from `vuln.go.dev`. Adding the tool dependency moved `x/sync`,
    `x/sys`, `x/text` and `x/tools` up and added `x/telemetry`.
  - The version is now pinned in two places, go.mod and `.probaci.yml`, so
    `src/govulncheck_pin_test.go` fails if they disagree or if the tool directive is dropped --
    either would silently restore the fetch this change removes.

- `release.yml` calls simtabi/.github's shared `go-release.yml` at its `v0.1.1` release (`c885f55`), pinned as `@<commit>  # v0.1.1` so Dependabot can advance the commit and the tag comment together. The release adds optional inputs only (`node-version` among them) and changes nothing a caller passes. It was pinned to `767e0c0` (commented `v1.0.0`, a tag that does not exist) until 2026-11-17; a reset of that repository left `767e0c0` on no branch, so GitHub could not load the workflow at all ("workflow was not found") and no tag could start a release.
- Releases carry their notes and mark pre-releases: `src/.goreleaser.yaml` disabled the changelog, which also drops the CHANGELOG section the shared workflow passes with `--release-notes` (simtabi/browser-foreman's v0.1.0-rc.1 published with an empty description that way), and had no `prerelease: auto`, so an rc tag would become the latest release. `TestGoReleaserKeepsTheNotesAndMarksPreReleases` fails on either.
- Releases: a pushed `vX.Y.Z` tag, or `gh workflow run release.yml -f tag=vX.Y.Z`, now builds and
  publishes the binaries on the GitHub release, and nowhere else. `release.yml` calls
  simtabi/.github's shared `go-release.yml` under the `release` environment, replacing the
  `confirm=release-go` dispatch. The Homebrew cask and the `ghcr.io` image push are removed from
  the release and frozen (neither was ever published), and the macOS universal binary is now
  published, bare and as a `.tar.gz`, as the docs already said.
- The tools image is built locally and never pulled: it is `localhost/probaci:tools`, built with
  `make tools-image`, and container jobs run it with `--pull never` after checking it exists,
  stopping with the build command when it does not. `probaci init`'s Dockerfile and
  `bin/probaci-sandbox` use the same name. Configs that still name the old
  `ghcr.io/simtabi/probaci:tools` (never published) resolve to the local image.
- Build output follows the per-OS layout: `make build` writes `build/<os>/probaci` (it was
  `build/probaci`), GoReleaser writes into the ignored `.cache/goreleaser/` instead of
  `build/dist/`, and the new `make cross` and `make snapshot` copy the binaries into `build/<os>/`
  and the archives into `build/archives/`, each with a `checksums.txt`
  (`src/internal/tools/flatdist`). `make check-build` (`src/internal/tools/buildlayout`) fails
  on anything else in `build/`, and `make build`, `cross` and `snapshot` run it.

### Added

- The import of a GitHub workflow says so when a job downloads files that another job uploaded.
- `run --dry-run` lists the jobs, commands, images and networks of a run without running anything.
- `licenses` prints the licences of the software inside the binary. The archives carry the same file.
- An `audit` job for Maven projects, and for Gradle ones with a `gradle.lockfile`, using trivy.
- `make container-check` proves container mode against a real Docker or Podman.
- **`serve`, a web UI in the binary.** Start a run, watch it, and read earlier runs, the configuration and
  the environment checks, for one project or several. It listens on this machine only, signs in one browser
  with a link that works once, and never takes a command or a path from the browser. `--read-only` only
  shows. Built with Tabler 1.8.5, embedded, so it needs nothing from the network. See `docs/tools/web-ui.md`.
- **`tui`** runs a tier and follows it full screen in a terminal, with each job's output, and ends with the
  same report, exit code and record as `run`.
- **`run --committed`** tests the last commit instead of the files on disk, in git, Mercurial, Subversion,
  Fossil, Bazaar and Sapling checkouts. The record says which revision. `detect --json` names the system under `vcs`.
- **`run` takes several projects.** Each keeps its own config and record; the exit code is the most serious one and
  `--json` prints one document. `--parallel-repos` runs them side by side. One path gives the same report as before.
- **`config migrate`** writes `.probaci.yml` from a `probaci.json`, `ci-local.config.json` or `flowforge.toml` and
  lists every setting it could not carry over.
- **`remote logs`** prints the end of each failed GitHub job's log, with secrets masked and control characters removed.
- A checkout of another version-control system can pass a tier. The guardrails job is skipped there with a warning;
  before, it stopped the tier with exit 4.
- **`config path`, `config show` and `config validate`.** `show` prints the configuration a run uses, defaults
  included, with the hash its record carries; `validate` exits 3 on a bad file.
- **CI files are found and checked for 12 platforms.** `detect --json` lists them under `ci_platforms`. `init`
  adds a `workflow-lint-<platform>` job: actionlint for GitHub, Gitea and Forgejo; YAML syntax only for
  GitLab, CircleCI, Drone, Woodpecker, Travis, Azure, Bitbucket and Buildkite. A Jenkinsfile is only detected.
- **`versions`**, a builtin that warns when a workflow sets up another language version than `go.mod`, `.nvmrc`,
  `composer.json` and the like name. It never fails a run.
- **`commitlint`**, a builtin that checks every commit since the base branch, without Node. `init` adds it only
  where the project has a commitlint configuration. A configuration written as code is not run.
- **`yaml-lint` and `sast` jobs** where the project has a yamllint configuration or its own Semgrep rules.
  probaci ships no Semgrep rules. `sast` is a new job kind.
- **Reports have `warnings`**, which are worth reading and never fail a run.
- The tools image has actionlint 1.7.12 and yamllint. **Rebuild it (`make tools-image`) to use the new jobs.**
- The configuration files of yamllint, Semgrep, commitlint and actionlint are protected, and `nosemgrep` and
  yamllint disable comments count as lint suppressions.
- **A job never runs as root.** When probaci itself is root, container jobs run as uid 10001 and get
  ownership of their own folders.
- `probaci vm incus find` and `probaci vm incus setup`: find a VMPal Linux VM to serve as a remote
  Incus and Docker engine, rank the running ones (Incus initialised, Docker, SSH, an `incus` name;
  a tie asks for `--vm`), and set the chosen one up as root through `vmpal exec --admin`, which needs
  no SSH: install `openssh-server`, `docker.io` and `incus` when missing (Debian and Ubuntu), turn on
  ssh and docker, run `incus admin init --minimal`, add the account to `docker` and `incus-admin`,
  and authorize the SSH host's public key. It then checks `ssh <alias>`, creates the Docker context
  `ssh://<alias>` when missing, and reads both engines' versions. It never writes `~/.ssh`: a missing
  host or a stale host-key pin is reported with the fix (authama's command when installed, with the
  guest's real fingerprints) and exit 4. A finished guest gets no steps, so a second run changes
  nothing. See `docs/tools/incus.md`.
- `probaci detect`: detectors for Node (npm, pnpm, yarn, bun), PHP/Composer/Laravel, Python (pip,
  uv, poetry, pipenv), Go, Rust, Java/Kotlin (Maven, Gradle), .NET, Ruby, Swift, Dart/Flutter,
  Elixir, Terraform/Helm/Pulumi/Ansible, Dockerfiles and shell; monorepo workspaces (pnpm/npm/yarn/
  bun workspaces, Turborepo, Nx, Lerna, Rush, Composer path repositories, Go and Cargo workspaces).
- GitHub Actions import: workflow jobs translated into probaci jobs, with every untranslatable item listed.
- `.probaci.yml` schema version 1, validated against a published JSON Schema.
- Runners: fresh containers on Docker, Podman or nerdctl; the host runner; VMs on Parallels,
  VMware and Vagrant reset to a clean snapshot before every job.
- Tiers pre-commit, pre-push and full; `--changed-only` with workspace dependencies, `--only-failed`,
  `--job`; one retry for flaky tests, always reported.
- Reports: run record (config hash, executed tests, ed25519 signature), compact agent report with a
  size cap, JUnit XML, SARIF, coverage, human summary; `probaci failures`, `probaci explain`.
- Guardrails: protected paths, human approvals pinned to content, and detection of deleted or
  skipped tests, focus markers, suppressions, lowered thresholds, widened ignores, edited
  recordings and test-count drops; exit code 5.
- MCP server (`probaci mcp`) with detect, run, failures, explain, status and doctor tools,
  progress notifications and cancellation.
- `probaci agent-docs`, agent hook configs for Claude Code, Codex and Cursor, git hooks (plain or
  lefthook), `probaci status post`, `probaci remote workflow|protection|cost`, `probaci doctor`,
  `probaci clean`, `probaci verify`.
- Offline AI testing: replay of recorded responses, local-model mode, a capped opt-in eval job,
  golden/schema/rubric checks, and an egress guard for paid API hosts.
- Multi-arch tools image with ecosystem variants, an agent sandbox launcher with an egress
  allowlist, a devcontainer, and Packer templates for Ubuntu, Debian, Windows and macOS guests.
