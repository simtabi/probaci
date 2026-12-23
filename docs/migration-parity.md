# Migration parity: probaci and flowforge

Every feature of the two tools local-ci replaces, where it was, and where it is now. It was made by reading their code at probaci `e281225` and flowforge `8c8c202`, not their documentation.

## How to read it

- A source path is relative to the old repository. A local-ci path is relative to `src/internal/`, unless it starts with `src/`, `docs/`, `image/` or `.github/`.
- **ported**: local-ci does it, by the same or another name. **partial**: some of it. **missing**: not there. **dropped**: left out on purpose, with the reason.
- A name such as `TestImport` is a Go test: `go -C src test ./... -run TestImport`.
- A dropped row needs the owner's approval before the old repositories go. None is left: the owner asked for all of them on 2026-12-23.

## probaci: commands

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | `run [PATH...]`, one command for the whole pipeline | src/internal/cli/run.go | cli/commands.go | TestFixAndRetryLoop | ported |
| probaci | Several projects in one run, `--repos`, `--jobs` | src/internal/cli/targets.go | cli/commands.go | TestSeveralProjectsGiveOneAnswer | ported: paths and `--parallel-repos` |
| probaci | `PROBACI_REPOS`: the list of projects from the environment | src/internal/cli/targets.go | settings/settings.go | TestProjectsComeFromTheEnvironment | ported: `LOCAL_CI_PROJECTS` |
| probaci | Workspace `members` globs | src/internal/cli/targets.go | detect/detect.go | TestMonorepo | ported: packages are found by themselves; separate projects are given as paths, and the shell expands globs |
| probaci | Project root found from a subfolder | src/internal/discover/root.go | config/config.go | TestFind | ported |
| probaci | `stage NAME`: run one check | src/internal/cli/stage.go | cli/commands.go | TestCancelStopsRun | ported: `run --job NAME` |
| probaci | `--only` | src/internal/cli/root.go | plan/plan.go | TestOnlyFailedAndJob | ported: `--job`, repeatable |
| probaci | `--skip`, and a stage switched off for one run | src/internal/cli/root.go | plan/plan.go | TestASkippedJobIsNamedAndTheRunIsPartial | ported: the run is partial |
| probaci | `--dry-run` | src/internal/cli/run.go | cli/commands.go | TestDryRunListsTheJobsAndRunsNothing | ported |
| probaci | `--json` | src/internal/report/report.go | report/write.go | TestEveryAnswerWithJSONIsOneDocument | ported |
| probaci | `--ci`, plain output, `-q` | src/internal/cli/root.go | cli/commands.go | TestJSONAndExitCodes | ported: output is plain without a terminal; `--quiet`, with TestARunSaysThatItTestsUncommittedChanges |
| probaci | `-v` log level | src/internal/cli/root.go | diag/diag.go | TestDocsAndLogs | ported: `-v`, with `logs --self` |
| probaci | `-C`, `--chdir` | src/internal/cli/root.go | cli/commands.go | TestFind | ported: a path argument |
| probaci | `--config FILE` | src/internal/cli/root.go | app/app.go | TestAnotherConfigurationIsUsedAndSaid | ported: the run is partial |
| probaci | `--no-docker` | src/internal/cli/root.go | runner/run.go | TestOnlyFailedRunsWhatTheLastRunRan | ported: `runner.isolation: host` in the configuration. It runs every job on this machine, where probaci skipped what needs a container; `config migrate` says so |
| probaci | `--backend auto, docker, rootless, podman` | src/internal/docker/broker.go | runner/executor.go | TestDoctorChecksTheConfiguredRuntime | ported: `runner.runtime`; a rootless daemon is reported by `doctor` |
| probaci | `--pull missing, always, never` | src/internal/cli/root.go | runner/executor.go | TestHowAContainerIsStarted | ported: it works here; probaci never used the value |
| probaci | `--platform` for the workflow stages | src/internal/cli/root.go | plan/plan.go | TestOnlyFailedAndJob | ported: `--job` with the workflow's jobs |
| probaci | `--full-image`: the heavy `act` image | src/internal/platform/adapters.go | ghimport/ghimport.go | TestASetupActionsVersionChoosesTheImage | ported: `image:` on the job; `act` is not used |
| probaci | `init [--force]` | src/internal/cli/init.go | cli/more.go | TestInitWritesEverythingOnce | ported |
| probaci | `init` as an interactive form, `-y` | src/internal/cli/init.go | cli/ask.go | TestQuestionsKeepWhatAnEmptyLineMeans | ported: `init --interactive`; without it `init` asks nothing, so no `-y` |
| probaci | `doctor` | src/internal/cli/doctor.go | doctor/doctor.go | TestDoctor | ported |
| probaci | `tui`, one project | src/internal/tui/tui.go | tui/tui.go | TestTheScreenFollowsTheRun | ported |
| probaci | `tui`, several projects | src/internal/cli/tui.go | tui/tui.go | TestSeveralProjectsShareOneScreen | ported |
| probaci | `platforms`: detected CI systems | src/internal/cli/info.go | detect/repo.go | TestEveryCIPlatformIsFoundAndLinted | ported: `detect` and `doctor` |
| probaci | `vcs`: detected version control | src/internal/cli/info.go | doctor/doctor.go | TestDoctorDescribesTheProject | ported: `doctor` |
| probaci | `tools`: tool images and whether they are pinned | src/internal/cli/info.go | config/images.go | TestEveryUnpinnedImageIsListed | ported: `config show` and `doctor` |
| probaci | `docs [topic]` in the terminal | src/assets.go | cli/guides.go | TestTheGuidesAreTheDocumentation | ported: prints the Markdown as it is |
| probaci | `logs`: failed GitHub steps | src/internal/cli/info.go | status/logs.go | TestFailedLogsAreMaskedCleanedAndShort | ported: `remote logs` |
| probaci | `logs`: GitLab | src/internal/cli/info.go | status/gitlab.go | TestGitLabsFailedJobsAreMaskedCleanedAndShort | ported: `remote logs`, with `GITLAB_TOKEN`; probaci asked `glab` for the pipeline's state only |
| probaci | `logs --self`, a diagnostic log kept 14 days | src/internal/logging/logging.go | diag/diag.go | TestTheLogKeepsFourteenDaysAndNothingOfOthers | ported |
| probaci | `clean` | src/internal/docker/broker.go | cli/prune.go | TestCleanUsesTheConfiguredRuntime | ported: a run removes its own containers, and `clean --containers` those of a killed one. `clean` also removes old temporary folders of killed runs |
| probaci | `clean --all`: other people's containers | src/internal/cli/info.go | runner/prune.go | TestPruneTakesEverythingOnlyWhenAsked | ported |
| probaci | `config path`, `show`, `validate`, `schema` | src/internal/cli/config.go | cli/config.go | TestConfigShowsWhatARunUses | ported: `schema` is a command of its own |
| probaci | `config migrate` | src/internal/config/migrate.go | migrate/migrate.go | TestLegacyShellTool | ported |
| probaci | `config init`, `edit`, `reset`, `restore` for a personal file | src/internal/config/manage.go | cli/personal.go | TestThePersonalSettingsFile | ported |
| probaci | `install`, `uninstall`: copy the program to a folder on PATH | src/internal/cli/install.go | cli/install.go | TestInstallAndUninstall | ported |
| probaci | Install scripts for a release: download, check, PATH, completions | src/scripts/install.sh | src/scripts/install.sh | TestTheInstallScriptInstallsOnlyWhatTheChecksumsName | ported: not run against a release, since there is none; to `~/.local/bin`, without sudo; the Windows script was only read |
| probaci | Shell completion | src/internal/cli/root.go | cli/root.go | `local-ci completion zsh` | ported |
| probaci | A run without a configuration file | src/internal/config/load.go | app/app.go | TestDetectRunsAProjectWithoutAConfiguration | ported: `run --detect`; the run is partial |
| probaci | `version`, `--version` | src/internal/version/version.go | version/version.go | TestVersionCommandAndFlagAgree | ported |
| probaci | Banner of the bare command | src/internal/ui/banner.go | cli/root.go | TestTheBannerIsForAPersonWhoWantsIt | ported |
| probaci | Exit codes 0, 1, 2, 125 | src/internal/cli/errors.go | exitcode/exitcode.go | TestJSONAndExitCodes | ported: 0, 1, 2 and 4, with more kinds |

## probaci: configuration

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | Unknown keys refused | src/internal/config/config.go | config/config.go | TestParseRejects | ported |
| probaci | JSON Schema for editors | src/internal/config/manage.go | config/schema | TestPublishedSchemaMatchesEmbedded | ported: `local-ci schema config` prints it. The address in a generated file answers only once this repository is public |
| probaci | System, user and project layers | src/internal/config/load.go | settings/settings.go | TestLaterLayersWin | ported |
| probaci | `PROBACI_BACKEND`, `PROBACI_PULL`, `PROBACI_NO_DOCKER`, `PROBACI_VERIFY_IMAGES` | src/internal/config/load.go | settings/settings.go | TestWhatRelaxesTheReviewedRulesIsSaid | ported: `LOCAL_CI_*`; what relaxes a rule makes the run partial |
| probaci | `PROBACI_HOME`, `XDG_CONFIG_HOME` | src/internal/paths/paths.go | docs/configuration.md | TestTheCacheFolderCanBeNamed | ported: `LOCAL_CI_CACHE_DIR`, and `LOCAL_CI_CONFIG_DIR`, which every test sets |
| probaci | `project.install_cmd`, `test_cmd`, `lint_cmd`, `audit_cmd` | src/internal/stage/util.go | migrate/migrate.go | TestProbaci | ported: `run` and `install` of a job |
| probaci | `project.languages` | src/internal/config/config.go | detect/detect.go | TestDetectors | ported: detected |
| probaci | `docker.resources` memory and cpus | src/internal/docker/broker.go | runner/executor.go | TestContainerArgsAreTheSandbox | ported |
| probaci | `docker.resources.pids_limit` | src/internal/docker/broker.go | runner/executor.go | TestRunnerLimitsAreChecked | ported: `runner.pids`; the default is 1024, and was 512 |
| probaci | `docker.network` | src/internal/docker/broker.go | config/config.go | TestAJobWithNoNetworkReachesOnlyTheReplayServer | ported: `network` of a job |
| probaci | `docker.allow_socket_mount` | src/internal/config/config.go | config/config.go | TestHowAContainerIsStarted | ported: `runner.allow_socket_mount` with `socket` on the job |
| probaci | `security.verify_images: strict`, `allow_unsigned` | src/internal/docker/trust.go | config/policy.go | TestAnUnpinnedImageIsRefusedWhenThePolicySaysSo | ported: `runner.unpinned_images`, `runner.allow_unpinned`; an entry names an image or a folder, not any beginning of a name |
| probaci | `security.cosign_identity`, `cosign_issuer` | src/internal/docker/trust.go | runner/signer.go | TestAnImageStartsOnlyWhenItsSignerIsRight | ported: `runner.image_signer`, with the issuer required |
| probaci | cosign result as advice only, without `strict` | src/internal/docker/trust.go | config/config.go | TestAnAdvisorySignatureIsAWarning | ported: `image_signer.advice` |
| probaci | `security.registry_mirror` | src/internal/docker/broker.go | config/policy.go | TestOnlyDockerHubsImagesComeFromTheMirror | ported: `runner.registry_mirror` |
| probaci | `platforms` enabled, base_url, token_env | src/internal/config/config.go | status/status.go | TestAnEnterpriseServerGetsItsOwnToken | ported: `--api-url`, `GITHUB_TOKEN`; probaci read none of the three |
| probaci | `stages` list with enabled and options | src/internal/config/config.go | migrate/migrate.go | TestStagesLeftOutOfTheListAreOff | ported: `jobs` |
| probaci | `tools` overrides and own tools | src/internal/tool/registry.go | config/config.go | TestImagesArePinned | ported: `images` and a job's `run` |
| probaci | `secrets_file`, `env_file`: values to mask | src/pkg/probaci/probaci.go | secrets/secrets.go | TestTheRestOfADotenvFileIsMasked | ported: `secrets` with `from: dotenv` |
| probaci | `tui.theme` | src/internal/config/config.go | tui/tui.go | TestTheThemeDecidesAboutColour | ported: `auto`, `mono`, `ascii` |
| probaci | Atomic writes and a lock on the configuration | src/internal/config/manage.go | store/lock.go | TestLockIsExclusiveAndBreaksWhenStale | ported: for runs and caches; nothing else rewrites the configuration |

## probaci: stages

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | detect: node, python, go, rust, ruby, java | src/internal/detect/detect.go | detect/ecosystems.go | TestDetectors | ported, with eight more |
| probaci | Go module in a subfolder | src/internal/detect/detect.go | detect/detect.go | TestMonorepo | ported |
| probaci | Missing lock file reported | src/internal/detect/detect.go | detect/ecosystems.go | TestADependencyAuditIsThereOrItsAbsenceIsSaid | ported |
| probaci | workflow-lint: GitHub, Gitea, Forgejo by actionlint | src/internal/platform/adapters.go | detect/repo.go | TestABrokenGiteaWorkflowFails | ported: in the tools image, which `make tools-image` builds once. The test ends early where actionlint is not installed |
| probaci | workflow-lint: GitLab, Bitbucket, Azure, Travis, Buildkite by yamllint | src/internal/platform/adapters.go | detect/repo.go | TestEveryCIPlatformIsFoundAndLinted | ported: in the tools image |
| probaci | workflow-lint: the vendor's own program for GitLab, CircleCI, Drone, Woodpecker, Jenkins and Travis, when installed | src/internal/platform/adapters.go | vendorci/vendorci.go | TestEachPlatformGetsItsOwnProgram | ported: `vendor lint`; tested with stand-ins for the programs |
| probaci | secrets: gitleaks | src/internal/stage/stages.go | runner/builtins.go | TestScan | ported: own rules, and gitleaks where it is installed |
| probaci | versions: runtimes a workflow pins | src/internal/stage/stages.go | detect/versions.go | TestVersionsWarnsWhenAWorkflowPinDiffers | ported |
| probaci | lint: golangci-lint, ruff, eslint, clippy, rubocop | src/internal/tool/registry.go | detect/ecosystems.go | TestESLintFindingsAreReadWithoutTheUnixFormatter | ported: where the project uses it, and flake8 too; golangci-lint is built when the image lacks it; `doctor` names a linter that is not used |
| probaci | clean-clone: install and test the last commit | src/internal/stage/stages.go | vcs/vcs.go | TestCommittedRunsTheLastCommit | ported: `run --committed` |
| probaci | Warning about uncommitted files | src/internal/stage/stages.go | cli/commands.go | TestARunSaysThatItTestsUncommittedChanges | ported |
| probaci | audit: npm, pnpm, yarn, pip-audit, govulncheck, cargo-audit, bundler-audit | src/internal/tool/registry.go | detect/ecosystems.go | TestAToolTheImageLacksIsFetched | ported: govulncheck, pip-audit, cargo-audit, pnpm and yarn are fetched when the image lacks them; uv and Poetry need an image that has them, as in probaci |
| probaci | audit: Java by OWASP dependency-check | src/internal/tool/registry.go | detect/ecosystems.go | TestJavaDependenciesAreAudited | ported: trivy |
| probaci | sast: semgrep | src/internal/tool/registry.go | detect/repo.go | TestSASTFindsWhatTheRulesForbid | ported: with the project's own rules. The test ends early where semgrep is not installed |
| probaci | sast: rules from Semgrep's registry | src/internal/tool/registry.go | config/extras.go | TestInitAddsWhatIsAskedFor | ported: `init --with semgrep-registry` |
| probaci | dockerfile-lint: hadolint | src/internal/stage/stages.go | detect/ecosystems.go | TestDetectors | ported: in the tools image |
| probaci | yaml-lint, off by default | src/internal/stage/stages.go | detect/repo.go | TestOptionalChecksNeedTheProjectsOwnConfig | ported: on where a yamllint configuration exists |
| probaci | container-scan: trivy | src/internal/stage/stages.go | detect/ecosystems.go | TestDetectors | ported: for a project with a Dockerfile, in the tools image |
| probaci | container-scan of a project without a Dockerfile | src/internal/stage/stages.go | config/extras.go | TestInitAddsWhatIsAskedFor | ported: `init --with fs-scan` |
| probaci | grype as a second scanner, never used by a stage | src/internal/tool/registry.go | config/extras.go | TestInitAddsWhatIsAskedFor | ported: `init --with grype` |
| probaci | commitlint, the last commit | src/internal/stage/stages.go | commitlint/commitlint.go | TestCommitlintReadsEveryNewCommit | ported: every new commit |
| probaci | workflow-run: GitHub and Gitea through `act` | src/internal/platform/adapters.go | ghimport/ghimport.go | TestOneWorkflowIsRunByTheNameOfItsJobs | ported: `init` turns the jobs into local-ci's own, in tier full. They are a copy: `doctor` says when their steps or settings differ from the workflow's |
| probaci | workflow-run: GitLab, CircleCI, Drone, Woodpecker through their own programs | src/internal/platform/adapters.go | vendorci/vendorci.go | TestHowTheProgramsEnded | ported: `vendor run`; tested with stand-ins for the programs |
| probaci | A check without a container runtime is skipped | src/internal/stage/stages.go | runner/run.go | TestAJobWithoutARuntimeCanBeLeftOut | ported: `run --skip-unavailable`; the run is partial |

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
| probaci | `--allow-remote`, `--allow-host` | src/internal/cli/serve.go | web/listen.go | TestAServerForOtherMachines | ported |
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
| probaci | `/healthz` with a token | src/internal/web/instance.go | web/server.go | TestHealthNeedsItsOwnToken | ported |
| probaci | Favicon and vendored files checked against a manifest | src/internal/web/embed.go | web/embed.go | TestVendoredFilesMatchTheManifest | ported |

## probaci: library, release and repository

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| probaci | Go package for other programs | src/pkg/probaci/probaci.go | src/pkg/localci/localci.go | TestRun | ported |
| probaci | macOS, Linux and Windows programs, universal macOS | src/.goreleaser.yaml | src/.goreleaser.yaml | TestTheReleaseBuildsWhatTargetsSays | ported |
| probaci | Linux armv6, armv7 and 386, Windows 386 | src/.goreleaser.yaml | src/.goreleaser.yaml | TestTheReleaseBuildsWhatTargetsSays | ported |
| probaci | deb, rpm and apk files | src/.goreleaser.yaml | src/.goreleaser.yaml | TestTheReleaseBuildsWhatTargetsSays | ported |
| probaci | SBOM and source archive | src/.goreleaser.yaml | src/.goreleaser.yaml | TestReleaseHasTheSourceAndSBOMs | ported |
| probaci | cosign signature of the checksums | src/.goreleaser.yaml | src/.goreleaser.yaml | TestReleaseHasTheSourceAndSBOMs | ported: the first release will be the first signature |
| probaci | Shared release workflow, on a tag or on request | .github/workflows/release.yml | src/release_workflow_test.go | TestReleaseRunsOnAVersionTagOrOnRequest | ported |
| probaci | Guards: build folder, no image, no `go install` | src/internal/release/layout_test.go | tools/buildlayout/layout.go | TestEveryOtherShapeFails | ported: with TestGoReleaserPublishesNowhereElse and TestNoPageOffersGoInstall |
| probaci | CI: tests, lint, govulncheck, secret scan, own run | .github/workflows/ci.yml | docs/architecture.md | `local-ci run --tier full` | ported: jobs of `.local-ci.yml` |
| probaci | CI: gosec | .github/workflows/ci.yml | .github/workflows/ci.yml | `make gosec` | ported: what is left out is explained in the `Makefile` |
| probaci | CodeQL and Scorecard workflows | .github/workflows/codeql.yml | .github/workflows/codeql.yml | TestPublicChecksWaitForAPublicRepository | ported: they start when the repository is public and `PUBLIC_CHECKS` is `true` |
| probaci | Keepalive workflow for schedules | .github/workflows/keepalive.yml | .github/workflows/keepalive.yml | TestPublicChecksWaitForAPublicRepository | ported: as above |

## flowforge

| Source repo | Feature | Source path | local-ci path | Test or command | Status |
|---|---|---|---|---|---|
| flowforge | `init [--force]` | src/flowforge/cli.py | cli/more.go | TestInitWritesEverythingOnce | ported |
| flowforge | `.env.example` written by `init` | src/flowforge/templates/env.example | cli/ask.go | TestEnvExampleKeepsWhatIsThere | ported: `init --env-example` |
| flowforge | `doctor`: daemon, rootless, disk space | src/flowforge/doctor.py | doctor/doctor.go | TestDoctorSaysWhoseRightsTheRuntimeHas | ported: it warns below 20 GB free and fails below 5 |
| flowforge | `doctor --strict`: warnings fail | src/flowforge/doctor.py | cli/commands.go | TestDoctorStrictFailsOnAWarning | ported: exit 4 on any warning of local-ci's own `doctor` |
| flowforge | A daemon with root rights is a warning | src/flowforge/doctor.py | doctor/doctor.go | TestDoctorSaysWhoseRightsTheRuntimeHas | ported: on Linux; elsewhere the daemon is in its own VM |
| flowforge | `run [PATHS...]` | src/flowforge/cli.py | cli/commands.go | TestOneWorkflowIsRunByTheNameOfItsJobs | ported: a workflow is named by its jobs, `run --job 'gha:ci:*'`; a file is refused with that hint |
| flowforge | Workflow files outside `.github/workflows` | src/flowforge/cli.py | ghimport/ghimport.go | TestInitAddsWhatIsAskedFor | ported: `init --workflow FILE` |
| flowforge | `run --workflows GLOB`: one workflow file | src/flowforge/cli.py | plan/plan.go | TestOneWorkflowIsRunByTheNameOfItsJobs | ported: `run --job 'gha:ci:*'` |
| flowforge | `run --max-concurrent`, `--timeout` | src/flowforge/cli.py | config/config.go | TestFlowForge | ported: `runner.parallel` and `runner.timeout` |
| flowforge | `run --json`: one line per event | src/flowforge/executor.py | runner/events.go | TestEventsAreOneJSONLineEachAndTheReportStaysWhole | ported: `run --events`, on stderr, as the report is on stdout; `finish` has the exit code and the duration |
| flowforge | `run --dry-run` | src/flowforge/cli.py | cli/commands.go | TestDryRunListsTheJobsAndRunsNothing | ported |
| flowforge | `gc` | src/flowforge/cli.py | cli/prune.go | TestCleanLeavesOtherPeoplesAndRunningContainers | ported: `clean --containers` |
| flowforge | `version`, `python -m flowforge` | src/flowforge/cli.py | version/version.go | TestVersionCommandAndFlagAgree | ported |
| flowforge | Exit codes 0, 1, 2, 3, 130 | src/flowforge/cli.py | exitcode/exitcode.go | TestCancelStopsRun | ported: 0, 1, 2 or 3, 4 and 7, with TestJSONAndExitCodes and TestNoRuntimeIsEnvironmentError |
| flowforge | Live progress and summary table | src/flowforge/ui.py | tui/tui.go | TestARealRun | ported |
| flowforge | flowforge.toml, unknown keys refused | src/flowforge/config.py | migrate/migrate.go | TestFlowForge | ported: `config migrate` |
| flowforge | Settings from `.env` and `FLOWFORGE_*` | src/flowforge/config.py | settings/settings.go | TestLaterLayersWin | ported: the `LOCAL_CI_*` lines |
| flowforge | Profiles, `--network`, `--allow-network` | src/flowforge/config.py | settings/settings.go | TestWhatRelaxesTheReviewedRulesIsSaid | ported: a flag makes the run partial; `runner.profile` does not |
| flowforge | gVisor and Kata (`--runtime`) | src/flowforge/runtime.py | runner/executor.go | TestHowAContainerIsStarted | ported: `runner.oci_runtime`; not run with gVisor or Kata yet |
| flowforge | CPU and memory limits | src/flowforge/runtime.py | runner/executor.go | TestContainerArgsAreTheSandbox | ported: `runner.cpus` and `runner.memory`; the default is 4g, and was 2g |
| flowforge | `pids_limit` | src/flowforge/config.py | runner/executor.go | TestFlowForge | ported: `runner.pids` |
| flowforge | `state_dir`, `refresh_hz`, `vcs_type`, `workspace` | src/flowforge/config.py | settings/settings.go | TestRunsCanBeKeptElsewhere | ported: `workspace` is the path given to a command, and `state_dir` is in your own settings only |
| flowforge | Read-only root, no capabilities, no new privileges, default seccomp, init, non-root | src/flowforge/runtime.py | runner/executor.go | TestContainerArgsAreTheSandbox | ported: with TestContainerRootIsReadOnly and TestAJobIsWhoeverStartedIt. Nothing turns the runtime's own seccomp profile off |
| flowforge | AppArmor `docker-default` named in the hardened profile | src/flowforge/runtime.py | runner/executor.go | TestHowAContainerIsStarted | ported: `runner.apparmor` |
| flowforge | `/tmp` mounted without execute | src/flowforge/runtime.py | runner/executor.go | TestHowAContainerIsStarted | ported: `runner.tmp_noexec` |
| flowforge | Labels, unique names, clean-up after a signal | src/flowforge/runtime.py | runner/run.go | TestCancelStopsRun | ported |
| flowforge | Artifact folder, copied out without links or paths that escape | src/flowforge/runtime.py | runner/executor.go | TestReportLinksAndPipesAreNotFollowed | ported: `$LOCAL_CI_OUT` |
| flowforge | A log for each job | src/flowforge/executor.py | store/store.go | TestRunsArePrivate | ported |
| flowforge | Workflow files: `on`, env, matrix, `if`, `needs`, shell, working-directory, timeouts, continue-on-error | src/flowforge/parser.py | ghimport/ghimport.go | TestStepsBehaveAsOnGitHub | ported |
| flowforge | Unsupported workflow keys are reported | src/flowforge/parser.py | ghimport/ghimport.go | TestEveryIgnoredWorkflowKeyIsListed | ported |
| flowforge | `GITHUB_*` and `RUNNER_*` variables | src/flowforge/executor.py | ghimport/script.go | TestStepsBehaveAsOnGitHub | ported: every job has them, and the scripts it starts |
| flowforge | Jobs write to the checkout itself | src/flowforge/runtime.py | runner/workspace.go | TestJobsCanWorkInTheCheckout | ported: `runner.workspace: checkout` |
| flowforge | Leftover containers removed before each run | src/flowforge/cli.py | runner/prune.go | TestLeftoversGoBeforeTheRun | ported: `runner.clean_leftovers` |
| flowforge | One upper limit for every job's `timeout-minutes` | src/flowforge/runtime.py | config/config.go | TestNoJobRunsLongerThanTheMost | ported: `runner.max_timeout` |
| flowforge | Python API | src/flowforge/__init__.py | src/python/local_ci.py | TestThePythonModule | ported: workflows are read by `detect()`, under `github_workflows` |
| flowforge | Container image with the daemon socket mounted | docker/Dockerfile | image/Dockerfile | `make socket-image` | ported: not built yet: building needs Docker |
| flowforge | Example workflow | examples/hello.yml | docs/getting-started.md | `local-ci init` | ported: `init` reads the project's own workflows |
| flowforge | Narrow gitleaks exceptions | .gitleaks.toml | docs/guardrails.md | TestAnAllowedSecretIsReportedInAnyFile | ported |

---

[← Docs index](../README.md#documentation)
