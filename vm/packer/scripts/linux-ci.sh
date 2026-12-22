#!/bin/sh
# Provision only what local-ci's VM runner needs: git, curl, tar, a CI user with
# the host's public key, and nothing listening but sshd. Then clean caches so
# the snapshot is small.
set -eu
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends git curl ca-certificates tar gzip openssh-server
id ci >/dev/null 2>&1 || useradd --create-home --shell /bin/bash ci
install -d -m 0700 -o ci -g ci /home/ci/.ssh
printf '%s\n' "$CI_PUBLIC_KEY" > /home/ci/.ssh/authorized_keys
chown ci:ci /home/ci/.ssh/authorized_keys && chmod 0600 /home/ci/.ssh/authorized_keys
passwd -l ci
sed -i 's/^#\?PasswordAuthentication .*/PasswordAuthentication no/' /etc/ssh/sshd_config
apt-get clean && rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*
journalctl --vacuum-size=1M || true
