# Coming from ci-vm

probaci's runners replace `ci-vm`, a bash script that ran GitHub Actions jobs in a VMPal VM. This page moves a Mac over, says what works differently, and keeps what `ci-vm` put in its VM that probaci's images do not have.

## Move over

Stop `ci-vm` first, with the `--repo` or `--org` it serves, or both take the jobs:

```bash
ci-vm service uninstall --repo acme/widgets
```

Then take its settings, ready its VM once and start probaci:

```bash
probaci runners import ci-vm --repo acme/widgets --dry-run
probaci runners import ci-vm --repo acme/widgets
probaci runners vm prepare ci-runner-golden
probaci runners service install
```

`import` reads `ci-vm`'s settings file (`~/.config/ci-vm/config`, or its own defaults without one) and makes a connection and a pool called `ci-vm`, with the same VM, labels, size and time limit. A limit over 22 hours becomes 22 hours. `CI_VM_*` variables are not read. Without `ci-vm`'s script, remove its service by hand: its file is in `~/Library/LaunchAgents/` and has `ci-vm` in its name.

`vm prepare` puts the runners into the VM and removes what jobs left there: the work folder beside `ci-vm`'s runner, and Docker's unused images and volumes. To start afresh instead, `probaci runners image build` makes a new image, and [a pool](runners.md#jobs-in-a-vm) uses that.

## The same thing in probaci

| `ci-vm` | probaci |
|---|---|
| `create` | `runners image build` |
| `refresh`, `recreate` | `runners image refresh` |
| `destroy` | `runners image remove` (only an image probaci made) |
| `status` | `runners status`, `runners image show` |
| `run` | `runners up --once` |
| `watch` | `runners up` |
| `service` | `runners service` |
| `clean` | `runners clean` |
| `doctor` | `runners doctor` |
| `pins --check` | `runners pins --check` |
| `config` | `runners connections`, `runners pools` |
| `shell` | `vmpal run probaci-base --isolated -- /bin/bash -l`, a clone that is deleted when you leave |

## What works differently

- **Every job gets a clone.** There is no `single` mode, so no Docker image cache is kept from one job to the next.
- **Public repositories are refused**, as `runners connect` says. GitHub's own runners are free there.
- **Only the default runner group** is used.
- **A job has at most 22 hours.**
- **Labels are set per pool.** A workflow that asked for the `ci-vm` label keeps working with the imported pool; a new pool needs `RUNS_ON` set to its own labels.
- **A VM that probaci has not readied is not cloned.**

## Tools for container and Kubernetes jobs

probaci's images have Docker, and no Incus, incus-compose, kind, kubectl or Helm. `ci-vm`'s VM had all five, and `vm prepare` leaves them there. For a new VM, run this script in it once as root, shut it down, and let `vm prepare` ready it. It is for Ubuntu on arm64. The versions are those `ci-vm` pinned on 2026-12-02; check for newer ones before you use it. It is `ci-vm`'s set-up cut down to these tools, and has not been run in this form.

```bash
#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
account="${SUDO_USER:-$(id -un 1000)}"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
fetch() { curl -fsSL --retry 3 -o "$2" "$1"; }
check() { echo "$1  $2" | sha256sum -c - >/dev/null || { echo "checksum mismatch: $2" >&2; exit 1; }; }

apt-get update
apt-get install -y --no-install-recommends ca-certificates curl gnupg dnsmasq-base

# Incus 7 LTS from Zabbly; Ubuntu's own Incus is too old for incus-compose.
# The signing key is used only if its fingerprint is this one.
install -d -m 0755 /etc/apt/keyrings
fetch https://pkgs.zabbly.com/key.asc "$tmp/zabbly.asc"
fpr="$(gpg --show-keys --with-colons "$tmp/zabbly.asc" | awk -F: '/^fpr/ { print $10; exit }')"
[ "$fpr" = 4EFC590696CB15B87C73A3AD82CC8797C838DCFD ] || { echo "unexpected key: $fpr" >&2; exit 1; }
install -m 0644 "$tmp/zabbly.asc" /etc/apt/keyrings/zabbly.asc
cat >/etc/apt/sources.list.d/zabbly-incus.sources <<SOURCES
Enabled: yes
Types: deb
URIs: https://pkgs.zabbly.com/incus/lts-7.0
Suites: $(. /etc/os-release && echo "$VERSION_CODENAME")
Components: main
Architectures: arm64
Signed-By: /etc/apt/keyrings/zabbly.asc
SOURCES
apt-get update
apt-get install -y --no-install-recommends incus
usermod -aG incus-admin "$account"
systemctl enable --now incus.socket
incus storage show default >/dev/null 2>&1 || incus storage create default dir
incus network show incusbr0 >/dev/null 2>&1 || incus network create incusbr0
incus profile device get default root pool >/dev/null 2>&1 || incus profile device add default root disk path=/ pool=default
incus profile device get default eth0 network >/dev/null 2>&1 || incus profile device add default eth0 nic network=incusbr0 name=eth0

fetch https://github.com/lxc/incus-compose/releases/download/v1.4.2/incus-compose_1.4.2_linux_arm64.tar.gz "$tmp/incus-compose.tgz"
check 6451a0daa4a4cc5e987b93f40a2bdc1569d2fbadca76ebdb5bcf2d8fe2bc78bf "$tmp/incus-compose.tgz"
tar -xzf "$tmp/incus-compose.tgz" -C "$tmp" incus-compose
install -m 0755 "$tmp/incus-compose" /usr/local/bin/incus-compose

fetch https://kind.sigs.k8s.io/dl/v0.33.0/kind-linux-arm64 "$tmp/kind"
fetch https://kind.sigs.k8s.io/dl/v0.33.0/kind-linux-arm64.sha256sum "$tmp/kind.sha"
check "$(cut -d' ' -f1 "$tmp/kind.sha")" "$tmp/kind"
install -m 0755 "$tmp/kind" /usr/local/bin/kind

fetch https://dl.k8s.io/release/v1.37.3/bin/linux/arm64/kubectl "$tmp/kubectl"
fetch https://dl.k8s.io/release/v1.37.3/bin/linux/arm64/kubectl.sha256 "$tmp/kubectl.sha"
check "$(cat "$tmp/kubectl.sha")" "$tmp/kubectl"
install -m 0755 "$tmp/kubectl" /usr/local/bin/kubectl

fetch https://get.helm.sh/helm-v4.3.2-linux-arm64.tar.gz "$tmp/helm.tgz"
fetch https://get.helm.sh/helm-v4.3.2-linux-arm64.tar.gz.sha256sum "$tmp/helm.sha"
check "$(cut -d' ' -f1 "$tmp/helm.sha")" "$tmp/helm.tgz"
tar -xzf "$tmp/helm.tgz" -C "$tmp" linux-arm64/helm
install -m 0755 "$tmp/linux-arm64/helm" /usr/local/bin/helm
```

Incus runs containers only in such a VM, which has no virtualisation of its own for Incus VMs.

## When a job does not start

- **A queued job waits** for `runners up` or its service. GitHub cancels it after 24 hours.
- **An account locked for billing starts no jobs**, on your runners either: on 2027-01-01 each run of a locked account ended `startup_failure` before a job was queued.

---

[← Docs index](../README.md#documentation)
