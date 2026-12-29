#!/usr/bin/env bash
# Proves container mode against a real runtime. Run it with `make container-check`,
# which builds probaci and the tools image first.
#
# It runs small projects in a temporary folder. The first checks from inside the
# containers what a job must not be able to do. The second tries a paid API, which must
# be refused and fail the run; the call never leaves this machine. The others start a
# service, install a dependency for jobs without a network, and replay a recorded answer
# of an API to jobs with each kind of network.
set -euo pipefail
[ $# -eq 2 ] || { echo "usage: container-check.sh <probaci binary> <docker|podman>" >&2; exit 2; }
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
runtime=$2

# Under the home folder: Docker Desktop, OrbStack and Podman machines share that one.
mkdir -p "$HOME/.cache"
tmp=$(mktemp -d "$HOME/.cache/probaci-container-check.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

# The projects are plain folders, not git repositories: nothing here needs a commit, and
# one would go through the hooks of whoever runs this. The pre-commit tier runs without git.
project() { # name: reads .probaci.yml from stdin
  mkdir -p "$tmp/$1"
  cat > "$tmp/$1/.probaci.yml"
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
images: {tools: "localhost/probaci:tools"}
jobs:
  - {name: not-root, kind: lint, tiers: [pre-commit], image: tools, run: 'test "\$(id -u)" != 0'}
  - {name: no-capabilities, kind: lint, tiers: [pre-commit], image: tools, run: 'grep -Eq "^CapEff:[[:space:]]*0+\$" /proc/self/status'}
  - {name: read-only-root, kind: lint, tiers: [pre-commit], image: tools, run: 'grep -Eq "^[^ ]+ / [^ ]+ ro(,| )" /proc/mounts && touch /tmp/fine'}
  - {name: no-network, kind: lint, tiers: [pre-commit], image: tools, run: '! curl -sS -m 10 -o /dev/null https://proxy.golang.org/'}
  - {name: registry-only, kind: lint, tiers: [pre-commit], image: tools, network: registry, run: 'curl -sS -m 30 -o /dev/null https://proxy.golang.org/ && ! curl -sS -m 10 -o /dev/null https://example.com/'}
  - {name: writes-output, kind: lint, tiers: [pre-commit], image: tools, run: 'echo out > "\$PROBACI_OUT/file.txt"'}
  - {name: overwrites, kind: lint, tiers: [pre-commit], image: tools, run: 'echo changed > kept.txt'}
  - {name: sees-the-original, kind: lint, tiers: [pre-commit], image: tools, run: 'grep -qx original kept.txt'}
YAML
expect 0 sandbox "jobs are not root, hold no capabilities, cannot write to the image, reach only what they may, and do not see each other's changes"

project paid <<YAML
version: 1
tiers: {pre-commit: {budget: 5m}}
runner: {isolation: container, runtime: $runtime}
images: {tools: "localhost/probaci:tools"}
jobs:
  - {name: call, kind: lint, tiers: [pre-commit], image: tools, network: registry, run: 'curl -sS -m 10 -o /dev/null https://api.openai.com/v1/models || true'}
YAML
expect 5 paid "a call to a paid API is refused and fails the run"

# Valkey is one of the built-in services; the first run pulls its image.
project services <<YAML
version: 1
tiers: {pre-commit: {budget: 10m}}
runner: {isolation: container, runtime: $runtime, parallel: 2}
images: {tools: "localhost/probaci:tools"}
jobs:
  - {name: reaches-its-service, kind: test, tiers: [pre-commit], image: tools, services: [valkey], run: bash ping.sh}
  - {name: only-its-service, kind: test, tiers: [pre-commit], image: tools, services: [valkey], run: '! curl -sS -m 10 -o /dev/null https://proxy.golang.org/'}
  - {name: not-anothers, kind: test, tiers: [pre-commit], image: tools, run: '! VALKEY_HOST=valkey bash ping.sh'}
YAML
cat > "$tmp/services/ping.sh" <<'SH'
exec 3<> "/dev/tcp/$VALKEY_HOST/6379" || exit 1
printf 'PING\r\n' >&3
read -r -t 10 answer <&3
case "$answer" in +PONG*) ;; *) exit 1 ;; esac
SH
expect 0 services "a job reaches its own service and nothing else, and no other job reaches it"

# The install may ask a registry, and the job after it finds what was installed.
project install <<YAML
version: 1
tiers: {pre-commit: {budget: 5m}}
runner: {isolation: container, runtime: $runtime, parallel: 2}
images: {tools: "localhost/probaci:tools"}
jobs:
  - {name: uses-it, kind: test, tiers: [pre-commit], image: tools, install: 'mkdir -p deps && curl -sSf -m 60 -o deps/list https://proxy.golang.org/github.com/spf13/cobra/@v/list', run: 'grep -qx v1.9.1 deps/list && ! curl -sS -m 10 -o /dev/null https://proxy.golang.org/'}
YAML
expect 0 install "an install reaches the registry, and the job uses the result without a network"

# A recording is named after the provider, the method, the path and the body.
key=$(printf 'openai\nGET\n/v1/models\n' | { sha256sum 2>/dev/null || shasum -a 256; } | cut -c 1-24)
project replay <<YAML
version: 1
tiers: {pre-commit: {budget: 10m}}
runner: {isolation: container, runtime: $runtime, parallel: 3}
images: {tools: "localhost/probaci:tools"}
ai: {mode: offline}
jobs:
  - {name: no-network, kind: test, tiers: [pre-commit], image: tools, run: 'curl -sSf -m 20 "\$OPENAI_BASE_URL/models" | grep -q recorded-model'}
  - {name: registry, kind: test, tiers: [pre-commit], image: tools, network: registry, run: 'curl -sSf -m 20 "\$OPENAI_BASE_URL/models" | grep -q recorded-model'}
  - {name: with-a-service, kind: test, tiers: [pre-commit], image: tools, services: [valkey], run: 'curl -sSf -m 20 "\$OPENAI_BASE_URL/models" | grep -q recorded-model'}
YAML
mkdir -p "$tmp/replay/.probaci/recordings/openai"
cat > "$tmp/replay/.probaci/recordings/openai/$key.json" <<'JSON'
{"provider": "openai", "method": "GET", "path": "/v1/models", "status": 200, "content_type": "application/json", "body": "{\"data\": [{\"id\": \"recorded-model\"}]}", "recorded": "2026-12-28T00:00:00Z"}
JSON
expect 0 replay "a recorded answer reaches jobs without a network, with the registry and with a service"

rm "$tmp/replay/.probaci/recordings/openai/$key.json"
expect 5 replay "a call without a recording fails the run"
echo "container-check: container mode works with $runtime"
