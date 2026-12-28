# Installation

probaci is one static Go binary with no runtime dependency.

## Download

Each release on [GitHub](https://github.com/simtabi/probaci/releases) carries `probaci_<os>_<arch>` (`.exe` on Windows) and a `.tar.gz` (`.zip` on Windows) per platform, `probaci_macos_universal` for Apple Silicon and Intel, `.deb`, `.rpm` and `.apk` packages for Linux, and `checksums.txt`. None has been published yet. Check a download before running it:

```sh
cd ~/Downloads && shasum -a 256 -c checksums.txt --ignore-missing
```

A binary you downloaded or built can also copy itself: `./probaci install`. `probaci uninstall` removes it.

## <a name="script"></a>With the script

```sh
curl -fsSLo /tmp/install-probaci.sh https://raw.githubusercontent.com/simtabi/probaci/main/src/scripts/install.sh && less /tmp/install-probaci.sh && bash /tmp/install-probaci.sh
```

On Windows, in PowerShell:

```powershell
iwr -UseBasicParsing https://raw.githubusercontent.com/simtabi/probaci/main/src/scripts/install.ps1 -OutFile $env:TEMP\install-probaci.ps1; notepad $env:TEMP\install-probaci.ps1; powershell -ExecutionPolicy Bypass -File $env:TEMP\install-probaci.ps1
```

| | |
|---|---|
| While there is no release, or with `--source` (`-Source`) | it builds probaci here. It uses your Go, or fetches one from go.dev, checks it against the checksum go.dev names, and removes it again |
| With a release | it downloads the binary for this machine and checks it against `checksums.txt`. Without a match nothing is installed |
| A version | `bash install.sh v0.2.0`, or `-Version v0.2.0` |
| Where | `~/.local/bin`, or the folder in `PROBACI_INSTALL_DIR`; on Windows `%LOCALAPPDATA%\Programs\probaci`, which it adds to your `PATH` |

It never asks for root and changes no other program. Jobs without a container need [Git for Windows](https://gitforwindows.org) there, which brings the shell they run in.

## <a name="systems"></a>Which systems

| System | Processors | Known so far |
|---|---|---|
| macOS | arm64, x64 | used every day on arm64 |
| Linux | x64, arm64, armv6, armv7, 386, riscv64, ppc64le, s390x | tried on Ubuntu arm64; the others are built only |
| Windows | x64, arm64, 386 | binary tried on Windows 11 (arm64); the script's own build was not |
| FreeBSD | x64, arm64 | built only. There is no container runtime probaci knows, so jobs run on the host |

## From source

```sh
git clone https://github.com/simtabi/probaci ~/src/probaci
make -C ~/src/probaci build
install -m 0755 ~/src/probaci/build/macos/probaci ~/.local/bin/probaci   # build/linux/ on Linux
```

Pin a version by checking out a tag before building. Binaries are published on the GitHub release and nowhere else (see [release](release.md)): the Homebrew cask and the `ghcr.io` image that were configured are frozen and never published.

## Set up a project

```sh
cd ~/code/shop && probaci setup
```

It writes the configuration, installs the git hooks, adds the section for agents, and checks this computer. You can run it again at any time: what is there stays. `--no-hooks` and `--no-agent-docs` leave parts out. It installs no other program; it prints how to get each one that is missing.

## What else to install

| For | Install | Why |
|---|---|---|
| Container jobs (default) | Colima (MIT), Podman or Rancher Desktop (Apache-2.0), OrbStack ($8/user/month commercial), or Docker Desktop (paid at 250+ staff or $10M+ revenue) | every job runs in a fresh container |
| VM jobs | Parallels Desktop Pro/Business, VMware Fusion/Workstation, or Vagrant | Windows, macOS and kernel-level jobs |
| Better secret scanning | gitleaks | runs beside the builtin scanner |
| Full SBOM with licences | syft | otherwise a lockfile-derived SBOM |
| Image scans | trivy | `image-scan` jobs |
| CI files | actionlint, yamllint | `workflow-lint-*` and `yaml-lint` jobs |
| Static security analysis | semgrep | `sast` jobs, with the project's own rules |
| A second vulnerability scanner | grype | the `grype` job of `init --with grype` |

`probaci doctor` checks all of these and prints a fix for each.

## The image

`image/Dockerfile` builds the tools image (probaci, gitleaks, syft, trivy, grype, hadolint, actionlint, shellcheck, shfmt, yamllint). probaci's container jobs for Dockerfiles and shell scripts, the `.probaci/Dockerfile` that `probaci init` writes, and `bin/probaci-sandbox` all use it as `localhost/probaci:tools`, which is built on this machine and never pulled from any registry. Build it once, for this machine's platform, from a probaci checkout:

```sh
make -C ~/src/probaci tools-image                     # CONTAINER=podman to build it with Podman
```

A job that needs it before it exists stops with an environment error that prints that command. Configurations written before 2026-11-13 name `ghcr.io/simtabi/probaci:tools`, which was never published; probaci reads that name as `localhost/probaci:tools`.

To prove that container mode works on this machine, run the check. It builds the tools image, then runs two small projects that try what a job must not be able to do:

```bash
make -C ~/src/probaci container-check               # CONTAINER=podman for Podman
```

The multi-arch build of every variant (`tools`, `go`, `node`, `python`, `php`, for linux/amd64 and linux/arm64) is `make image` (`docker buildx bake -f image/docker-bake.hcl`). No release publishes any of them.

Inside the image jobs run on its host runner (`PROBACI_ISOLATION=host` is honoured only inside a container): the image is the sandbox. See [sandbox](sandbox.md).

## Devcontainer

`probaci init` writes `.devcontainer/devcontainer.json` and `.probaci/Dockerfile` (the project's toolchain on a digest-pinned base, with probaci and the scanners copied in). Open the project in any devcontainer-aware editor, or use `bin/probaci-sandbox` for an agent session.

## Updating

```sh
git -C ~/src/probaci pull --ff-only && make -C ~/src/probaci build
```

---

[← Docs index](../README.md#documentation)
