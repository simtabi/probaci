# Installation

probaci is one static Go binary with no runtime dependency.

## Download

Each release on [GitHub](https://github.com/simtabi/probaci/releases) carries `probaci_<os>_<arch>` (`.exe` on Windows) and a `.tar.gz` (`.zip` on Windows) per platform, `probaci_macos_universal` for Apple Silicon and Intel, `.deb`, `.rpm` and `.apk` packages for Linux, and `checksums.txt`. None has been published yet. Check a download before running it:

```sh
cd ~/Downloads && shasum -a 256 -c checksums.txt --ignore-missing
```

Or let a script do that. Download `install.sh` from `src/scripts/` in this repository, read it, then run it:

```sh
bash install.sh              # the latest release; bash install.sh v0.2.0 for that one
```

It downloads the binary for this machine, checks it against `checksums.txt` and installs nothing without a match. It goes to `~/.local/bin`, or to `PROBACI_INSTALL_DIR`, and never asks for root. `install.ps1` does the same on Windows and adds the folder to your `PATH`. Jobs without a container need [Git for Windows](https://gitforwindows.org), which brings the shell they run in. While the repository is private, both need the GitHub CLI, signed in.

A binary you downloaded or built can also copy itself: `./probaci install`. `probaci uninstall` removes it.

## From source

```sh
git clone https://github.com/simtabi/probaci ~/src/probaci
make -C ~/src/probaci build
install -m 0755 ~/src/probaci/build/macos/probaci ~/.local/bin/probaci   # build/linux/ on Linux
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
