# probaci - dev front door. Run from the repository root:  make <target>
#
# The Go module is src/ (go.mod lives there), so every go command runs as
# `go -C src`. Build output lands in build/, one folder per OS and nothing
# else: the host build is build/<os>/probaci (macos, not darwin), and
# `make check-build` fails on anything else (src/internal/tools/buildlayout).
MODULE  := src
HOST_GOOS := $(shell go env GOOS)
HOST_OS := $(if $(filter darwin,$(HOST_GOOS)),macos,$(HOST_GOOS))
EXE     := $(if $(filter windows,$(HOST_GOOS)),.exe,)
BIN     := build/$(HOST_OS)/probaci$(EXE)
PKG     := ./cmd/probaci
CHECK_BUILD := go -C $(MODULE) run ./internal/tools/checkbuild -dir ../build

export GOPRIVATE ?= github.com/simtabi/*
export GONOSUMDB ?= github.com/simtabi/*

VERSION := $(shell git describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/simtabi/probaci/src/internal/version.Version=$(VERSION)

.PHONY: build test vet fmt fmt-check lint schemas guides ci self image tools-image socket-image gosec cross snapshot check-build notices container-check runners-check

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

# Compare the runner that probaci downloads with GitHub's releases. Needs the network.
runners-check:
	cd $(MODULE) && go run ./cmd/probaci runners pins --check

# Security rules on probaci's own code (also in CI). Left out everywhere: unchecked errors,
# which errcheck has, and running commands and using files at paths a person gives, which
# is what the program is for. Left out of one file each, after reading what was found:
#   images.go    the "credentials" are names of variables
#   render.go    marks probaci's own embedded icons as HTML
#   security.go  the cookie cannot be Secure, because the server has no TLS
#   pages.go     sends a run's record as a JSON download, which no browser renders
#   aiproxy.go   forwards to the provider whose address the configuration names
#   G122         walks the run's own copy and caches, after the jobs in them ended
GOSEC := github.com/securego/gosec/v2/cmd/gosec@v2.31.0
gosec:
	cd $(MODULE) && go run $(GOSEC) -quiet -exclude=G104,G204,G301,G302,G304,G306,G703 \
	  --exclude-rules='internal/config/images\.go:G101;internal/web/render\.go:G203;internal/web/security\.go:G124;internal/web/pages\.go:G705;internal/aiproxy/aiproxy\.go:G704;internal/(cli/prune|runner/[a-z_]+|testutil/testutil)\.go:G122' ./...

# `probaci docs` prints docs/ from copies in the program; a test compares them.
guides:
	rm -rf src/internal/guides/text
	mkdir -p src/internal/guides/text/tools
	cp docs/*.md src/internal/guides/text/
	cp docs/tools/*.md src/internal/guides/text/tools/

# The published schemas in docs/schema are copies of the embedded ones; a test
# fails when they drift, and this target refreshes them.
schemas:
	cp $(MODULE)/internal/config/schema/probaci.schema.json docs/schema/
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

# probaci runs its own CI with itself.
self: build
	./$(BIN) run --tier pre-push

image:
	docker buildx bake -f image/docker-bake.hcl

# The tools image probaci's container jobs, `probaci init`'s Dockerfile and
# bin/probaci-sandbox use: built on this machine for its own platform and
# loaded into the local image store, never pulled (config.ToolsImage).
# CONTAINER=podman builds it with Podman.
CONTAINER ?= docker
tools-image:
	$(CONTAINER) build --target tools --build-arg VERSION=$(VERSION) -t localhost/probaci:tools -f image/Dockerfile .

# The same with the docker command inside, for a container that is given the host's
# runtime socket (docs/sandbox.md).
socket-image:
	$(CONTAINER) build --target socket --build-arg VERSION=$(VERSION) -t localhost/probaci:socket -f image/Dockerfile .

# GoReleaser snapshots, nothing published. GoReleaser writes into its scratch
# dist, .cache/goreleaser; flatdist copies only what ships out of it and
# removes the rest:
#   cross    -> build/<os>/probaci_<os>_<arch>[.exe] (plus the macOS universal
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
