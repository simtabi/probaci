# Migration parity: probaci and flowforge

Every feature of the two tools local-ci replaces, where it was, and where it is now. It was made by reading their code at probaci `e281225` and flowforge `8c8c202`, not their documentation.

## How to read it

- A source path is relative to the old repository. A local-ci path is relative to `src/internal/`, unless it starts with `src/` or `docs/`.
- **ported**: local-ci does it, by the same or another name. **partial**: some of it. **missing**: not there. **dropped**: left out on purpose, with the reason.
- A name such as `TestImport` is a Go test: `go -C src test ./... -run TestImport`.
- A dropped row needs the owner's approval before the old repositories go.

## probaci: commands

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | `run [PATH...]`, one command for the whole pipeline | src/internal/cli/run.go | cli/commands.go | TestFixAndRetryLoop | ported |
| probaci | Several projects in one run, `--repos`, `--jobs` | src/internal/cli/targets.go | cli/commands.go | TestSeveralProjectsGiveOneAnswer | ported: paths and `--parallel-repos` |
| probaci | `PROBACI_REPOS`: the list of projects from the environment | src/internal/cli/targets.go | cli/commands.go | `local-ci run ../api ../web` | dropped: a run names its projects, so a hidden variable cannot change what was checked |
| probaci | Workspace `members` globs | src/internal/cli/targets.go | detect/detect.go | TestMonorepo | ported: packages are found by themselves; separate projects are given as paths, and the shell expands globs |
| probaci | Project root found from a subfolder | src/internal/discover/root.go | config/config.go | TestFind | ported |
| probaci | `stage NAME`: run one check | src/internal/cli/stage.go | cli/commands.go | TestCancelStopsRun | ported: `run --job NAME` |
| probaci | `--only` | src/internal/cli/root.go | plan/plan.go | TestOnlyFailedAndJob | ported: `--job`, repeatable |
| probaci | `--skip`, and a stage switched off for one run | src/internal/cli/root.go | plan/plan.go | `local-ci run --help` | dropped: one flag could hide a failing check; a job is removed in the reviewed configuration |
| probaci | `--dry-run` | src/internal/cli/run.go | cli/commands.go | TestDryRunListsTheJobsAndRunsNothing | ported |
| probaci | `--json` | src/internal/report/report.go | report/write.go | TestEveryAnswerWithJSONIsOneDocument | ported |
| probaci | `--ci`, plain output, `-q` | src/internal/cli/root.go | cli/commands.go | TestJSONAndExitCodes | ported: output is plain without a terminal; `--quiet`, with TestARunSaysThatItTestsUncommittedChanges |
| probaci | `-v` log level | src/internal/cli/root.go | runner/run.go | `local-ci failures` | dropped: it only set the level of probaci's own diagnostic log |
| probaci | `-C`, `--chdir` | src/internal/cli/root.go | cli/commands.go | TestFind | ported: a path argument |
| probaci | `--config FILE` | src/internal/cli/root.go | config/config.go | TestFind | dropped: another file would skip the reviewed one and its guardrails |
| probaci | `--no-docker` | src/internal/cli/root.go | runner/run.go | TestOnlyFailedRunsWhatTheLastRunRan | ported: `runner.isolation: host` in the configuration. It runs every job on this machine, where probaci skipped what needs a container; `config migrate` says so |
| probaci | `--backend auto, docker, rootless, podman` | src/internal/docker/broker.go | runner/executor.go | TestDoctorChecksTheConfiguredRuntime | ported: `runner.runtime`; a rootless daemon is reported by `doctor` |
| probaci | `--pull missing, always, never` | src/internal/cli/root.go | runner/executor.go | TestImagesArePinned | dropped: probaci checked the value and never used it; an image pinned by digest is the same whenever it is pulled |
| probaci | `--platform` for the workflow stages | src/internal/cli/root.go | plan/plan.go | TestOnlyFailedAndJob | ported: `--job` with the workflow's jobs |
| probaci | `--full-image`: the heavy `act` image | src/internal/platform/adapters.go | ghimport/ghimport.go | TestASetupActionsVersionChoosesTheImage | ported: `image:` on the job; `act` is not used |
| probaci | `init [--force]` | src/internal/cli/init.go | cli/more.go | TestInitWritesEverythingOnce | ported |
| probaci | `init` as an interactive form, `-y` | src/internal/cli/init.go | cli/more.go | TestInitWritesEverythingOnce | dropped: `init` detects everything and asks nothing |
| probaci | `doctor` | src/internal/cli/doctor.go | doctor/doctor.go | TestDoctor | ported |
| probaci | `tui`, one project | src/internal/tui/tui.go | tui/tui.go | TestTheScreenFollowsTheRun | ported |
| probaci | `tui`, several projects | src/internal/cli/tui.go | tui/tui.go | TestSeveralProjectsShareOneScreen | ported |
| probaci | `platforms`: detected CI systems | src/internal/cli/info.go | detect/repo.go | TestEveryCIPlatformIsFoundAndLinted | ported: `detect` and `doctor` |
| probaci | `vcs`: detected version control | src/internal/cli/info.go | doctor/doctor.go | TestDoctorDescribesTheProject | ported: `doctor` |
| probaci | `tools`: tool images and whether they are pinned | src/internal/cli/info.go | config/images.go | TestEveryUnpinnedImageIsListed | ported: `config show` and `doctor` |
| probaci | `docs [topic]` in the terminal | src/assets.go | explain/explain.go | TestEveryRuleAndKindIsExplained | dropped: `explain` covers checks, rules and exit codes; the guides are in `docs/` |
| probaci | `logs`: failed GitHub steps | src/internal/cli/info.go | status/logs.go | TestFailedLogsAreMaskedCleanedAndShort | ported: `remote logs` |
| probaci | `logs`: GitLab | src/internal/cli/info.go | status/gitlab.go | TestGitLabsFailedJobsAreMaskedCleanedAndShort | ported: `remote logs`, with `GITLAB_TOKEN`; probaci asked `glab` for the pipeline's state only |
| probaci | `logs --self`, a diagnostic log kept 14 days | src/internal/logging/logging.go | store/store.go | TestRunsArePrivate | dropped: every run keeps its own logs and record, and `clean` removes old ones |
| probaci | `clean` | src/internal/docker/broker.go | cli/prune.go | TestCleanUsesTheConfiguredRuntime | ported: a run removes its own containers, and `clean --containers` those of a killed one |
| probaci | `clean --all`: other people's containers | src/internal/cli/info.go | cli/prune.go | TestCleanLeavesOtherPeoplesAndRunningContainers | dropped: it can stop someone else's run |
| probaci | `config path`, `show`, `validate`, `schema` | src/internal/cli/config.go | cli/config.go | TestConfigShowsWhatARunUses | ported: `schema` is a command of its own |
| probaci | `config migrate` | src/internal/config/migrate.go | migrate/migrate.go | TestLegacyShellTool | ported |
| probaci | `config init`, `edit`, `reset`, `restore` for a personal file | src/internal/config/manage.go | cli/more.go | TestForceKeepsWhatItReplaces | dropped: there is no personal configuration; `init --force` keeps a copy |
| probaci | `install`, `uninstall`: copy the program to a folder on PATH | src/internal/cli/install.go | docs/installation.md | `make build` | dropped: the program is downloaded from its release or built, and copied by hand |
| probaci | Install scripts for a release: download, check, PATH, completions | src/scripts/install.sh | docs/installation.md | `shasum -a 256 -c checksums.txt` | dropped: local-ci is private and has no release yet, so a script has nothing it could download without a sign-in; `docs/installation.md` has the steps |
| probaci | Shell completion | src/internal/cli/root.go | cli/root.go | `local-ci completion zsh` | ported |
| probaci | A run without a configuration file | src/internal/config/load.go | config/config.go | TestFind | dropped: what is checked is written down and reviewed; `init` writes it in one step |
| probaci | `version`, `--version` | src/internal/version/version.go | version/version.go | TestVersionCommandAndFlagAgree | ported |
| probaci | Banner of the bare command | src/internal/ui/banner.go | cli/root.go | `local-ci` | dropped: decoration; the bare command prints help |
| probaci | Exit codes 0, 1, 2, 125 | src/internal/cli/errors.go | exitcode/exitcode.go | TestJSONAndExitCodes | ported: 0, 1, 2 and 4, with more kinds |

## probaci: configuration

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | Unknown keys refused | src/internal/config/config.go | config/config.go | TestParseRejects | ported |
| probaci | JSON Schema for editors | src/internal/config/manage.go | config/schema | TestPublishedSchemaMatchesEmbedded | ported: `local-ci schema config` prints it. The address in a generated file answers only once this repository is public |
| probaci | System, user and project layers | src/internal/config/load.go | config/config.go | TestFind | dropped: one reviewed file decides what is checked |
| probaci | `PROBACI_BACKEND`, `PROBACI_PULL`, `PROBACI_NO_DOCKER`, `PROBACI_VERIFY_IMAGES` | src/internal/config/load.go | config/config.go | TestDefaultsAndProtectedCannotBeRemoved | dropped: a variable could relax a check without a trace |
| probaci | `PROBACI_HOME`, `XDG_CONFIG_HOME` | src/internal/paths/paths.go | docs/configuration.md | TestTheCacheFolderCanBeNamed | ported: `LOCAL_CI_CACHE_DIR`, and `LOCAL_CI_CONFIG_DIR`, which every test sets |
| probaci | `project.install_cmd`, `test_cmd`, `lint_cmd`, `audit_cmd` | src/internal/stage/util.go | migrate/migrate.go | TestProbaci | ported: `run` and `install` of a job |
| probaci | `project.languages` | src/internal/config/config.go | detect/detect.go | TestDetectors | ported: detected |
| probaci | `docker.resources` memory and cpus | src/internal/docker/broker.go | runner/executor.go | TestContainerArgsAreTheSandbox | ported |
| probaci | `docker.resources.pids_limit` | src/internal/docker/broker.go | runner/executor.go | TestRunnerLimitsAreChecked | ported: `runner.pids`; the default is 1024, and was 512 |
| probaci | `docker.network` | src/internal/docker/broker.go | config/config.go | TestAJobWithNoNetworkReachesOnlyTheReplayServer | ported: `network` of a job |
| probaci | `docker.allow_socket_mount` | src/internal/config/config.go | runner/executor.go | TestContainerArgsAreTheSandbox | dropped: a job with the socket controls the machine |
| probaci | `security.verify_images: strict`, `allow_unsigned` | src/internal/docker/trust.go | config/policy.go | TestAnUnpinnedImageIsRefusedWhenThePolicySaysSo | ported: `runner.unpinned_images`, `runner.allow_unpinned`; an entry names an image or a folder, not any beginning of a name |
| probaci | `security.cosign_identity`, `cosign_issuer` | src/internal/docker/trust.go | runner/signer.go | TestAnImageStartsOnlyWhenItsSignerIsRight | ported: `runner.image_signer`, with the issuer required |
| probaci | cosign result as advice only, without `strict` | src/internal/docker/trust.go | migrate/migrate.go | TestNoSettingGoesWithoutAWord | dropped: a failed signature that stops nothing is a pass; `config migrate` names the setting |
| probaci | `security.registry_mirror` | src/internal/docker/broker.go | config/policy.go | TestOnlyDockerHubsImagesComeFromTheMirror | ported: `runner.registry_mirror` |
| probaci | `platforms` enabled, base_url, token_env | src/internal/config/config.go | status/status.go | TestAnEnterpriseServerGetsItsOwnToken | ported: `--api-url`, `GITHUB_TOKEN`; probaci read none of the three |
| probaci | `stages` list with enabled and options | src/internal/config/config.go | migrate/migrate.go | TestStagesLeftOutOfTheListAreOff | ported: `jobs` |
| probaci | `tools` overrides and own tools | src/internal/tool/registry.go | config/config.go | TestImagesArePinned | ported: `images` and a job's `run` |
| probaci | `secrets_file`, `env_file`: values to mask | src/pkg/probaci/probaci.go | secrets/secrets.go | TestTheRestOfADotenvFileIsMasked | ported: `secrets` with `from: dotenv` |
| probaci | `tui.theme` | src/internal/config/config.go | tui/tui.go | TestATerminalWithoutUnicodeGetsPlainMarks | dropped: probaci never used it; colours follow the terminal |
| probaci | Atomic writes and a lock on the configuration | src/internal/config/manage.go | store/lock.go | TestLockIsExclusiveAndBreaksWhenStale | ported: for runs and caches; nothing else rewrites the configuration |

## probaci: stages

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | detect: node, python, go, rust, ruby, java | src/internal/detect/detect.go | detect/ecosystems.go | TestDetectors | ported, with eight more |
| probaci | Go module in a subfolder | src/internal/detect/detect.go | detect/detect.go | TestMonorepo | ported |
| probaci | Missing lock file reported | src/internal/detect/detect.go | detect/ecosystems.go | TestADependencyAuditIsThereOrItsAbsenceIsSaid | ported |
| probaci | workflow-lint: GitHub, Gitea, Forgejo by actionlint | src/internal/platform/adapters.go | detect/repo.go | TestABrokenGiteaWorkflowFails | ported: in the tools image, which `make tools-image` builds once. The test ends early where actionlint is not installed |
| probaci | workflow-lint: GitLab, Bitbucket, Azure, Travis, Buildkite by yamllint | src/internal/platform/adapters.go | detect/repo.go | TestEveryCIPlatformIsFoundAndLinted | ported: in the tools image |
| probaci | workflow-lint: the vendor's own program for GitLab, CircleCI, Drone, Woodpecker, Jenkins and Travis, when installed | src/internal/platform/adapters.go | detect/repo.go | TestEveryCIPlatformIsFoundAndLinted | dropped: it depended on what was installed and skipped without it; a job can run it. The YAML is still checked; a Jenkinsfile is not YAML and gets no check |
| probaci | secrets: gitleaks | src/internal/stage/stages.go | runner/builtins.go | TestScan | ported: own rules, and gitleaks where it is installed |
| probaci | versions: runtimes a workflow pins | src/internal/stage/stages.go | detect/versions.go | TestVersionsWarnsWhenAWorkflowPinDiffers | ported |
| probaci | lint: golangci-lint, ruff, eslint, clippy, rubocop | src/internal/tool/registry.go | detect/ecosystems.go | TestESLintFindingsAreReadWithoutTheUnixFormatter | ported: where the project uses it, and flake8 too; golangci-lint is built when the image lacks it; `doctor` names a linter that is not used |
| probaci | clean-clone: install and test the last commit | src/internal/stage/stages.go | vcs/vcs.go | TestCommittedRunsTheLastCommit | ported: `run --committed` |
| probaci | Warning about uncommitted files | src/internal/stage/stages.go | cli/commands.go | TestARunSaysThatItTestsUncommittedChanges | ported |
| probaci | audit: npm, pnpm, yarn, pip-audit, govulncheck, cargo-audit, bundler-audit | src/internal/tool/registry.go | detect/ecosystems.go | TestAToolTheImageLacksIsFetched | ported: govulncheck, pip-audit, cargo-audit, pnpm and yarn are fetched when the image lacks them; uv and Poetry need an image that has them, as in probaci |
| probaci | audit: Java by OWASP dependency-check | src/internal/tool/registry.go | detect/ecosystems.go | TestJavaDependenciesAreAudited | ported: trivy |
| probaci | sast: semgrep | src/internal/tool/registry.go | detect/repo.go | TestSASTFindsWhatTheRulesForbid | ported: with the project's own rules. The test ends early where semgrep is not installed |
| probaci | sast: rules from Semgrep's registry | src/internal/tool/registry.go | detect/repo.go | TestSASTReadsTheReportItWritesAndDoesNotAskGit | dropped: needs the network, and the rules may not be redistributed |
| probaci | dockerfile-lint: hadolint | src/internal/stage/stages.go | detect/ecosystems.go | TestDetectors | ported: in the tools image |
| probaci | yaml-lint, off by default | src/internal/stage/stages.go | detect/repo.go | TestOptionalChecksNeedTheProjectsOwnConfig | ported: on where a yamllint configuration exists |
| probaci | container-scan: trivy | src/internal/stage/stages.go | detect/ecosystems.go | TestDetectors | ported: for a project with a Dockerfile, in the tools image |
| probaci | container-scan of a project without a Dockerfile | src/internal/stage/stages.go | migrate/migrate.go | TestADependencyAuditIsThereOrItsAbsenceIsSaid | dropped: the audit jobs read the same lockfiles; `config migrate` gives the command for a job |
| probaci | grype as a second scanner, never used by a stage | src/internal/tool/registry.go | detect/ecosystems.go | TestDetectors | dropped: trivy does this |
| probaci | commitlint, the last commit | src/internal/stage/stages.go | commitlint/commitlint.go | TestCommitlintReadsEveryNewCommit | ported: every new commit |
| probaci | workflow-run: GitHub and Gitea through `act` | src/internal/platform/adapters.go | ghimport/ghimport.go | TestOneWorkflowIsRunByTheNameOfItsJobs | ported: `init` turns the jobs into local-ci's own, in tier full. They are a copy: `doctor` says when their steps or settings differ from the workflow's |
| probaci | workflow-run: GitLab, CircleCI, Drone, Woodpecker through their own programs | src/internal/platform/adapters.go | detect/repo.go | TestEveryCIPlatformIsFoundAndLinted | dropped: probaci skipped without the program, and those that start containers need the socket; a job can run one that does not |
| probaci | A check without a container runtime is skipped | src/internal/stage/stages.go | runner/run.go | TestNoRuntimeIsEnvironmentError | dropped: a check that did not run must not look like a pass |

## probaci: containers, secrets and version control

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | No capabilities, no new privileges, read-only root, `/tmp` in memory | src/internal/docker/broker.go | runner/executor.go | TestContainerArgsAreTheSandbox | ported |
| probaci | Host user on Linux | src/internal/docker/broker.go | runner/executor.go | TestAJobIsNeverRoot | ported |
| probaci | No network unless a tool needs it | src/internal/docker/broker.go | runner/run.go | TestAJobHasNoNetworkUnlessItAsksForOne | ported |
| probaci | Labels for user and run | src/internal/docker/broker.go | runner/executor.go | TestContainerArgsAreTheSandbox | ported |
| probaci | Images pinned by digest | src/internal/tool/digests.json | config/images.go | TestImagesArePinned | ported |
| probaci | Script that refreshes digests | src/scripts/pin-digests.sh | src/scripts/refresh-digests.sh | TestRefreshDigests | ported |
| probaci | Masking of values and token shapes | src/internal/secret/redact.go | secrets/secrets.go | TestCredentialShapesAreMaskedWithoutBeingDeclared | ported |
| probaci | git, hg, svn, fossil, bzr, sl: export the last commit | src/internal/vcs/providers.go | vcs/vcs.go | TestExportHoldsOnlyWhatIsCommitted | ported |
| probaci | p4 and cvs: detected only | src/internal/vcs/providers.go | vcs/vcs.go | TestSystemsThatAreOnlyDetected | ported |
| probaci | Run ID | src/internal/run/runid.go | store/store.go | TestRunIDsAndDirsAreUnique | ported |

## probaci: web UI

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | `serve`, `ui`, port 7844 or the next free one, `--port`, `--addr` | src/internal/web/listen.go | web/listen.go | TestListenTakesTheNextPortUnlessOneWasChosen | ported |
| probaci | `--allow-remote`, `--allow-host` | src/internal/cli/serve.go | cli/serve.go | TestServeRefusesOtherMachinesAndBadPaths | dropped: the sign-in would cross the network in plain text; use an SSH tunnel |
| probaci | `--read-only` | src/internal/web/routes.go | web/server.go | TestReadOnlyHasNoRouteThatChangesAnything | ported |
| probaci | `--no-open`, `PROBACI_NO_BROWSER`, no browser in CI | src/internal/cli/serve.go | cli/serve.go | TestABrowserOpensOnlyForAPerson | ported: `LOCAL_CI_NO_BROWSER` |
| probaci | One-time token, session cookie, CSRF, host check, headers | src/internal/web/security.go | web/security.go | TestSignInWorksOnceAndEnds | ported: with TestChangesNeedOurOwnPageAndItsToken, TestUnknownHostIsRefused and TestEveryPageRendersWithTheFaviconAndTheHeaders |
| probaci | Start a run with chosen stages; cancel it | src/internal/web/handlers.go | web/pages.go | TestOneRunAtATimeAndCancel | ported |
| probaci | One run over every project, with a limit on how many at once | src/internal/web/handlers.go | web/live.go | TestOneRunOverEveryProject | ported |
| probaci | Live output and state | src/internal/web/handlers.go | web/pages.go | TestEventsFollowTheRunToItsEnd | ported |
| probaci | History, also of other programs' runs | src/internal/web/runs.go | web/pages.go | TestARunFromElsewhereIsListedWhileItGoesOn | ported |
| probaci | Report as JSON | src/internal/web/handlers.go | web/pages.go | TestARunStartedHereIsARunLikeAnyOther | ported |
| probaci | Settings page | src/internal/web/handlers.go | web/pages.go | TestSettingsNameTheServerAndTheRunFolder | ported |
| probaci | Licences page | src/internal/web/handlers.go | web/pages.go | TestEveryPageRendersWithTheFaviconAndTheHeaders | ported: the page shows what `local-ci licenses` prints |
| probaci | Stop the server from a page | src/internal/web/instance.go | web/pages.go | TestStopEndsTheServerAndItsRun | ported |
| probaci | `/healthz` with a token | src/internal/web/instance.go | cli/serve.go | TestServePrintsOneDocumentAndServes | dropped: nothing called it; `serve --json` gives the address |
| probaci | Favicon and vendored files checked against a manifest | src/internal/web/embed.go | web/embed.go | TestVendoredFilesMatchTheManifest | ported |

## probaci: library, release and repository

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | Go package for other programs | src/pkg/probaci/probaci.go | mcpserver/mcpserver.go | TestToolsAreListedWithSchemas | dropped: no program imports it; `--json` and MCP serve other tools |
| probaci | macOS, Linux and Windows programs, universal macOS | src/.goreleaser.yaml | src/.goreleaser.yaml | TestTheReleaseBuildsWhatTargetsSays | ported |
| probaci | Linux armv6, armv7 and 386, Windows 386 | src/.goreleaser.yaml | src/.goreleaser.yaml | TestTheReleaseBuildsWhatTargetsSays | ported |
| probaci | deb, rpm and apk files | src/.goreleaser.yaml | src/.goreleaser.yaml | TestTheReleaseBuildsWhatTargetsSays | ported |
| probaci | SBOM and source archive | src/.goreleaser.yaml | src/.goreleaser.yaml | TestReleaseHasTheSourceAndSBOMs | ported |
| probaci | cosign signature of the checksums | src/.goreleaser.yaml | docs/release.md | TestReleaseRunsOnAVersionTagOrOnRequest | dropped: the shared release workflow attests every file instead, for a public repository. While this one is private, a release has `checksums.txt` only |
| probaci | Shared release workflow, on a tag or on request | .github/workflows/release.yml | src/release_workflow_test.go | TestReleaseRunsOnAVersionTagOrOnRequest | ported |
| probaci | Guards: build folder, no image, no `go install` | src/internal/release/layout_test.go | tools/buildlayout/layout.go | TestEveryOtherShapeFails | ported: with TestGoReleaserPublishesNowhereElse and TestNoPageOffersGoInstall |
| probaci | CI: tests, lint, govulncheck, secret scan, own run | .github/workflows/ci.yml | docs/architecture.md | `local-ci run --tier full` | ported: jobs of `.local-ci.yml` |
| probaci | CI: gosec | .github/workflows/ci.yml | src/.golangci.yml | `golangci-lint run --enable-only gosec` | dropped: turning it on means editing a protected lint configuration. It reports 307 lines, and about a dozen with probaci's exclusions, which only a person may mark as safe; those were read on 2026-12-23 and none is a defect |
| probaci | CodeQL and Scorecard workflows | .github/workflows/codeql.yml | docs/trust.md | none | dropped: GitHub offers both for public repositories; local-ci is private |
| probaci | Keepalive workflow for schedules | .github/workflows/keepalive.yml | docs/release.md | none | dropped: GitHub switches off idle schedules in public repositories only; local-ci is private |

## flowforge

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| flowforge | `init [--force]` | src/flowforge/cli.py | cli/more.go | TestInitWritesEverythingOnce | ported |
| flowforge | `.env.example` written by `init` | src/flowforge/templates/env.example | cli/more.go | TestInitWritesEverythingOnce | dropped: it listed `FLOWFORGE_*` settings, which local-ci does not read |
| flowforge | `doctor`: daemon, rootless, disk space | src/flowforge/doctor.py | doctor/doctor.go | TestDoctorSaysWhoseRightsTheRuntimeHas | ported: it warns below 20 GB free and fails below 5 |
| flowforge | `doctor --strict`: warnings fail | src/flowforge/doctor.py | cli/commands.go | TestDoctorStrictFailsOnAWarning | ported: exit 4 on any warning of local-ci's own `doctor` |
| flowforge | A daemon with root rights is a warning | src/flowforge/doctor.py | doctor/doctor.go | TestDoctorSaysWhoseRightsTheRuntimeHas | dropped: `doctor` says it, without a warning; on macOS and Windows the daemon is inside its own VM |
| flowforge | `run [PATHS...]` | src/flowforge/cli.py | cli/commands.go | TestOneWorkflowIsRunByTheNameOfItsJobs | ported: a workflow is named by its jobs, `run --job 'gha:ci:*'`; a file is refused with that hint |
| flowforge | Workflow files outside `.github/workflows` | src/flowforge/cli.py | ghimport/ghimport.go | TestImport | dropped: only a workflow a platform runs is imported (GitHub, Gitea, Forgejo) |
| flowforge | `run --workflows GLOB`: one workflow file | src/flowforge/cli.py | plan/plan.go | TestOneWorkflowIsRunByTheNameOfItsJobs | ported: `run --job 'gha:ci:*'` |
| flowforge | `run --max-concurrent`, `--timeout` | src/flowforge/cli.py | config/config.go | TestFlowForge | ported: `runner.parallel` and `runner.timeout` |
| flowforge | `run --json`: one line per event | src/flowforge/executor.py | runner/events.go | TestEventsAreOneJSONLineEachAndTheReportStaysWhole | ported: `run --events`, on stderr, as the report is on stdout; `finish` has the exit code and the duration |
| flowforge | `run --dry-run` | src/flowforge/cli.py | cli/commands.go | TestDryRunListsTheJobsAndRunsNothing | ported |
| flowforge | `gc` | src/flowforge/cli.py | cli/prune.go | TestCleanLeavesOtherPeoplesAndRunningContainers | ported: `clean --containers` |
| flowforge | `version`, `python -m flowforge` | src/flowforge/cli.py | version/version.go | TestVersionCommandAndFlagAgree | ported |
| flowforge | Exit codes 0, 1, 2, 3, 130 | src/flowforge/cli.py | exitcode/exitcode.go | TestCancelStopsRun | ported: 0, 1, 2 or 3, 4 and 7, with TestJSONAndExitCodes and TestNoRuntimeIsEnvironmentError |
| flowforge | Live progress and summary table | src/flowforge/ui.py | tui/tui.go | TestARealRun | ported |
| flowforge | flowforge.toml, unknown keys refused | src/flowforge/config.py | migrate/migrate.go | TestFlowForge | ported: `config migrate` |
| flowforge | Settings from `.env` and `FLOWFORGE_*` | src/flowforge/config.py | config/config.go | TestDefaultsAndProtectedCannotBeRemoved | dropped: a variable could relax a check without a trace |
| flowforge | Profiles, `--network`, `--allow-network` | src/flowforge/config.py | config/config.go | TestFlowForgeWorkflowJobs | dropped: `network` on each job replaces them: none by default, the package registries for a workflow's jobs |
| flowforge | gVisor and Kata (`--runtime`) | src/flowforge/runtime.py | docs/migration-parity.md | none | dropped: by the owner on 2026-12-22 |
| flowforge | CPU and memory limits | src/flowforge/runtime.py | runner/executor.go | TestContainerArgsAreTheSandbox | ported: `runner.cpus` and `runner.memory`; the default is 4g, and was 2g |
| flowforge | `pids_limit` | src/flowforge/config.py | runner/executor.go | TestFlowForge | ported: `runner.pids` |
| flowforge | `state_dir`, `refresh_hz`, `vcs_type`, `workspace` | src/flowforge/config.py | migrate/migrate.go | TestNoSettingGoesWithoutAWord | dropped: runs are in `.local-ci/runs`, the view updates on events, the rest is detected |
| flowforge | Read-only root, no capabilities, no new privileges, default seccomp, init, non-root | src/flowforge/runtime.py | runner/executor.go | TestContainerArgsAreTheSandbox | ported: with TestContainerRootIsReadOnly and TestAJobIsWhoeverStartedIt. Nothing turns the runtime's own seccomp profile off |
| flowforge | AppArmor `docker-default` named in the hardened profile | src/flowforge/runtime.py | docs/sandbox.md | none | dropped: Docker applies that profile by itself where AppArmor is on |
| flowforge | `/tmp` mounted without execute | src/flowforge/runtime.py | runner/executor.go | TestContainerArgsAreTheSandbox | dropped: compilers and test runners start programs from `/tmp` |
| flowforge | Labels, unique names, clean-up after a signal | src/flowforge/runtime.py | runner/run.go | TestCancelStopsRun | ported |
| flowforge | Artifact folder, copied out without links or paths that escape | src/flowforge/runtime.py | runner/executor.go | TestReportLinksAndPipesAreNotFollowed | ported: `$LOCAL_CI_OUT` |
| flowforge | A log for each job | src/flowforge/executor.py | store/store.go | TestRunsArePrivate | ported |
| flowforge | Workflow files: `on`, env, matrix, `if`, `needs`, shell, working-directory, timeouts, continue-on-error | src/flowforge/parser.py | ghimport/ghimport.go | TestStepsBehaveAsOnGitHub | ported |
| flowforge | Unsupported workflow keys are reported | src/flowforge/parser.py | ghimport/ghimport.go | TestEveryIgnoredWorkflowKeyIsListed | ported |
| flowforge | `GITHUB_*` and `RUNNER_*` variables | src/flowforge/executor.py | ghimport/script.go | TestStepsBehaveAsOnGitHub | ported: every job has them, and the scripts it starts |
| flowforge | Jobs write to the checkout itself | src/flowforge/runtime.py | runner/run.go | TestCommittedRunsTheLastCommit | dropped: a check must not change what it checks; files worth keeping go to `$LOCAL_CI_OUT` |
| flowforge | Leftover containers removed before each run | src/flowforge/cli.py | cli/prune.go | TestCleanLeavesOtherPeoplesAndRunningContainers | dropped: a run removes its own, also when cancelled; `clean --containers` removes those of a killed one |
| flowforge | One upper limit for every job's `timeout-minutes` | src/flowforge/runtime.py | config/config.go | TestFlowForge | dropped: each timeout is in the reviewed configuration, and each tier has a limit; `config migrate` applies the old one |
| flowforge | Python API | src/flowforge/__init__.py | mcpserver/mcpserver.go | TestToolsAreListedWithSchemas | dropped: never published and no program imports it |
| flowforge | Container image with the daemon socket mounted | docker/Dockerfile | docs/images.md | TestToolsImageIsLocal | dropped: the socket gives control of the machine; the tools image is built locally |
| flowforge | Example workflow | examples/hello.yml | docs/getting-started.md | `local-ci init` | ported: `init` reads the project's own workflows |
| flowforge | Narrow gitleaks exceptions | .gitleaks.toml | docs/guardrails.md | TestAnAllowedSecretIsReportedInAnyFile | ported |

---

[← Docs index](../README.md#documentation)
