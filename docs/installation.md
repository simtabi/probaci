# Installation

local-ci is one static Go binary with no runtime dependency.

## From source

```sh
git clone https://github.com/simtabi/local-ci ~/src/local-ci
make -C ~/src/local-ci build
install -m 0755 ~/src/local-ci/build/local-ci ~/.local/bin/local-ci
```

Pin a version by checking out a tag before building. Binary releases, the Homebrew cask and the published image are on hold (see [release](release.md)); the configuration for them exists and is tested, but nothing is published yet.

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

Inside the image jobs run on its host runner (`LOCAL_CI_ISOLATION=host` is honoured only inside a container): the image is the sandbox. See [sandbox](sandbox.md).

## Devcontainer

`local-ci init` writes `.devcontainer/devcontainer.json` and `.local-ci/Dockerfile` (the project's toolchain on a digest-pinned base, with local-ci and the scanners copied in). Open the project in any devcontainer-aware editor, or use `bin/local-ci-sandbox` for an agent session.

## Updating

```sh
git -C ~/src/local-ci pull --ff-only && make -C ~/src/local-ci build
```

---

[← Docs index](../README.md#documentation)
