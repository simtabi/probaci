#!/usr/bin/env bash
# Install a released local-ci on macOS or Linux, from the GitHub release only:
#
#   bash install.sh            # the latest release
#   bash install.sh v0.1.0     # this one
#
# The download is checked against the release's checksums.txt; without a match nothing
# is installed. It goes to ~/.local/bin, or to the folder in LOCAL_CI_INSTALL_DIR, and
# never asks for root. While the repository is private it needs the GitHub CLI (gh),
# signed in. LOCAL_CI_NO_COMPLETIONS=1 leaves out the shell completions.
set -euo pipefail

repo=simtabi/local-ci
name=local-ci
into=${LOCAL_CI_INSTALL_DIR:-$HOME/.local/bin}

fail() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }
say() { printf '%s\n' "$*" >&2; }

case "$(uname -s)" in
  Darwin) os=macos ;;
  Linux) os=linux ;;
  *) fail "no download for $(uname -s) here; on Windows use install.ps1" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  armv7l) arch=armv7 ;;
  armv6l) arch=armv6 ;;
  i386 | i686) arch=386 ;;
  *) fail "no download for $(uname -m)" ;;
esac
if [ "$os" = macos ] && [ "$arch" != amd64 ] && [ "$arch" != arm64 ]; then fail "no download for macOS on $arch"; fi

gh_ready() { command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; }

tag=${1:-}
if [ -z "$tag" ]; then
  # The page redirects to the newest release, so this needs no API and no JSON.
  tag=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest" 2>/dev/null | sed -n 's|.*/tag/||p') || true
  if [ -z "$tag" ] && gh_ready; then tag=$(gh release view --repo "$repo" --json tagName --jq .tagName 2>/dev/null) || true; fi
  [ -n "$tag" ] || fail "no release found; if the repository is private, sign in with: gh auth login"
fi
case "$tag" in v*) ;; *) tag=v$tag ;; esac
case "$tag" in *[!A-Za-z0-9.-]*) fail "$tag is not a version" ;; esac

asset=${name}_${os}_${arch}
work=$(mktemp -d "${TMPDIR:-/tmp}/local-ci-install.XXXXXX")
trap 'rm -rf "$work"' EXIT

get() { curl -fsSL --retry 2 -o "$work/$1" "https://github.com/$repo/releases/download/$tag/$1" 2>/dev/null; }
say "downloading $asset $tag"
if ! { get checksums.txt && get "$asset"; }; then
  gh_ready || fail "could not download $tag; if the repository is private, sign in with: gh auth login"
  gh release download "$tag" --repo "$repo" --pattern "$asset" --pattern checksums.txt --dir "$work" --clobber || fail "$tag has no $asset"
fi

want=$(awk -v f="$asset" '$2 == f || $2 == "*" f {print $1; exit}' "$work/checksums.txt")
[ -n "$want" ] || fail "checksums.txt does not name $asset; nothing was installed"
if command -v sha256sum >/dev/null 2>&1; then got=$(sha256sum "$work/$asset"); else got=$(shasum -a 256 "$work/$asset"); fi
got=${got%% *}
[ "$got" = "$want" ] || fail "$asset has the checksum $got, not $want; nothing was installed"

chmod 0755 "$work/$asset"
"$work/$asset" install --dir "$into" >&2 || fail "could not install to $into"

if [ "${LOCAL_CI_NO_COMPLETIONS:-}" = "" ]; then
  data=${XDG_DATA_HOME:-$HOME/.local/share}
  put() { mkdir -p "$(dirname "$2")" && "$into/$name" completion "$1" >"$2" && say "wrote $2"; }
  case "${SHELL:-}" in
    */bash) put bash "$data/bash-completion/completions/$name" || true ;;
    */fish) put fish "${XDG_CONFIG_HOME:-$HOME/.config}/fish/completions/$name.fish" || true ;;
    */zsh) put zsh "$data/zsh/site-functions/_$name" && say "zsh reads it when $data/zsh/site-functions is in fpath" || true ;;
  esac
fi
"$into/$name" version
