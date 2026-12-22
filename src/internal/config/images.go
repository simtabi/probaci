package config

// DefaultImages maps a detector's image key to a build image pinned by the digest of
// its multi-arch index, so arm64 and amd64 hosts resolve the same tag to their own
// architecture. Resolved from the registries on 2026-11-04 (docs/images.md has the
// command). Debian slim (glibc) is the default; see docs/images.md for when Alpine
// (musl) is safe. node, python and php follow image/Dockerfile's stages, which
// Dependabot updates (node:26, python:3.15, php:8.5 from Dependabot #3, 2026-11-17);
// TestToolsImageStagesMatchTheJobDefaults keeps the two in step.
var DefaultImages = map[string]string{
	"base":      "debian:trixie-slim@sha256:f6b08b09a05725f9431502d3b5714f5c4576e82c1a84fa1debe0c24a7e0c3ec4",
	"golang":    "golang:1.27-trixie@sha256:c65ecfe613b539ac74c62a4c3b2c27e8f8a6076384c8f27e8a3c0f3be17cc385",
	"node":      "node:26-trixie-slim@sha256:e6bedef217677b276c591795e169840edd9096dbf13f29df8ef8d1856b8820bc",
	"bun":       "oven/bun:1-slim@sha256:1846adf22496bd711036aae8be147e57bdebbaea2e5264e3e0b5af1db187d9a4",
	"python":    "python:3.15-slim-trixie@sha256:65a65fc7b30b06cb6df4930fd4650697cb23f4c2698ab81fc87e4b031bc36928",
	"php":       "php:8.5-cli-trixie@sha256:50956f094e90a716d43bea28087d447555ad80510e386ab8c9c10d8c70d781a9",
	"composer":  "composer:2@sha256:5190d9b445add2fa26090108273cb1ef1e1af98175201c737b85b3c4f90fbf7c",
	"rust":      "rust:1-slim-trixie@sha256:ea0999ff67355d958b8799b6751c879a6d770076d26047dca66f6e51e77930d3",
	"temurin":   "eclipse-temurin:21-jdk@sha256:ebfbb18d11ff163ee83b21258acf12248af48d22a0fdfdc68fa1a1516c05976a",
	"dotnet":    "mcr.microsoft.com/dotnet/sdk:10.0@sha256:de4fe90a98845d75910b9769662465c84de1a934665c431279d1382b2bddc02b",
	"ruby":      "ruby:3.4-slim-trixie@sha256:9833b550489549d20cd1b40746d1d1227db309d2667c70695e239c6a99a87d3f",
	"swift":     "swift:6.2@sha256:e508ef1e4be68087f720de622b91cbf1e32799a7aa96134b35e6f1a1d656db7a",
	"dart":      "dart:stable@sha256:517cbeb4612c4dff11c983edea521d5aef3f47a674c23684fad5e89803ca5b1c",
	"flutter":   "", // no official multi-arch Flutter image; set one in .local-ci.yml or run in a VM
	"elixir":    "elixir:1.18-slim@sha256:b6122e824a81fc7d87fa279a10e901ccbeaa0081c93936b11d8fc0b8ae7c2b73",
	"terraform": "hashicorp/terraform:1.13@sha256:6bbb82d575aa7bd4f0a2c6e3a0838ab9590426c08a71d7a2783643f01004d356",
	// Semgrep publishes one image per release; resolved 2026-12-22.
	"semgrep": "semgrep/semgrep:1.190.0@sha256:7addb2e70ff1a67e571b3b5ace219c6148b3cb0ba533008a6e1cf5d6ef164402",
	"alpine":  "alpine:3.22@sha256:2e0b81d60597f449baa56dc25d355367869d2dca4cd57e866f1e2b52af3eb55f",
	// tools is local-ci's own image (image/Dockerfile): linters and scanners on Debian slim.
	"tools": ToolsImage,
}

// ToolsImage is local-ci's own tools image, built on this machine from a
// local-ci checkout (ToolsImageBuild) and never pulled: binaries ship on the
// GitHub release only, so no registry carries it (owner, 2026-11-13). The
// localhost/ name has no registry behind it, and the container runner passes
// --pull never for it and checks it exists before a job starts.
const ToolsImage = "localhost/local-ci:tools"

// ToolsImageBuild is the command that builds ToolsImage, run in a local-ci
// checkout: `make tools-image` (image/Dockerfile's tools stage, this host's
// platform, loaded into the local image store).
const ToolsImageBuild = "git clone https://github.com/simtabi/local-ci ~/src/local-ci && make -C ~/src/local-ci tools-image"

// LegacyToolsImage was the tools image's default until 2026-11-13. It was
// never published, and configs that `local-ci init` wrote before then still
// name it, so Config.Image reads it as ToolsImage: nothing pulls it.
//
// Deprecated: kept only so those configs keep working; use ToolsImage. It can
// go once no supported config names it (not before local-ci v1.0.0).
const LegacyToolsImage = "ghcr.io/simtabi/local-ci:tools"

// RuntimeImages are the recommended final stages for a project's own Dockerfile.
var RuntimeImages = map[string]string{
	"static": "gcr.io/distroless/static-debian13:nonroot@sha256:25ac8f0c3b2334a9eb05452266bd4697864a8c8ef0ef71e5e6480d7f92868329",
	"base":   "gcr.io/distroless/base-debian13:nonroot@sha256:9039a88709bcc2bacf5a2faac331d65dd6840f763f225ad9594cc0c67bcd0fba",
}

// ServiceImages back integration tests. $LOCAL_CI_SERVICE_PASSWORD is generated per run
// and handed to the job, so no password is ever written down.
// Service tags are not digest-pinned by default; `local-ci doctor` lists every unpinned image.
var ServiceImages = map[string]Service{
	"postgres":      {Image: "postgres:17-trixie", Env: map[string]string{"POSTGRES_PASSWORD": "$LOCAL_CI_SERVICE_PASSWORD", "POSTGRES_DB": "app"}, Port: 5432, Tmpfs: "/var/lib/postgresql/data"},
	"mysql":         {Image: "mysql:8.4", Env: map[string]string{"MYSQL_ROOT_PASSWORD": "$LOCAL_CI_SERVICE_PASSWORD", "MYSQL_DATABASE": "app"}, Port: 3306, Tmpfs: "/var/lib/mysql"},
	"redis":         {Image: "redis:8-alpine", Port: 6379},
	"mongo":         {Image: "mongo:8", Port: 27017, Tmpfs: "/data/db"},
	"rabbitmq":      {Image: "rabbitmq:4-alpine", Port: 5672},
	"elasticsearch": {Image: "elasticsearch:9.1.0", Env: map[string]string{"discovery.type": "single-node", "xpack.security.enabled": "false"}, Port: 9200},
}
