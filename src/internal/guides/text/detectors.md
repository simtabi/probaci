# Detector authoring

A detector recognises one ecosystem in one directory and suggests checks for it.

## What is recognised

| Language or kind of file | What `init` adds |
|---|---|
| JavaScript, TypeScript | Biome, ESLint, Prettier, oxlint, xo, standard, stylelint, knip, `tsc`; tests of Vitest, Jest, Bun, Node.js and Playwright; the build |
| PHP | Pint, PHP CS Fixer, PHPStan, Psalm, PHP_CodeSniffer, Deptrac, Rector, composer-dependency-analyser; tests of Pest and PHPUnit; Pest type coverage; Infection |
| Python | Ruff, Black, mypy, Pyright, ty, pyrefly, Bandit; pytest, tox, nox |
| Rust | the format, lint, build and test commands; cargo-nextest, cargo-deny |
| Go, .NET, Swift, Dart and Flutter | the format, lint, build and test commands of each |
| Java, Kotlin | Maven or Gradle, with or without a wrapper; Checkstyle, SpotBugs, Spotless, ktlint, detekt |
| Ruby | RuboCop, Sorbet, Brakeman; RSpec, minitest |
| Elixir | `mix format`, compiler warnings, Dialyzer, tests |
| C and C++ | CMake build, CTest, clang-format, clang-tidy |
| Deno, Gleam, Erlang, Clojure, Crystal, Haskell, Julia, Perl, R, Scala | the format, check and test commands of each |
| Zig | `zig fmt`, tests or the build, with the version `build.zig.zon` asks for |
| OCaml | ocamlformat, `dune build` and tests |
| Lua | luacheck; tests of busted |
| Nim | tests or the build of Nimble |
| Meson | tests or the build, for C and C++ |
| PowerShell | PSScriptAnalyzer; tests of Pester |
| Solidity | `forge fmt`; tests of Foundry |
| Terraform, OpenTofu, Helm, Kubernetes, Dockerfiles | format, validation, tests, and scans for mistakes |
| Protobuf, SQL, OpenAPI, GraphQL, shell | Buf, SQLFluff, Redocly, graphql-js, ShellCheck and shfmt |
| CloudFormation, SAM, Bicep | cfn-lint; `bicep lint` and `bicep format` |
| Nix, Bazel | the grammar of every `.nix` file and `nix flake check` without building; `bazel test //...` |
| Groovy scripts, Jenkinsfiles | the grammar of each file |
| Any project with a `typos.toml`, a markdownlint configuration or a `lychee.toml` | [typos](https://github.com/crate-ci/typos), [markdownlint-cli2](https://github.com/DavidAnson/markdownlint-cli2), and [lychee](https://github.com/lycheeverse/lychee) on links between the project's own files |
| Any project with `.pre-commit-config.yaml` | the hooks of [pre-commit](https://pre-commit.com), on every file |

A check is added only where the project uses the tool. Security scans of secrets, dependencies and licences come on top, and more are [off until you ask](configuration.md#checks-that-are-off-until-you-ask). Every row ran with real tools on a small project, once as it should be and once with a mistake in it, the last ones on 2026-12-28. Flutter, Helm, Brakeman, Dialyzer, Playwright, Bazel, `nix flake check`, and .NET with several projects in one folder or on Microsoft.Testing.Platform follow the documentation of the tools. A real project can still need a change to its jobs.

What some of them do that you would not expect:

- **Pest type coverage** fails only under a minimum. probaci takes the `--min` of the script in `composer.json` that runs it; without one the job only reports.
- **lychee** runs offline, so it finds broken links to files and not to websites. It is fetched for Linux only, so its job needs a container or a Linux host.
- **pre-commit** checks every file as one new commit in a repository of its own, as a run has no git history. Hooks that compare with earlier commits see none. A hook that needs a language which the image lacks, such as Go or Ruby, may have to be left out with `SKIP`, or the job given another image.
- **OCaml** builds its own compiler the first time, which took about six minutes, and keeps it in the cache.
- **Zig, Lua and Meson** come from PyPI and LuaRocks into a folder of the project's copy (`.zig-venv`, `.lua`, `.meson-venv`), because none has an official image. Your checkout is not touched.
- **Solidity** has the libraries that `forge install` puts in [git submodules](limitations.md) when they are checked out (`git submodule update --init --recursive`).
- **C and C++ libraries** that Meson or CMake look for on the system have to be in the image. Name one that has them under `images`.
- **GraphQL** reads every `.graphql`, `.graphqls` and `.gql` file below a `schema.graphql` as one schema, and checks the queries against it. Directives it does not know are allowed, as servers and clients add their own.
- **CloudFormation** is found by what a template says, not by its name. Each folder with templates has its own check.
- **Bicep** is fetched from its GitHub release, pinned by its SHA-256. The lint job has a network only where a module comes from the public registry (`br/public:`).
- **Groovy** checks the grammar only: what a script imports is Jenkins's own or named nowhere. A project with Gradle or Maven is checked by its build.
- **Nix** builds nothing, and a job starts with the inputs that `flake.lock` names.
- **Bazel** is fetched by Bazelisk, pinned by its SHA-256, in the version of `.bazelversion`. What it fetches and builds stays in the cache.
- **.NET** with several projects or solutions in one folder names each of them in every command.
- **PowerShell** runs in Microsoft's .NET image, because its own is not made for arm64.

Not recognised: Haxe, Prolog, D, Fortran and Ada. A job you write yourself works for any language: a command, an image, and `junit:` where the tool writes such a file.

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
