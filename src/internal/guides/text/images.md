# Images

## Build images

Every default image (`src/internal/config/images.go`) is pinned by the digest of its multi-arch index, resolved from the registries between 2026-11-04 and 2026-12-28, so an arm64 Mac and an amd64 Linux host pull their own architecture of the same release.

| Key | Image |
|---|---|
| base | `debian:trixie-slim` |
| golang | `golang:1.27-trixie` |
| node | `node:26-trixie-slim` |
| bun | `oven/bun:1-slim` |
| python | `python:3.15-slim-trixie` |
| composer | `composer:2`, for PHP projects; it holds PHP |
| php | `php:8.6-cli-trixie` |
| rust | `rust:1-slim-trixie` |
| temurin | `eclipse-temurin:21-jdk` |
| dotnet | `mcr.microsoft.com/dotnet/sdk:10.0` |
| maven, gradle | `maven:3-eclipse-temurin-21`, `gradle:9-jdk21`, for projects without a wrapper of their own |
| ruby | `ruby:3.4-trixie` |
| swift | `swift:6.2` |
| dart | `dart:stable` |
| elixir | `elixir:1.18` |
| terraform | `hashicorp/terraform:1.13` |
| alpine | `alpine:3.22` |
| others | one each for Deno, C and C++, Protobuf, Kubernetes, OpenTofu, Gleam, Erlang, Clojure, Haskell, Julia, R, Perl, Crystal, Scala, SQL, OCaml, Nim, Foundry, Pest, Python with compilers, OSV-Scanner and zizmor: see the file |

The Rust image has neither `rustfmt` nor `clippy`. The install step of a job that uses them fetches them from `static.rust-lang.org` into the project's cache, once for each version; a `rust-toolchain.toml` decides the version.

There is no official multi-arch Flutter image; set `images.flutter` or route Flutter jobs to a VM. To move every pin, in the job defaults and in `image/Dockerfile` together, to the digest its tag has now:

```sh
src/scripts/refresh-digests.sh           # --check only reports, and exits 1 when one is old
```

It needs `docker buildx`, asks the registries and pulls nothing. If one image cannot be read, nothing changes. Dependabot updates the Dockerfile only, so run this after merging one of its pull requests.

## Debian slim, Alpine, distroless

Debian slim (glibc) is the default build image. Alpine (musl) is smaller but is safe only when nothing in the build depends on glibc behaviour: prebuilt native wheels and npm binaries are often glibc-only (`manylinux`, `@esbuild/linux-*-gnu`), DNS resolution and locale handling differ, and musl's allocator can change performance results. Use Alpine for static Go binaries and simple scripts, not for Python with native extensions, Node with native addons, or anything performance-tested.

For runtime images, `init` recommends the final stage of a multi-stage build on distroless: `gcr.io/distroless/static-debian13:nonroot` for static binaries and `gcr.io/distroless/base-debian13:nonroot` for glibc programs (both digest-pinned in `RuntimeImages`). Build and runtime images stay separate.

## The probaci image

`image/Dockerfile` (multi-stage): probaci cross-compiled on the build platform; gitleaks 8.30.1, syft 1.54.1, trivy 0.76.1, grype 0.124.0, hadolint 2.15.1, shfmt 3.14.1 and actionlint 1.7.12 downloaded per architecture and checked against SHA-256 values taken from each release; git, jq, shellcheck, yamllint and openssh from Debian. It runs as uid 10001. `--target go|node|python|php` builds the ecosystem variants, `--target socket` (`make socket-image`) one with the Docker client that starts jobs through the host's daemon ([Sandbox](sandbox.md#jobs-that-need-containers)), which put the same tools on that ecosystem's pinned image so a Go project does not carry Node. Those pins and the job defaults in `src/internal/config/images.go` are the same images; `TestToolsImageStagesMatchTheJobDefaults` fails when they differ.

## Multi-architecture on Apple Silicon

arm64 runs natively. A job with `platform: linux/amd64` runs under the runtime's emulation (QEMU or Rosetta) and its record carries `emulated: true`. Treat results from emulated jobs with care: timing and performance budgets are meaningless, JIT runtimes (JVM, Node, .NET) can be several times slower and hit timeouts, and some syscalls and CPU features (AVX in native wheels, `io_uring`) are missing or behave differently. For an amd64 result you will release on, run the job in an amd64 VM or on an amd64 host.

---

[← Docs index](../README.md#documentation)
