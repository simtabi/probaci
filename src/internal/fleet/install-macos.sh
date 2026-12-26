#!/bin/bash
# Run in a macOS VM, as its account, by `probaci runners image build` and `probaci runners vm prepare`.
# It can be run again: what is there in the right version stays.
set -euo pipefail
languages="@LANGUAGES@"
account="$(id -un)"
case "$(uname -m)" in
  arm64) arch=arm64 ;;
  *) echo "there is no runner for $(uname -m)" >&2; exit 1 ;;
esac

# Workflows call sudo as on GitHub's own runners. Without this the job waits for a
# password. It holds in the clones, which are deleted after one job. The password is that
# of a VM probaci has just made; in a VM of yours sudo has to work without one already.
allow="$account ALL=(ALL) NOPASSWD:ALL"
write="mkdir -p /etc/sudoers.d && umask 337 && rm -f /etc/sudoers.d/90-probaci && echo '$allow' >/etc/sudoers.d/90-probaci"
if [ -f "$HOME/probaci-password" ]; then
  trap 'rm -f "$HOME/probaci-password"' EXIT
  sudo -k
  { cat "$HOME/probaci-password"; echo; } | sudo -S -p '' /bin/sh -c "$write"
  rm -f "$HOME/probaci-password"
fi
sudo -n true 2>/dev/null || {
  echo "sudo asks for a password in this VM; run this in it once: echo '$allow' | sudo tee /etc/sudoers.d/90-probaci" >&2
  exit 1
}
sudo /bin/sh -c "$write"
sudo visudo -c -f /etc/sudoers.d/90-probaci >/dev/null

# An update of macOS would begin in every clone anew. That macOS 27 looks for one cannot be
# turned off: it deletes AutomaticCheckEnabled. It must not fetch or install what it finds.
updates=/Library/Preferences/com.apple.SoftwareUpdate
for what in AutomaticDownload AutomaticallyInstallMacOSUpdates ConfigDataInstall CriticalUpdateInstall; do
  sudo defaults write "$updates" "$what" -bool false
  [ "$(sudo defaults read "$updates" "$what")" = 0 ] || { echo "macOS keeps $what on, so it would update itself in every clone" >&2; exit 1; }
done
sudo systemsetup -setcomputersleep Never >/dev/null 2>&1 || true

# Git, make and the compilers come with Apple's command line tools. Without this file
# softwareupdate does not offer them.
if ! xcode-select -p >/dev/null 2>&1; then
  wanted=/tmp/.com.apple.dt.CommandLineTools.installondemand.in-progress
  touch "$wanted"
  tools="$(softwareupdate --list | sed -n 's/^\* Label: \(Command Line Tools.*\)$/\1/p' | sort -V | tail -1)" || true
  [ -n "$tools" ] || { echo "Apple offers no command line tools for this macOS" >&2; exit 1; }
  echo "installing $tools" >&2
  sudo softwareupdate --install "$tools" >&2
  rm -f "$wanted"
  xcode-select -p >/dev/null || { echo "Apple's command line tools were not installed" >&2; exit 1; }
fi

sudo install -d -m 0755 -o "$account" /opt/probaci /opt/probaci/runners /opt/probaci/languages /opt/probaci/downloads
sudo install -d -m 0755 -o "$account" /usr/local/bin /usr/local/lib /usr/local/lib/node_modules /usr/local/share /usr/local/share/man
contents=/opt/probaci/contents
echo "processor - $arch" >"$contents.new"

# works FOLDER COMMAND VERSION: does it say that version within a minute?
works() {
  local words
  read -ra words <<<"$2"
  (cd "$1" 2>/dev/null && PATH="/usr/local/bin:$PATH" perl -e 'alarm 60; exec @ARGV or exit 127' "${words[@]}") >/opt/probaci/downloads/said 2>&1 || true
  grep -qF -- "$3" /opt/probaci/downloads/said
}

# add KIND ID VERSION WHAT-TO-TAKE HOW-IT-SAYS-ITS-VERSION ADDRESS CHECKSUM
add() {
  local kind=$1 id=${2:?} version=$3 take=$4 says=$5 from=$6 sum=$7 to
  local file="/opt/probaci/downloads/$id" open="/opt/probaci/downloads/open"
  case "$kind" in
    runner) to="/opt/probaci/runners/$id" ;;
    language) to="/opt/probaci/languages/$id" ;;
    tool) to=/usr/local/bin ;;
  esac
  if ! grep -qxF "$kind $id $version" "$contents" 2>/dev/null || ! works "$to" "$says" "$version"; then
    echo "downloading $id $version" >&2
    curl -fsSL --retry 5 --retry-all-errors --connect-timeout 30 -o "$file" "$from"
    echo "$sum  $file" | shasum -a 256 -c - >/dev/null || { echo "$id: the file that was downloaded is not the one its makers published" >&2; exit 1; }
    case "$kind" in
      runner) rm -rf "/opt/probaci/runners/${id:?}" ;;
      language) rm -rf "/opt/probaci/languages/${id:?}" ;;
    esac
    install -d -m 0755 "$to"
    case "$kind,$take" in
      language,*)
        tar -xzf "$file" -C "$to" --strip-components=1
        ln -sf "$to"/bin/* /usr/local/bin/
        # What npm installs for everyone has to be on the PATH too, and needs no sudo at GitHub.
        [ "$id" != node ] || echo "prefix=/usr/local" >"$to/lib/node_modules/npm/npmrc"
        ;;
      *,) install -m 0755 "$file" "$to/$id" ;;
      *,.) tar -xzf "$file" -C "$to" ;;
      *) # in some archives it is in a folder
        rm -rf "$open"
        install -d "$open"
        tar -xzf "$file" -C "$open"
        install -m 0755 "$(find "$open" -type f -name "$take" | head -1)" "$to/$id"
        rm -rf "$open"
        ;;
    esac
    : >"$file" # its space is needed before the next one comes
  fi
  works "$to" "$says" "$version" || { echo "$id $version does not start: $(tail -1 /opt/probaci/downloads/said)" >&2; exit 1; }
  echo "$kind $id $version" >>"$contents.new"
}
case "$arch" in
  # @ITEMS@
esac
[ -n "$languages" ] || rm -rf /opt/probaci/languages/*
echo "package git $(git --version | cut -d' ' -f3)" >>"$contents.new"
echo "package python3 $(python3 --version | cut -d' ' -f2)" >>"$contents.new"

# Runners that were not chosen this time.
for there in /opt/probaci/runners/*; do
  id="${there##*/}"
  grep -q "^runner $id " "$contents.new" || rm -rf "/opt/probaci/runners/${id:?}"
done

# The VM holds no registration and nothing of a job.
rm -rf /opt/probaci/downloads /opt/probaci/runners/*/.runner /opt/probaci/runners/*/.credentials \
  /opt/probaci/runners/*/.credentials_rsaparams /opt/probaci/runners/*/_work "$HOME/probaci-jit"
rm -f "$HOME/probaci-prepare.sh"
mv "$contents.new" "$contents"
sed 's/^/probaci has /' "$contents"
