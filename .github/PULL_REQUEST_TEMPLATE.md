## Summary

<!-- What changes and why. -->

## Checks

- [ ] `local-ci run --tier pre-push` passes locally (and `make lint`)
- [ ] New behaviour has tests; a new guard was seen failing before it passed
- [ ] No guardrail, tier or spending limit is reachable from a flag or environment variable
- [ ] `CHANGELOG.md` has an `[Unreleased]` entry
