#!/bin/bash
# Run as root in the base VM by `probaci runners vm prepare`. It can be run again.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
account="$(id -un 1000)"
home="$(getent passwd "$account" | cut -d: -f6)"
case "$(uname -m)" in
  aarch64) arch=arm64 sum=@ARM64@ ;;
  x86_64) arch=x64 sum=@X64@ ;;
  *) echo "there is no runner for $(uname -m)" >&2; exit 1 ;;
esac
command -v apt-get >/dev/null || { echo "this needs Ubuntu or Debian" >&2; exit 1; }

# Ubuntu updates itself soon after it starts, and holds apt's locks meanwhile. That would
# get in the way here and in every job, since each job's clone has just started.
systemctl disable --now apt-daily.timer apt-daily-upgrade.timer 2>/dev/null || true
systemctl disable --now unattended-upgrades.service 2>/dev/null || true
systemctl stop apt-daily.service apt-daily-upgrade.service 2>/dev/null || true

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
apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends ca-certificates curl git jq unzip xz-utils zip \
  build-essential python3 python3-venv sudo docker.io docker-buildx docker-compose-v2
usermod -aG docker "$account"
systemctl enable --now docker

# Workflows call sudo as on GitHub's own runners. Without this the job waits for a
# password. It holds in the clones, which are deleted after one job.
printf '%s ALL=(ALL) NOPASSWD:ALL\n' "$account" >/etc/sudoers.d/90-probaci
chmod 0440 /etc/sudoers.d/90-probaci
visudo -c -f /etc/sudoers.d/90-probaci >/dev/null

runner="$home/actions-runner"
if [ "$(cat "$runner/.probaci" 2>/dev/null)" != "@VERSION@" ]; then
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL --retry 3 -o "$tmp/runner.tgz" "https://github.com/actions/runner/releases/download/v@VERSION@/actions-runner-linux-$arch-@VERSION@.tar.gz"
  echo "$sum  $tmp/runner.tgz" | sha256sum -c - >/dev/null || { echo "the runner that was downloaded is not the one GitHub published" >&2; exit 1; }
  rm -rf "$runner"
  mkdir -p "$runner"
  tar -xzf "$tmp/runner.tgz" -C "$runner"
  "$runner/bin/installdependencies.sh"
  echo "@VERSION@" >"$runner/.probaci"
  chown -R "$account:" "$runner"
fi

# The base holds no registration and nothing of a job.
rm -rf "$runner/.runner" "$runner/.credentials" "$runner/.credentials_rsaparams" "$runner/_work" "$home/probaci-jit"
apt-get clean
rm -f /tmp/probaci-prepare.sh
echo "ready"
