# syntax=docker/dockerfile:1
# probaci tools image: the probaci binary plus the linters and scanners its
# builtin and generated jobs call. Multi-arch (linux/amd64, linux/arm64); every
# base is pinned by the digest of its multi-arch index and every downloaded tool
# by its SHA-256, per architecture. Build: docker buildx bake -f image/docker-bake.hcl

ARG GO_IMAGE=golang:1.27-trixie@sha256:c65ecfe613b539ac74c62a4c3b2c27e8f8a6076384c8f27e8a3c0f3be17cc385
ARG BASE_IMAGE=debian:trixie-slim@sha256:f6b08b09a05725f9431502d3b5714f5c4576e82c1a84fa1debe0c24a7e0c3ec4

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY src/go.mod src/go.sum ./
RUN go mod download
COPY src/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X github.com/simtabi/probaci/src/internal/version.Version=${VERSION}" \
      -o /out/probaci ./cmd/probaci

FROM ${BASE_IMAGE} AS fetch
ARG TARGETARCH
# For this build only, so apt does not look for a terminal to ask questions at.
ARG DEBIAN_FRONTEND=noninteractive
# Versions and checksums resolved from each project's GitHub release on 2026-11-04.
ARG GITLEAKS=8.30.1 SYFT=1.54.1 TRIVY=0.76.1 HADOLINT=2.15.1 SHFMT=3.14.1
# actionlint: resolved from its GitHub release on 2026-12-22.
ARG ACTIONLINT=1.7.12
# grype: resolved from its GitHub release on 2026-12-23.
ARG GRYPE=0.124.0
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && rm -rf /var/lib/apt/lists/*
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) gl=x64; gls=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb; \
             sys=c069905b391cc4c20a5ba65ad5c10be2a7ba074f8ea6ad203e24d14e303dad47; \
             tv=64bit; tvs=c7cbe3137fb8a48a17574bede3dd6beb16742d1e9772929940fc90082c39d9c0; \
             hl=x86_64; hls=c7187db94eeeeca956519a6af171adc31453941a1e777961f6e680f697c8c507; \
             als=8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8; \
             sfs=76e77641faa025814b77f153b29796b8e6fa2fca03e0c76a691608b86c7ea7bf; \
             gys=eac3d7bfde660dcf286c32da3e470e1dd957fe5fe31bf4b32967587b35fb28fe ;; \
      arm64) gl=arm64; gls=e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080; \
             sys=dfdf0537610113edbefe1f1fc6548bc957b2d77439636ec824fcf0e10d46d054; \
             tv=ARM64; tvs=e174dff2a6dba5e3ae41f8d0537a6324405bd08132497340304c6b20e0f16a1f; \
             hl=arm64; hls=f6198ef8090f404dbb771abfee086eb8c48ac177f30da7fd3510aca35b344b5d; \
             als=325e971b6ba9bfa504672e29be93c24981eeb1c07576d730e9f7c8805afff0c6; \
             sfs=5f2db09dae91fca848f7adbdd014632e921a383863a2ad7e0450ad3aba0c6489; \
             gys=aa47fcf12b17facbb55c7d620ce2eb819e2bc4a2fd3f1b5a67c416532cb5f145 ;; \
      *) echo "unsupported arch $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    mkdir -p /out; cd /tmp; \
    get() { curl -fsSL --retry 3 -o "$1" "$2"; echo "$3  $1" > sum; sha256sum -c sum; }; \
    get gl.tgz "https://github.com/gitleaks/gitleaks/releases/download/v${GITLEAKS}/gitleaks_${GITLEAKS}_linux_${gl}.tar.gz" "$gls"; tar -xzf gl.tgz -C /out gitleaks; \
    get sy.tgz "https://github.com/anchore/syft/releases/download/v${SYFT}/syft_${SYFT}_linux_${TARGETARCH}.tar.gz" "$sys"; tar -xzf sy.tgz -C /out syft; \
    get gy.tgz "https://github.com/anchore/grype/releases/download/v${GRYPE}/grype_${GRYPE}_linux_${TARGETARCH}.tar.gz" "$gys"; tar -xzf gy.tgz -C /out grype; \
    get tv.tgz "https://github.com/aquasecurity/trivy/releases/download/v${TRIVY}/trivy_${TRIVY}_Linux-${tv}.tar.gz" "$tvs"; tar -xzf tv.tgz -C /out trivy; \
    get /out/hadolint "https://github.com/hadolint/hadolint/releases/download/v${HADOLINT}/hadolint-linux-${hl}" "$hls"; \
    get /out/shfmt "https://github.com/mvdan/sh/releases/download/v${SHFMT}/shfmt_v${SHFMT}_linux_${TARGETARCH}" "$sfs"; \
    get al.tgz "https://github.com/rhysd/actionlint/releases/download/v${ACTIONLINT}/actionlint_${ACTIONLINT}_linux_${TARGETARCH}.tar.gz" "$als"; tar -xzf al.tgz -C /out actionlint; \
    chmod 0755 /out/*

FROM ${BASE_IMAGE} AS tools
ARG DEBIAN_FRONTEND=noninteractive
# git for guardrails and snapshots, shellcheck, yamllint and jq from Debian's archive
# (versions fixed by the pinned base's suite), openssh-client for VM jobs.
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates git curl jq shellcheck yamllint openssh-client tini \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 ci && useradd --uid 10001 --gid ci --create-home --shell /bin/bash ci \
    && mkdir -p /work && chown ci:ci /work
COPY --from=fetch /out/ /usr/local/bin/
COPY --from=build /out/probaci /usr/local/bin/probaci
# Inside this image the image is the sandbox: jobs run on its host runner.
ENV CI=true PROBACI_ISOLATION=host TINI_SUBREAPER=1 HOME=/home/ci
USER ci
WORKDIR /work
LABEL org.opencontainers.image.source="https://github.com/simtabi/probaci" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.description="probaci with linters and scanners; an agent sandbox when run with bin/probaci-sandbox"
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["probaci", "--help"]

# The tools with a container runtime's command, for running jobs in containers from
# inside a container. It works only with the host's runtime socket mounted, which is
# root on the host: docs/sandbox.md says how and when. `make socket-image` builds it.
FROM tools AS socket
COPY --from=docker:29-cli@sha256:cc8dfc3346c62e18fef4a763004e6a4a09edbe23c2796b5a531bc416fea27439 /usr/local/bin/docker /usr/local/bin/docker
ENV PROBACI_ISOLATION=container

# Ecosystem variants layer a digest-pinned toolchain under the same tools, so a
# Go project does not carry Node and vice versa. Selected with --target.
FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS go
COPY --from=tools /usr/local/bin/ /usr/local/bin/
COPY --from=tools /usr/bin/tini /usr/bin/tini
RUN groupadd --gid 10001 ci && useradd --uid 10001 --gid ci --create-home ci && mkdir -p /work && chown ci:ci /work
ENV CI=true PROBACI_ISOLATION=host TINI_SUBREAPER=1 HOME=/home/ci GOPATH=/home/ci/go
USER ci
WORKDIR /work
ENTRYPOINT ["/usr/bin/tini", "--"]

FROM node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS node
ARG DEBIAN_FRONTEND=noninteractive
COPY --from=tools /usr/local/bin/ /usr/local/bin/
COPY --from=tools /usr/bin/tini /usr/bin/tini
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 ci && useradd --uid 10001 --gid ci --create-home ci && mkdir -p /work && chown ci:ci /work \
    && npm install --global --force --no-audit --no-fund pnpm@10.28.0 yarn@1.22.22 && npm cache clean --force
ENV CI=true PROBACI_ISOLATION=host TINI_SUBREAPER=1 HOME=/home/ci
USER ci
WORKDIR /work
ENTRYPOINT ["/usr/bin/tini", "--"]

FROM python:3.15-slim-trixie@sha256:0f67aa500f18586fe4e9bb124c4431661e28e5254fddab76027fc8b8fc751b8a AS python
ARG DEBIAN_FRONTEND=noninteractive
COPY --from=tools /usr/local/bin/ /usr/local/bin/
COPY --from=tools /usr/bin/tini /usr/bin/tini
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 ci && useradd --uid 10001 --gid ci --create-home ci && mkdir -p /work && chown ci:ci /work
ENV CI=true PROBACI_ISOLATION=host TINI_SUBREAPER=1 HOME=/home/ci PIP_DISABLE_PIP_VERSION_CHECK=1
USER ci
WORKDIR /work
ENTRYPOINT ["/usr/bin/tini", "--"]

FROM php:8.6-cli-trixie@sha256:a0db6ef9e38b73a8f87ea30c1797bbb7425f4213488c98d43a25d989916b0a50 AS php
ARG DEBIAN_FRONTEND=noninteractive
COPY --from=tools /usr/local/bin/ /usr/local/bin/
COPY --from=tools /usr/bin/tini /usr/bin/tini
COPY --from=composer:2@sha256:5190d9b445add2fa26090108273cb1ef1e1af98175201c737b85b3c4f90fbf7c /usr/bin/composer /usr/local/bin/composer
RUN apt-get update && apt-get install -y --no-install-recommends git unzip ca-certificates && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 ci && useradd --uid 10001 --gid ci --create-home ci && mkdir -p /work && chown ci:ci /work
ENV CI=true PROBACI_ISOLATION=host TINI_SUBREAPER=1 HOME=/home/ci
USER ci
WORKDIR /work
ENTRYPOINT ["/usr/bin/tini", "--"]
