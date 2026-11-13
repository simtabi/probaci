# Installation

local-ci is one static Go binary with no runtime dependency.

## Download

Each release on [GitHub](https://github.com/simtabi/local-ci/releases) carries `local-ci_<os>_<arch>` (`.exe` on Windows) and a `.tar.gz` (`.zip` on Windows) per platform, `local-ci_macos_universal` for Apple Silicon and Intel, and `checksums.txt`. None has been published yet. Check a download before running it:

```sh
cd ~/Downloads && shasum -a 256 -c checksums.txt --ignore-missing
```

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

`local-ci doctor` checks all of these and prints a fix for each.

## The image

`image/Dockerfile` builds `ghcr.io/simtabi/local-ci:tools` (local-ci, gitleaks, syft, trivy, hadolint, shellcheck, shfmt) for linux/amd64 and linux/arm64, plus `go`, `node`, `python` and `php` variants:

```sh
docker buildx bake -f image/docker-bake.hcl
```

The image is built locally; a release does not publish it to `ghcr.io`.

Inside the image jobs run on its host runner (`LOCAL_CI_ISOLATION=host` is honoured only inside a container): the image is the sandbox. See [sandbox](sandbox.md).

## Devcontainer

`local-ci init` writes `.devcontainer/devcontainer.json` and `.local-ci/Dockerfile` (the project's toolchain on a digest-pinned base, with local-ci and the scanners copied in). Open the project in any devcontainer-aware editor, or use `bin/local-ci-sandbox` for an agent session.

## Updating

```sh
git -C ~/src/local-ci pull --ff-only && make -C ~/src/local-ci build
```

---

[← Docs index](../README.md#documentation)
