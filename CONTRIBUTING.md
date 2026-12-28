# Contributing

Where this file is silent, the [Simtabi contributing guide](https://github.com/simtabi/.github/blob/HEAD/CONTRIBUTING.md) applies.

probaci decides whether other people's work passed, so its own rules are strict.

## Workflow

1. Branch from current `main` as `<type>/<slug>` (`feat`, `fix`, `chore`, `ci`, `docs`).
2. Run the gate the same way CI does: `make self` (probaci runs its own pre-push tier) and `make lint`.
3. Add an `[Unreleased]` entry to `CHANGELOG.md`.
4. Open a pull request into `main`. Nothing reaches `main` any other way.

| Command | Does |
|---|---|
| `make build` | builds probaci for this computer, into `build/<os>/` |
| `make test`, `make vet`, `make fmt`, `make fmt-check` | the parts of `make ci`; `fmt` changes files, `fmt-check` only looks |
| `make lint`, `make gosec` | golangci-lint, and the security rules on probaci's own code |
| `make guides` | copies `docs/` into the program, after a change there; a test fails until you do |
| `make schemas`, `make notices` | write the JSON Schemas, and the licences of the dependencies, anew |
| `make runners-check` | compares the runners that probaci downloads with GitHub's releases; needs the network |
| `make container-check` | tries on this computer what a job in a container must not be able to do |
| `make snapshot` | builds every file of a release, without publishing |

The Go module is `src/`. Run Go as `go -C src …` or through the Makefile; a bare `go test ./...`
at the repository root finds no packages and passes. `make ci` (format, vet, then the tests under
`-race`, about 11 seconds) is the quick gate; `make lint` and `probaci run --tier full` complete it.
The tiers also run shellcheck on the scripts that fill a VM image. Nothing here reads the one for Windows,
`src/internal/fleet/install-windows.ps1`, so try a change to it in a VM.

## Rules for code

| Rule | Detail |
|---|---|
| No knob weakens a check | Tiers, guardrails, thresholds and spending caps are config-only, and the config is protected. A flag or environment variable that relaxes any of them is a bug. |
| A guard must be seen failing | Every new guardrail, detector or parser lands with a test that failed before the change. |
| Assert what you inspected | Tests that sweep fixtures assert how many they read, so a broken glob cannot pass. |
| No invented tool flags | Commands probaci generates for external tools use documented flags; cite the doc in a comment or in docs/ when it is not obvious. |
| Test credentials are generated | Never a literal password, key or token in a test; generate it at run time. |
| Pin images by digest, actions by SHA | Third-party actions are pinned to the commit of their latest release with a `# vX.Y.Z` comment; first-party ones float on the major tag. |

## Adding a detector

See [docs/detectors.md](docs/detectors.md): one file implementing `detect.Detector`, one line in
`registry.go`, a fixture under `src/testdata/fixtures/`, and a row in `TestDetectors`.
