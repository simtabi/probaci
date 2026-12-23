# local-ci - dev front door. Run from the repository root:  make <target>
#
# The Go module is src/ (go.mod lives there), so every go command runs as
# `go -C src`. Build output lands in build/, one folder per OS and nothing
# else: the host build is build/<os>/local-ci (macos, not darwin), and
# `make check-build` fails on anything else (src/internal/tools/buildlayout).
MODULE  := src
HOST_GOOS := $(shell go env GOOS)
HOST_OS := $(if $(filter darwin,$(HOST_GOOS)),macos,$(HOST_GOOS))
EXE     := $(if $(filter windows,$(HOST_GOOS)),.exe,)
BIN     := build/$(HOST_OS)/local-ci$(EXE)
PKG     := ./cmd/local-ci
CHECK_BUILD := go -C $(MODULE) run ./internal/tools/checkbuild -dir ../build

export GOPRIVATE ?= github.com/simtabi/*
export GONOSUMDB ?= github.com/simtabi/*

VERSION := $(shell git describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/simtabi/local-ci/src/internal/version.Version=$(VERSION)

.PHONY: build test vet fmt fmt-check lint schemas ci self image tools-image cross snapshot check-build notices container-check

build:
	@mkdir -p $(dir $(BIN))
	go -C $(MODULE) build -trimpath -ldflags "$(LDFLAGS)" -o ../$(BIN) $(PKG)
	@$(CHECK_BUILD) -min 2

# -race: the runner starts installs and jobs in parallel, and a race there
# (the registry proxy, 2026-11-25) passed every plain test run.
test:
	go -C $(MODULE) test -race -count=1 ./...

vet:
	go -C $(MODULE) vet ./...

fmt:
	gofmt -w $(MODULE)

fmt-check:
	@out=$$(gofmt -l $(MODULE)); if [ -n "$$out" ]; then echo "$$out"; exit 1; fi

lint:
	cd $(MODULE) && golangci-lint run

# The published schemas in docs/schema are copies of the embedded ones; a test
# fails when they drift, and this target refreshes them.
schemas:
	cp $(MODULE)/internal/config/schema/local-ci.schema.json docs/schema/
	cp $(MODULE)/internal/report/schema/*.json docs/schema/

# The licences of what the binary links, embedded in it and shipped in the archives.
# A test fails when a dependency changes and this was not run.
notices:
	cd $(MODULE) && go run ./internal/tools/notices

# Proves container mode against a real runtime (CONTAINER=docker or podman): builds
# the tools image, then runs small projects through it and checks what they could do.
container-check: build tools-image
	bash $(MODULE)/scripts/container-check.sh $(BIN) $(CONTAINER)

ci: fmt-check vet test

# local-ci runs its own CI with itself.
self: build
	./$(BIN) run --tier pre-push

image:
	docker buildx bake -f image/docker-bake.hcl

# The tools image local-ci's container jobs, `local-ci init`'s Dockerfile and
# bin/local-ci-sandbox use: built on this machine for its own platform and
# loaded into the local image store, never pulled (config.ToolsImage).
# CONTAINER=podman builds it with Podman.
CONTAINER ?= docker
tools-image:
	$(CONTAINER) build --target tools --build-arg VERSION=$(VERSION) -t localhost/local-ci:tools -f image/Dockerfile .

# GoReleaser snapshots, nothing published. GoReleaser writes into its scratch
# dist, .cache/goreleaser; flatdist copies only what ships out of it and
# removes the rest:
#   cross    -> build/<os>/local-ci_<os>_<arch>[.exe] (plus the macOS universal
#               binary) and build/checksums.txt over them, as <os>/<file>, so
#               verify with: cd build && shasum -a 256 -c checksums.txt
#   snapshot -> the same, plus build/archives/: the .tar.gz/.zip archives and
#               their checksums.txt. The local release dry run.
GORELEASER_SNAPSHOT := goreleaser release --snapshot --clean --config $(MODULE)/.goreleaser.yaml --skip=publish,sign,sbom

cross:
	@command -v goreleaser >/dev/null || { echo "goreleaser v2 is required: https://goreleaser.com/install/"; exit 2; }
	$(GORELEASER_SNAPSHOT)
	go -C $(MODULE) run ./internal/tools/flatdist -root ..
	@$(CHECK_BUILD) -min 12

snapshot:
	@command -v goreleaser >/dev/null || { echo "goreleaser v2 is required: https://goreleaser.com/install/"; exit 2; }
	$(GORELEASER_SNAPSHOT)
	go -C $(MODULE) run ./internal/tools/flatdist -root .. -archives
	@$(CHECK_BUILD) -min 40

check-build:
	@$(CHECK_BUILD)
