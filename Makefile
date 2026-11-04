# local-ci - dev front door. Run from the repository root:  make <target>
#
# The Go module is src/ (go.mod lives there), so every go command runs as
# `go -C src`. Build output belongs to the repository and lands in build/.
MODULE  := src
BIN     := build/local-ci
PKG     := ./cmd/local-ci

export GOPRIVATE ?= github.com/simtabi/*
export GONOSUMDB ?= github.com/simtabi/*

VERSION := $(shell git describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/simtabi/local-ci/src/internal/version.Version=$(VERSION)

.PHONY: build test vet fmt fmt-check lint schemas ci self image snapshot

build:
	@mkdir -p build
	go -C $(MODULE) build -trimpath -ldflags "$(LDFLAGS)" -o ../$(BIN) $(PKG)

test:
	go -C $(MODULE) test -count=1 ./...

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

ci: fmt-check vet test

# local-ci runs its own CI with itself.
self: build
	./$(BIN) run --tier pre-push

image:
	docker buildx bake -f image/docker-bake.hcl

# A local release dry run: every archive, nothing published. Output: build/dist/.
snapshot:
	goreleaser release --snapshot --clean --config $(MODULE)/.goreleaser.yaml
