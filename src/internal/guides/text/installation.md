# Installation

local-ci is one static Go binary with no runtime dependency.

## Download

Each release on [GitHub](https://github.com/simtabi/local-ci/releases) carries `local-ci_<os>_<arch>` (`.exe` on Windows) and a `.tar.gz` (`.zip` on Windows) per platform, `local-ci_macos_universal` for Apple Silicon and Intel, `.deb`, `.rpm` and `.apk` packages for Linux, and `checksums.txt`. None has been published yet. Check a download before running it:

```sh
cd ~/Downloads && shasum -a 256 -c checksums.txt --ignore-missing
```

Or let a script do that. Download `install.sh` from `src/scripts/` in this repository, read it, then run it:

```sh
bash install.sh              # the latest release; bash install.sh v0.1.0 for that one
```

It downloads the binary for this machine, checks it against `checksums.txt` and installs nothing without a match. It goes to `~/.local/bin`, or to `LOCAL_CI_INSTALL_DIR`, and never asks for root. `install.ps1` does the same on Windows and adds the folder to your `PATH`; it has not been run on a Windows machine yet. While the repository is private, both need the GitHub CLI, signed in.

A binary you downloaded or built can also copy itself: `./local-ci install`. `local-ci uninstall` removes it.

## From source

```sh
git clone https://github.com/simtabi/local-ci ~/src/local-ci
make -C ~/src/local-ci build
install -m 0755 ~/src/local-ci/build/macos/local-ci ~/.local/bin/local-ci   # build/linux/ on Linux
```

Pin a version by checking out a tag before building. Binaries are published on the GitHub release and nowhere else (see [release](release.md)): the Homebrew cask and the `ghcr.io` image that were configured are frozen and never published.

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

`local-ci doctor` checks all of these and prints a fix for each.

## The image

`image/Dockerfile` builds the tools image (local-ci, gitleaks, syft, trivy, grype, hadolint, actionlint, shellcheck, shfmt, yamllint). local-ci's container jobs for Dockerfiles and shell scripts, the `.local-ci/Dockerfile` that `local-ci init` writes, and `bin/local-ci-sandbox` all use it as `localhost/local-ci:tools`, which is built on this machine and never pulled from any registry. Build it once, for this machine's platform, from a local-ci checkout:

```sh
make -C ~/src/local-ci tools-image                     # CONTAINER=podman to build it with Podman
```

A job that needs it before it exists stops with an environment error that prints that command. Configurations written before 2026-11-13 name `ghcr.io/simtabi/local-ci:tools`, which was never published; local-ci reads that name as `localhost/local-ci:tools`.

To prove that container mode works on this machine, run the check. It builds the tools image, then runs two small projects that try what a job must not be able to do:

```bash
make -C ~/src/local-ci container-check               # CONTAINER=podman for Podman
```

The multi-arch build of every variant (`tools`, `go`, `node`, `python`, `php`, for linux/amd64 and linux/arm64) is `make image` (`docker buildx bake -f image/docker-bake.hcl`). No release publishes any of them.

Inside the image jobs run on its host runner (`LOCAL_CI_ISOLATION=host` is honoured only inside a container): the image is the sandbox. See [sandbox](sandbox.md).

## Devcontainer

`local-ci init` writes `.devcontainer/devcontainer.json` and `.local-ci/Dockerfile` (the project's toolchain on a digest-pinned base, with local-ci and the scanners copied in). Open the project in any devcontainer-aware editor, or use `bin/local-ci-sandbox` for an agent session.

## Updating

```sh
git -C ~/src/local-ci pull --ff-only && make -C ~/src/local-ci build
```

---

[← Docs index](../README.md#documentation)
