# Release

Tag-driven, and on hold. A `vX.Y.Z` tag records a version; binaries, the Homebrew cask and the multi-arch image are built from it only when dispatched by hand with a confirmation. Until binary releases are approved, local-ci is built from source.

## Two tags per release

| Tag | Read by | Why |
|---|---|---|
| `vX.Y.Z` | GoReleaser, `git describe`, people | the release |
| `src/vX.Y.Z` | the Go module proxy | Go resolves a module in `src/` only through a tag with that prefix |

The release workflow creates the alias on the same commit and refuses if it already points elsewhere. Tags are final: never moved, deleted or reused; a bad version is retracted and the next one fixes it.

## Cut a release

1. Move `[Unreleased]` in `CHANGELOG.md` into a dated `## [X.Y.Z]` section.
2. `git tag -a vX.Y.Z -m vX.Y.Z && git push origin vX.Y.Z`. This publishes nothing.
3. Only for a version the owner approved:

   ```bash
   gh workflow run release.yml --repo simtabi/local-ci --ref vX.Y.Z -f confirm=release-go
   ```

   `vX.Y.Z` must already be a tag on GitHub. The run builds darwin, linux and windows binaries for amd64 and arm64 plus a macOS universal binary (`src/.goreleaser.yaml`), checksums, a build-provenance attestation, the Homebrew cask in `simtabi/homebrew-tap` (needs `TAP_GITHUB_TOKEN`), and the `tools`, `go`, `node`, `python` and `php` images for linux/amd64 and linux/arm64. It publishes for real.

`src/release_workflow_test.go` fails if `release.yml` gains any automatic trigger or loses the confirmation. `make snapshot` builds every archive locally without publishing.

---

[← Docs index](../README.md#documentation)
