#!/bin/bash
# Run as root in a VM by `probaci runners image build` and `probaci runners vm prepare`.
# It can be run again: what is there in the right version stays.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
languages="@LANGUAGES@"
account="$(id -un 1000)"
home="$(getent passwd "$account" | cut -d: -f6)"
case "$(uname -m)" in
  aarch64) arch=arm64 ;;
  x86_64) arch=x64 ;;
  *) echo "there is no runner for $(uname -m)" >&2; exit 1 ;;
esac
command -v apt-get >/dev/null || { echo "this needs Ubuntu or Debian" >&2; exit 1; }

# Ubuntu updates itself soon after it starts, and holds apt's locks meanwhile. That would
# get in the way here and in every job, since each job's clone has just started.
# Without their timers these still start, so they are masked.
systemctl mask --now apt-daily.timer apt-daily-upgrade.timer apt-daily.service apt-daily-upgrade.service unattended-upgrades.service

# Finish what an earlier try left half done; apt refuses to work before that.
dpkg --configure -a || true

# On some Macs the resolver a VM is given does not answer. Another is set only then.
if ! getent hosts github.com >/dev/null; then
  install -d -m 0755 /etc/systemd/resolved.conf.d
  printf '[Resolve]\nDNS=1.1.1.1 1.0.0.1\nFallbackDNS=9.9.9.9\n' >/etc/systemd/resolved.conf.d/probaci.conf
  systemctl restart systemd-resolved
  getent hosts github.com >/dev/null || { echo "the VM cannot look up names" >&2; exit 1; }
fi

# One that had begun may still be finishing.
tries=0
until apt-get update; do
  tries=$((tries + 1))
  [ "$tries" -lt 24 ] || { echo "apt cannot read its package lists" >&2; exit 1; }
  sleep 5
done
# The runners made with .NET need ICU, whose package has its version in its name.
icu="$(apt-cache search --names-only '^libicu[0-9]+$' | cut -d' ' -f1 | sort -V | tail -1)"
packages=(git docker.io shellcheck yamllint python3)
[ -z "$languages" ] || packages+=(python3-pip php-cli composer)
apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends ca-certificates curl jq unzip xz-utils zip \
  build-essential python3-venv sudo docker-buildx docker-compose-v2 openssl zlib1g libkrb5-3 ${icu:+"$icu"} "${packages[@]}"
[ -z "$languages" ] || apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends php-curl php-mbstring php-xml php-zip
usermod -aG docker "$account"
systemctl enable --now docker

# Workflows call sudo as on GitHub's own runners. Without this the job waits for a
# password. It holds in the clones, which are deleted after one job.
printf '%s ALL=(ALL) NOPASSWD:ALL\n' "$account" >/etc/sudoers.d/90-probaci
chmod 0440 /etc/sudoers.d/90-probaci
visudo -c -f /etc/sudoers.d/90-probaci >/dev/null

install -d -m 0755 /opt/probaci /opt/probaci/runners /opt/probaci/languages /opt/probaci/downloads
contents=/opt/probaci/contents
echo "processor - $arch" >"$contents.new"

# works FOLDER COMMAND VERSION: started as the account that does the jobs, does it say that version?
works() {
  local words
  read -ra words <<<"$2"
  runuser -u "$account" -- env --chdir="$1" HOME="$home" timeout 60 "${words[@]}" >/opt/probaci/downloads/said 2>&1 || true
  grep -qF -- "$3" /opt/probaci/downloads/said
}

# add KIND ID VERSION WHAT-TO-TAKE HOW-IT-SAYS-ITS-VERSION ADDRESS CHECKSUM
add() {
  local kind=$1 id=${2:?} version=$3 take=$4 says=$5 from=$6 sum=$7 to
  local file="/opt/probaci/downloads/$id"
  case "$kind" in
    runner) to="/opt/probaci/runners/$id" ;;
    language) to="/opt/probaci/languages/$id" ;;
    tool) to=/usr/local/bin ;;
  esac
  if ! grep -qxF "$kind $id $version" "$contents" 2>/dev/null || ! works "$to" "$says" "$version"; then
    echo "downloading $id $version" >&2
    curl -fsSL --retry 5 --retry-all-errors --connect-timeout 30 -o "$file" "$from"
    echo "$sum  $file" | sha256sum -c - >/dev/null || { echo "$id: the file that was downloaded is not the one its makers published" >&2; exit 1; }
    case "$kind" in
      runner) rm -rf "/opt/probaci/runners/${id:?}" ;;
      language) rm -rf "/opt/probaci/languages/${id:?}" ;;
    esac
    install -d -m 0755 "$to"
    case "$kind,$take" in
      language,*)
        tar -xzf "$file" -C "$to" --strip-components=1 --no-same-owner
        ln -sf "$to"/bin/* /usr/local/bin/
        if [ "$id" = node ]; then
          # What npm installs for everyone has to be on the PATH too, and needs no sudo at GitHub.
          echo "prefix=/usr/local" >"$to/lib/node_modules/npm/npmrc"
          install -d -o "$account" /usr/local/bin /usr/local/lib/node_modules /usr/local/share/man
        fi
        ;;
      *,) install -m 0755 "$file" "$to/$id" ;;
      *,.) tar -xzf "$file" -C "$to" --no-same-owner ;; # not every archive has an entry for "."
      *) tar -xzf "$file" -C "$to" --no-same-owner "$take" ;;
    esac
    : >"$file" # its space is needed before the next one comes
    [ "$id" != github ] || "$to/bin/installdependencies.sh"
    [ "$kind" != runner ] || chown -R "$account:" "$to" # they write beside themselves
  fi
  works "$to" "$says" "$version" || { echo "$id $version does not start: $(tail -1 /opt/probaci/downloads/said)" >&2; exit 1; }
  echo "$kind $id $version" >>"$contents.new"
}
case "$arch" in
  # @ITEMS@
esac
for name in "${packages[@]}"; do
  echo "package $name $(dpkg-query -W "$name" | cut -f2)" >>"$contents.new"
done

# Runners that were not chosen this time, and where probaci once put GitHub's.
for there in /opt/probaci/runners/*; do
  id="${there##*/}"
  grep -q "^runner $id " "$contents.new" || rm -rf "/opt/probaci/runners/${id:?}"
done
[ ! -f "$home/actions-runner/.probaci" ] || rm -rf "/home/${account:?}/actions-runner"

# The VM holds no registration and nothing of a job.
rm -rf /opt/probaci/downloads /opt/probaci/runners/*/.runner /opt/probaci/runners/*/.credentials \
  /opt/probaci/runners/*/.credentials_rsaparams /opt/probaci/runners/*/_work "/home/${account:?}/probaci-jit"
apt-get clean
rm -f /tmp/probaci-prepare.sh
mv "$contents.new" "$contents"
sed 's/^/probaci has /' "$contents"
