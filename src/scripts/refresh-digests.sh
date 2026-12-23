#!/usr/bin/env bash
# Moves every pinned image to the digest its tag has now, in the job defaults
# (src/internal/config/images.go) and the tools image (image/Dockerfile) together.
#
#   refresh-digests.sh           change both files
#   refresh-digests.sh --check   change nothing; exit 1 when a digest is old
#
# It asks the registries through `docker buildx imagetools`, which pulls nothing. If
# one image cannot be read it exits 2 and changes neither file.
set -euo pipefail
check=
case "${1:-}" in
  "") ;;
  --check) check=1 ;;
  *) echo "usage: refresh-digests.sh [--check]" >&2; exit 2 ;;
esac
cd "$(dirname "$0")/../.."
files=(src/internal/config/images.go image/Dockerfile)

pins=$(grep -ohE '[a-z0-9][a-z0-9./-]*:[A-Za-z0-9._-]+@sha256:[0-9a-f]{64}' "${files[@]}" | sort -u)
[ "$(wc -l <<<"$pins")" -ge 15 ] || { echo "found too few pinned images in ${files[*]}" >&2; exit 2; }

edits=()
last='' now=''
while IFS= read -r pin; do
  image=${pin%@*} was=${pin#*@}
  if [ "$image" != "$last" ]; then
    now=$(docker buildx imagetools inspect "$image" --format '{{json .Manifest.Digest}}' </dev/null | tr -d '"') || now=
    [[ $now =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "$image: no digest from its registry; nothing was changed" >&2; exit 2; }
    last=$image
  fi
  if [ "$now" != "$was" ]; then
    echo "$image  $was -> $now"
    edits+=(-e "s|$pin|$image@$now|g")
  fi
done <<<"$pins"

if [ ${#edits[@]} -eq 0 ]; then
  echo "every digest is current"
  exit 0
fi
[ -z "$check" ] || exit 1
for f in "${files[@]}"; do
  new=$(sed "${edits[@]}" "$f" && echo .) # the dot keeps the last newline
  printf '%s' "${new%.}" >"$f"
done
echo "now run: go -C src test ./internal/config, and make tools-image"
