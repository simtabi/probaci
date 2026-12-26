#!/usr/bin/env bash
# Fetch the Tabler files the web UI embeds, from the npm registry. Each package is
# checked against the checksum the registry publishes, and fetching a version that
# is already vendored must give the files MANIFEST.sha256 records, or it fails.
# To update: change a version, run this, review the diff, run the web tests.
# Run from anywhere; it only writes src/internal/web/assets/vendor.
set -euo pipefail

core=1.8.5
icons=3.61.0
# Every icon a template or web.go names; the web tests fail on one that is missing.
names="adjustments alert-triangle arrow-left clock device-desktop download file-text folder history home layout-dashboard lock moon player-pause player-play player-stop plus power server stethoscope sun"

dir="$(cd "$(dirname "$0")/.." && pwd)/internal/web/assets/vendor"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/tabler.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT

fetch() { # name version
  local want got
  want="$(curl -fsSL "https://registry.npmjs.org/@tabler/$1/$2" | sed -n 's/.*"integrity":"sha512-\([^"]*\)".*/\1/p')"
  curl -fsSL -o "$tmp/$1.tgz" "https://registry.npmjs.org/@tabler/$1/-/$1-$2.tgz"
  got="$(openssl dgst -sha512 -binary "$tmp/$1.tgz" | openssl base64 -A)"
  if [ -z "$want" ] || [ "$got" != "$want" ]; then
    echo "vendor-tabler: @tabler/$1 $2 does not match the checksum the registry publishes" >&2
    exit 1
  fi
  mkdir "$tmp/$1"
  tar -xzf "$tmp/$1.tgz" -C "$tmp/$1"
}
fetch core "$core"
fetch icons "$icons"

printf '@tabler/core %s\n@tabler/icons %s\n' "$core" "$icons" >"$tmp/versions"
same=no
if cmp -s "$tmp/versions" "$dir/VERSIONS"; then same=yes; fi

mkdir -p "$dir/tabler" "$dir/icons" "$dir/LICENSES"
cp "$tmp/core/package/dist/css/tabler.min.css" "$tmp/core/package/dist/js/tabler.min.js" "$tmp/core/package/dist/js/tabler-theme.min.js" "$dir/tabler/"
rm -f "$dir"/icons/*.svg
for n in $names; do cp "$tmp/icons/package/icons/outline/$n.svg" "$dir/icons/"; done
cp "$tmp/icons/package/LICENSE" "$dir/LICENSES/tabler-icons.txt"
cp "$tmp/versions" "$dir/VERSIONS"
# LICENSES/{tabler,bootstrap,popper}.txt are not in the npm package: tabler.min.js
# and tabler.min.css contain code from all three. They are kept by hand.
(cd "$dir" && find . -type f ! -name MANIFEST.sha256 | sed 's|^\./||' | LC_ALL=C sort | xargs shasum -a 256) >"$tmp/manifest"
# A name may be added or taken away; a file that is in both must not differ.
changed="$(awk 'NR == FNR { was[$2] = $1; next } $2 in was && was[$2] != $1 { print $2 }' "$dir/MANIFEST.sha256" "$tmp/manifest")"
if [ "$same" = yes ] && [ -n "$changed" ]; then
  echo "$changed"
  echo "vendor-tabler: the same versions gave other files (above); do not commit them" >&2
  exit 1
fi
cp "$tmp/manifest" "$dir/MANIFEST.sha256"
echo "vendored @tabler/core $core and @tabler/icons $icons in $dir"
