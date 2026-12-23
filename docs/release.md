# Release

Tag-driven. Pushing a `vX.Y.Z` tag builds local-ci's binaries and publishes them as GitHub release assets, and nowhere else: no Homebrew, Scoop, Winget, image or `go install` path. The Homebrew cask and the multi-arch image push this repository used to configure are frozen; neither was ever published.

## Two tags per release

| Tag | Read by | Why |
|---|---|---|
| `vX.Y.Z` | GoReleaser, `git describe`, people | the release |
| `src/vX.Y.Z` | the Go module proxy | Go resolves a module in `src/` only through a tag with that prefix |

The shared release workflow creates the alias on the same commit, and leaves an alias already on GitHub alone. Tags are final: never moved, deleted or reused; a bad version is retracted and the next one fixes it.

## Cut a release

1. Move `[Unreleased]` in `CHANGELOG.md` into a dated `## [X.Y.Z]` section.
2. Tag and push, for final code only (a pushed tag publishes, and tags are final):

   ```bash
   git -C ~/src/local-ci tag -a vX.Y.Z -m vX.Y.Z && git -C ~/src/local-ci push origin vX.Y.Z
   ```

3. To build the release for a tag already on GitHub (a first release of an older tag, or a re-run), request it:

   ```bash
   gh workflow run release.yml --repo simtabi/local-ci -f tag=vX.Y.Z
   ```

`.github/workflows/release.yml` calls simtabi/.github's shared `go-release.yml` under the `release` environment. It checks the tag, takes the `## [X.Y.Z]` CHANGELOG section as the notes (a final version without one is refused), pushes `src/vX.Y.Z`, and runs GoReleaser with `src/.goreleaser.yaml`: darwin, linux and windows binaries for amd64 and arm64, linux for 386, armv6 and armv7, windows for 386, and a macOS universal binary, bare and archived, a `.deb`, `.rpm` and `.apk` for each Linux target, an SBOM (SPDX JSON) for each archive, the source as `local-ci_source.tar.gz`, and `checksums.txt`, then a build-provenance attestation (public repositories only). It publishes for real.

`src/release_workflow_test.go` fails if `release.yml` gains another trigger or stops calling the shared workflow, and if `src/.goreleaser.yaml` gains a block that publishes anywhere else. `make snapshot` builds every binary and archive locally without publishing: GoReleaser writes into the ignored `.cache/goreleaser/`, and `src/internal/tools/flatdist` copies the binaries into `build/<os>/` and the archives into `build/archives/`, each with a `checksums.txt` (`make cross` stops at the binaries). It leaves the SBOMs out; with syft installed, `goreleaser release --snapshot --clean --config src/.goreleaser.yaml --skip=publish` makes them too. `make check-build` fails if `build/` holds anything else.

The binary and every archive carry the licences of what they contain, in `src/internal/notices/THIRD_PARTY_NOTICES.txt`. After a dependency changes, run `make notices`; a test fails until you do.

---

[← Docs index](../README.md#documentation)
