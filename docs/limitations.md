# Limitations

What probaci cannot do yet, and what it would take.

| Limitation | What it would take |
|---|---|
| Container mode is checked by hand, with `make container-check`, last passed on 2026-12-22 with Docker under OrbStack on arm64: user, capabilities, read-only root, network, registry access, paid calls and separate folders. Services, installs, replayed AI calls and Podman were not part of it | running the check in CI, and adding those cases |
| VM runners and Packer templates were not run against Parallels, VMware or Vagrant; the Windows `autounattend.xml` has a placeholder password and the macOS `parallels-ipsw` fields are unvalidated | a Mac with Parallels Pro and a Linux/Windows host with Workstation Pro to build each template once, render the Windows password with `templatefile()`, and record working snapshots |
| Tests that need a local server (egress proxy, AI replay/record/caps, LLM fixture run, status and remote logs) skip where binding a local port is forbidden, as in the build sandbox | run them where local binding is allowed (`sandbox.network.allowLocalBinding: true`, or CI) |
| The egress proxy is advisory for programs that ignore `HTTP(S)_PROXY` on a bridged container network; only `network: none` and the sandbox's internal network are hard boundaries | a per-run internal network with the proxy as the only gateway for `network: registry` jobs, as the sandbox launcher already does |
| Paid services are recognised by name. A job with `network: open` that calls one by its IP address is not stopped; `--no-container`, `isolation: host` and `socket: true` give a job this machine's own access | rules by address, which change often, or a gateway that reads the name in the TLS handshake |
| AI replay only works through base-URL variables; an SDK or client with a hard-coded URL bypasses it (the egress guard still blocks and fails the run) | a TLS-intercepting proxy with a per-run CA, or SDK-specific shims |
| Local-model mode forwards OpenAI-compatible APIs only | request/response translation for the Anthropic and Gemini APIs |
| The import of GitHub, Gitea and Forgejo workflows fills in `matrix` values and secrets; other `${{ }}` expressions outside `if:` become empty. It ignores `outputs`, `environment`, `permissions` and `concurrency`, a `ref` of `actions/checkout` other than the tested commit, its `repository` and `submodules`, a `path` the project has already, inputs of setup actions other than the version, and options of a job's `container`, and does not inline local composite actions or reusable workflows; each is listed | evaluating expressions everywhere, reading other commits from local git, and recursive import |
| Imported `if:` conditions are decided once, at `init`, as for a pull request that is not a draft, or for a push where the workflow has no pull requests. A condition that needs more, such as a step's outputs, is listed and its step or job always runs | asking again at each run |
| Workflow files of CI platforms other than GitHub, Gitea and Forgejo are checked for YAML syntax only, and a Jenkinsfile not at all | `probaci vendor lint` runs the platform's own linter where you installed it; CircleCI's, Travis's and Jenkins's need their servers |
| Tools that an image lacks are fetched or built the first time and kept in the project's cache. golangci-lint can take longer than the 30 s budget of pre-commit, and cargo-audit took 8 minutes in a container on 2026-12-23, close to the 10 minutes of pre-push. On the host runner cargo-audit is installed into `~/.cargo` | images that hold them; until then, run the job once by its name with `--job` |
| pnpm and yarn are fetched from npm in the version `packageManager` names, or in a fixed one. Other package managers an image lacks, such as uv and Poetry, need an image of your own under `images` | images with each of them |
| `commitlint` does not run a configuration written in JavaScript or TypeScript, and lists the rules it does not know | running commitlint itself, which needs Node |
| `--changed-only` uses package directories and workspace dependencies, not Turborepo/Nx task graphs | read `turbo run --dry=json` / `nx show projects --affected` when present |
| gVisor, Kata, a named AppArmor profile, `tmp_noexec`, `socket: true` and the `socket` image are covered by tests of the arguments given to the runtime. None has started a container yet | running each on a Linux host that has it |
| The jobs that `init` writes for Maven, Gradle, .NET, Cargo, Poetry, Bundler, Mix and Dart follow the documentation of those tools. No run with the tools themselves was made | a run on a real project of each |
| `install.ps1`, the Windows VM script and the vendor programs of `probaci vendor` were never run here; the tests use stand-ins for the programs | a Windows machine, and an account with each vendor |
| Test-level `--only-failed` re-runs whole jobs, not single tests | per-framework filters (`go test -run`, `pytest --lf`, `vitest --changed`) |
| Guardrails are text and diff heuristics: a determined agent could weaken a test in ways no marker shows (an assertion turned into a no-op) | mutation testing on changed code, or assertion counting per framework |
| Guardrails do not follow the scripts a job calls: weakening `check.sh` is not reported when the job still runs `./check.sh` | hashing the files a command names, or listing them under `guardrails.protected` with a rule for edits |
| AI replay in a container job with no network, or with `services`, needs the tools image, which is built on this machine; without it those jobs run and a recorded call cannot connect. VM jobs have no route to it, and `network: open` jobs only where the runtime resolves `host.docker.internal` | the same relay for VM and open jobs |
| The base is found through local git refs. Someone who can move `origin/<base>`, or the local base branch when there is no origin, can hide a change from the guardrails on that machine | comparing with the base branch as the server reports it, for example in the remote workflow |
| The run record is signed by a per-user key; it proves which machine signed, not that the person reviewed | key registration per developer, and signing with a hardware-backed key (Secure Enclave, YubiKey) or Sigstore keyless signing |
| Guardrails, hooks, `--staged`, `--changed-only` and commit statuses need git. In a checkout of another system the tier runs, with a warning that nothing checked for weakened checks | reading each system's history |
| `run --committed` refuses Perforce and CVS checkouts, which it only recognises | exporting from their servers; Sapling is covered by a stand-in program, not a real checkout |
| Rules switched off in a linter's own configuration are not reported: ESLint's `'off'`, mypy's `strict = false`, an emptied `select`, a linter taken out of golangci-lint's `enable`. `package.json`, `tsconfig.json` and `.flake8` are not protected unless you list them in `guardrails.protected` | reading each tool's own format |
| A hook manager that finds its scripts by the name it runs under (overcommit) stops running them once `hooks install` has set its hook aside; husky is recognised and left alone | recognising each manager |
| Limits written as a list (ESLint's `max-lines: [error, 300]`) or under RuboCop's `Max:` are not compared | reading each tool's own format |
| `remote logs` masks the values of `env` and `dotenv` secrets; it names the others, which are masked only when they look like a credential | asking the password manager for them |
| On the host runner a job runs as you, so one that goes looking for it can reach another job's copy of the project, or the original. Containers and VMs see only their own | running the jobs in containers |
| Installed tools that hold absolute paths, such as a Python virtualenv on the host runner, still point at the original snapshot. A Python project installed in editable mode (`pip install -e .`, `uv sync`) is imported from there, so its coverage can come out empty | the container runner, where every copy has the same path, or `runner.workspace: shared` |
| `status post` and the remote workflow are GitHub-only; `remote logs` reads GitHub and GitLab, but not the child pipelines a GitLab pipeline starts | GitLab commit statuses and Bitbucket build statuses behind the same interface |
| The tools image is built on each machine (`make tools-image`) from a probaci checkout, never pulled, so a machine with only the release binary must clone the repository once to get it, and the image is not digest-pinned | building it from the binary's embedded sources on first use |
| Service images (`postgres:17-trixie`, ...) are tag-pinned, not digest-pinned | resolve and record their digests like the build images |
| Windows host: the host runner needs Git Bash's `sh`; disk-space checks are skipped | a PowerShell job shell and `GetDiskFreeSpaceEx` |
| Files that a sparse checkout leaves out are not in the run, and whoever can write the project's git folder can turn one on. A test left out that way is noticed only when the last passing run had it | refusing the push and the status when files below the project are left out |
| A committed `.gitattributes` can give a file an encoding in which different bytes read as the same text (UTF-7); an edit between two such spellings is not found | comparing such files byte for byte |
| Git submodules are not part of a run; it says so when a project has them | copying each submodule at its recorded commit |
| The `eval` job runs on this machine with live credentials; it runs in a copy without what other jobs added and refuses to start when one changed the project, but its own script is trusted | running the eval in a container behind the same capped server |
| macOS and iOS builds need a macOS VM or host; there is no container option | none beyond Apple's licence terms |

---

[← Docs index](../README.md#documentation)
