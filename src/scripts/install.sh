#!/usr/bin/env bash
# Install probaci on macOS, Linux or FreeBSD, from GitHub only:
#
#   bash install.sh            # the latest release, or while there is none, the source
#   bash install.sh v0.1.0     # this release
#   bash install.sh --source   # built here from the main branch
#
# A download is checked against the release's checksums.txt; without a match nothing is
# installed. To build, it uses the Go that is there, or fetches one from go.dev into a
# temporary folder, checks it against the checksum go.dev names, and removes it again.
# probaci goes to ~/.local/bin, or to the folder in PROBACI_INSTALL_DIR. The script never
# asks for root and changes no other program. PROBACI_NO_COMPLETIONS=1 leaves out the
# shell completions.
set -euo pipefail

# All of it is in one function, so a script that arrives cut off does nothing.
main() {
  repo=simtabi/probaci
  name=probaci
  into=${PROBACI_INSTALL_DIR:-$HOME/.local/bin}

  fail() {
    printf 'install.sh: %s\n' "$*" >&2
    exit 1
  }
  say() { printf '%s\n' "$*" >&2; }

  case "$(uname -s)" in
    Darwin) os=macos ;;
    Linux) os=linux ;;
    FreeBSD) os=freebsd ;;
    *) fail "this script does not know $(uname -s); on Windows use install.ps1" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    armv7l) arch=armv7 ;;
    armv6l) arch=armv6 ;;
    i386 | i686) arch=386 ;;
    riscv64 | ppc64le | s390x) arch=$(uname -m) ;;
    *) fail "this script does not know $(uname -m)" ;;
  esac
  if [ "$os" = macos ] && [ "$arch" != amd64 ] && [ "$arch" != arm64 ]; then fail "no download for macOS on $arch"; fi

  gh_ready() { command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; }

  source=''
  tag=${1:-}
  if [ "$tag" = --source ]; then
    source=1
  elif [ -z "$tag" ]; then
    # The page redirects to the newest release, so this needs no API and no JSON.
    tag=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest" 2>/dev/null | sed -n 's|.*/tag/||p') || true
    if [ -z "$tag" ] && gh_ready; then tag=$(gh release view --repo "$repo" --json tagName --jq .tagName 2>/dev/null) || true; fi
    if [ -z "$tag" ]; then
      say "there is no release yet, so probaci is built here from its source"
      source=1
    fi
  fi
  work=$(mktemp -d "${TMPDIR:-/tmp}/probaci-install.XXXXXX")
  trap 'rm -rf "$work"' EXIT
  sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1"; else sha256 -r "$1"; fi | cut -d ' ' -f 1; }

  if [ "$source" ]; then
    mkdir "$work/src"
    say "downloading the source"
    curl -fsSL --retry 2 -o "$work/src.tar.gz" "https://codeload.github.com/$repo/tar.gz/refs/heads/main" 2>/dev/null || {
      gh_ready || fail "could not download the source; without access to github.com, or if the repository is private, sign in with: gh auth login"
      gh api "repos/$repo/tarball/main" >"$work/src.tar.gz" || fail "could not download the source"
    }
    tar -xzf "$work/src.tar.gz" -C "$work/src" --strip-components 1
    export GOFLAGS=-modcacherw # so that the folder can be removed again
    go=$(command -v go) || go=
    if [ -z "$go" ]; then
      goos=$os goarch=$arch
      case "$goos" in macos) goos=darwin ;; esac
      case "$goarch" in armv*) goarch=armv6l ;; esac
      # One field a line: a file's name comes before its checksum. It is all read, as curl
      # reports a reader that stops early.
      pick=$(curl -fsSL --retry 2 'https://go.dev/dl/?mode=json' | tr ',{}' '\n' | awk -F '"' -v end=".$goos-$goarch.tar.gz" '
      $2 == "filename" { file = substr($4, length($4) - length(end) + 1) == end ? $4 : "" }
      $2 == "sha256" && file != "" && !found { print file, $4; found = 1 }') || pick=
      archive=${pick% *}
      want=${pick#* }
      case "$archive" in go[0-9]*.tar.gz) ;; *) fail "go.dev has no Go for $goos on $goarch; install Go, then run this again" ;; esac
      say "downloading $archive, for this build only"
      curl -fsSL --retry 2 -o "$work/go.tar.gz" "https://go.dev/dl/$archive" || fail "could not download $archive"
      got=$(sum "$work/go.tar.gz")
      [ "$got" = "$want" ] || fail "$archive has the checksum $got, not $want; nothing was installed"
      tar -xzf "$work/go.tar.gz" -C "$work"
      go=$work/go/bin/go
      export GOPATH="$work/gopath" GOCACHE="$work/cache"
    fi
    say "building with $("$go" env GOVERSION)"
    (cd "$work/src/src" && CGO_ENABLED=0 GOTOOLCHAIN=auto "$go" build -trimpath -ldflags "-s -w -X github.com/$repo/src/internal/version.Version=0.0.0-source" -o "$work/$name" ./cmd/$name) >&2 || fail "the build did not work; nothing was installed"
    asset=$name
  else
    case "$tag" in v*) ;; *) tag=v$tag ;; esac
    case "$tag" in *[!A-Za-z0-9.-]*) fail "$tag is not a version" ;; esac

    asset=${name}_${os}_${arch}
    get() { curl -fsSL --retry 2 -o "$work/$1" "https://github.com/$repo/releases/download/$tag/$1" 2>/dev/null; }
    say "downloading $asset $tag"
    if ! { get checksums.txt && get "$asset"; }; then
      gh_ready || fail "could not download $tag; if the repository is private, sign in with: gh auth login"
      gh release download "$tag" --repo "$repo" --pattern "$asset" --pattern checksums.txt --dir "$work" --clobber || fail "$tag has no $asset"
    fi

    want=$(awk -v f="$asset" '$2 == f || $2 == "*" f {print $1; exit}' "$work/checksums.txt")
    [ -n "$want" ] || fail "checksums.txt does not name $asset; nothing was installed"
    got=$(sum "$work/$asset")
    [ "$got" = "$want" ] || fail "$asset has the checksum $got, not $want; nothing was installed"
  fi

  chmod 0755 "$work/$asset"
  "$work/$asset" install --dir "$into" >&2 || fail "could not install to $into"

  if [ "${PROBACI_NO_COMPLETIONS:-}" = "" ]; then
    data=${XDG_DATA_HOME:-$HOME/.local/share}
    put() { mkdir -p "$(dirname "$2")" && "$into/$name" completion "$1" >"$2" && say "wrote $2"; }
    case "${SHELL:-}" in
      */bash) put bash "$data/bash-completion/completions/$name" || true ;;
      */fish) put fish "${XDG_CONFIG_HOME:-$HOME/.config}/fish/completions/$name.fish" || true ;;
      */zsh) put zsh "$data/zsh/site-functions/_$name" && say "zsh reads it when $data/zsh/site-functions is in fpath" || true ;;
    esac
  fi
  "$into/$name" version
  say "next: cd to a project and run: $name setup"
}

main "$@"
