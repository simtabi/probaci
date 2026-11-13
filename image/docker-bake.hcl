# docker buildx bake -f image/docker-bake.hcl            # build all variants (multi-arch; make tools-image builds the local tools image)
# docker buildx bake -f image/docker-bake.hcl --push     # publish (frozen: releases publish no image)
variable "REGISTRY" { default = "ghcr.io/simtabi/local-ci" }
variable "VERSION"  { default = "dev" }

group "default" { targets = ["tools", "go", "node", "python", "php"] }

target "_common" {
  context    = "."
  dockerfile = "image/Dockerfile"
  platforms  = ["linux/amd64", "linux/arm64"]
  args       = { VERSION = "${VERSION}" }
  attest     = ["type=provenance,mode=max", "type=sbom"]
}

target "tools" {
  inherits = ["_common"]
  target   = "tools"
  tags     = ["${REGISTRY}:tools", "${REGISTRY}:${VERSION}"]
}
target "go" {
  inherits = ["_common"]
  target   = "go"
  tags     = ["${REGISTRY}:go-${VERSION}"]
}
target "node" {
  inherits = ["_common"]
  target   = "node"
  tags     = ["${REGISTRY}:node-${VERSION}"]
}
target "python" {
  inherits = ["_common"]
  target   = "python"
  tags     = ["${REGISTRY}:python-${VERSION}"]
}
target "php" {
  inherits = ["_common"]
  target   = "php"
  tags     = ["${REGISTRY}:php-${VERSION}"]
}
