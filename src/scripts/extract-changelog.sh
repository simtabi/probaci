#!/bin/sh
# Print the CHANGELOG.md section for one version (vX.Y.Z or X.Y.Z), for release notes.
set -eu
v=${1#v}
awk -v v="$v" '
  $0 ~ "^## \\[" v "\\]" { on = 1; next }
  on && /^## \[/ { exit }
  on { print }
' "$(dirname "$0")/../../CHANGELOG.md"
