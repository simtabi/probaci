#!/usr/bin/env bash
# Proves container mode against a real runtime. Run it with `make container-check`,
# which builds local-ci and the tools image first.
#
# It runs two small projects in a temporary folder. The first checks from inside the
# containers what a job must not be able to do. The second tries a paid API, which must
# be refused and fail the run; the call never leaves this machine.
set -euo pipefail
[ $# -eq 2 ] || { echo "usage: container-check.sh <local-ci binary> <docker|podman>" >&2; exit 2; }
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
runtime=$2

# Under the home folder: Docker Desktop, OrbStack and Podman machines share that one.
mkdir -p "$HOME/.cache"
tmp=$(mktemp -d "$HOME/.cache/local-ci-container-check.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

# The projects are plain folders, not git repositories: nothing here needs a commit, and
# one would go through the hooks of whoever runs this. The pre-commit tier runs without git.
project() { # name: reads .local-ci.yml from stdin
  mkdir -p "$tmp/$1"
  cat > "$tmp/$1/.local-ci.yml"
  printf 'original\n' > "$tmp/$1/kept.txt"
}

expect() { # wanted exit code, project, what it proves
  local code=0
  "$bin" run --tier pre-commit "$tmp/$2" || code=$?
  if [ "$code" != "$1" ]; then
    echo "container-check: FAILED: $3 (exit $code, wanted $1)" >&2
    "$bin" failures "$tmp/$2" >&2 || true
    exit 1
  fi
  echo "container-check: ok: $3"
}

project sandbox <<YAML
version: 1
tiers: {pre-commit: {budget: 5m}}
runner: {isolation: container, runtime: $runtime, parallel: 1}
images: {tools: "localhost/local-ci:tools"}
jobs:
  - {name: not-root, kind: lint, tiers: [pre-commit], image: tools, run: 'test "\$(id -u)" != 0'}
  - {name: no-capabilities, kind: lint, tiers: [pre-commit], image: tools, run: 'grep -Eq "^CapEff:[[:space:]]*0+\$" /proc/self/status'}
  - {name: read-only-root, kind: lint, tiers: [pre-commit], image: tools, run: 'grep -Eq "^[^ ]+ / [^ ]+ ro(,| )" /proc/mounts && touch /tmp/fine'}
  - {name: no-network, kind: lint, tiers: [pre-commit], image: tools, run: '! curl -sS -m 10 -o /dev/null https://proxy.golang.org/'}
  - {name: registry-only, kind: lint, tiers: [pre-commit], image: tools, network: registry, run: 'curl -sS -m 30 -o /dev/null https://proxy.golang.org/ && ! curl -sS -m 10 -o /dev/null https://example.com/'}
  - {name: writes-output, kind: lint, tiers: [pre-commit], image: tools, run: 'echo out > "\$LOCAL_CI_OUT/file.txt"'}
  - {name: overwrites, kind: lint, tiers: [pre-commit], image: tools, run: 'echo changed > kept.txt'}
  - {name: sees-the-original, kind: lint, tiers: [pre-commit], image: tools, run: 'grep -qx original kept.txt'}
YAML
expect 0 sandbox "jobs are not root, hold no capabilities, cannot write to the image, reach only what they may, and do not see each other's changes"

project paid <<YAML
version: 1
tiers: {pre-commit: {budget: 5m}}
runner: {isolation: container, runtime: $runtime}
images: {tools: "localhost/local-ci:tools"}
jobs:
  - {name: call, kind: lint, tiers: [pre-commit], image: tools, network: registry, run: 'curl -sS -m 10 -o /dev/null https://api.openai.com/v1/models || true'}
YAML
expect 5 paid "a call to a paid API is refused and fails the run"
echo "container-check: container mode works with $runtime"
