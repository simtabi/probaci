# Detector authoring

A detector recognises one ecosystem in one directory and suggests checks for it.

## The interface

```go
type Detector interface {
    Name() string
    Detect(t detect.Tree, dir string) (*detect.Package, bool)
}

// Optional, for monorepo tooling:
type WorkspaceDetector interface {
    DetectWorkspace(t detect.Tree, dir string) []detect.Workspace
}
```

`Tree` gives read-only access (`Exists`, `Read` capped at 2 MiB, `Glob` one level deep) with slash-separated paths relative to the project root. `Detect` is called for every directory the walk reaches; return `false` quickly when the marker file is absent.

## Steps

1. Add `src/internal/detect/<ecosystem>.go` with a type implementing `Detector`.
2. Append it to `Registry` in `src/internal/detect/registry.go`.
3. Fill `Package`: languages, package managers, lockfiles, version files, frameworks, test frameworks, linters, formatters, services (`servicesIn` scans manifests, compose files and `.env.example`), platforms, LLM SDKs (`aiProviders`) and `Install`. For a member that the checks of a folder above it cover, set `CoveredBy` to that folder and suggest no checks.
4. Suggest `Checks`. Each needs a kind, tiers, a command, a parser and the globs that make it affected:

   ```go
   p.Checks = append(p.Checks, detect.Check{
       Name: "test", Kind: detect.KindTest, Tiers: []string{detect.TierPrePush, detect.TierFull},
       Run: "zig build test", Parser: "generic", Paths: []string{"**/*.zig", "build.zig"},
   })
   ```

   Write machine-readable reports under `$PROBACI_OUT` and set `JUnit`/`SARIF` so failures carry file, line and test names. Use only documented flags of the tool; say in a comment when one is version-dependent. Set `Tool` when the command needs an executable that is not part of the toolchain image, so a missing tool is an environment error instead of a silent pass.
5. Choose an image key and add a digest-pinned default to `config.DefaultImages`.
6. Add a fixture under `src/testdata/fixtures/<ecosystem>/` and a row in `TestDetectors`. The test fails if a fixture has no row, and asserts how many fixtures it inspected.
7. Run `probaci run --tier pre-push` in the repository.

---

[← Docs index](../README.md#documentation)
