# Incus engine VMs

`local-ci vm incus` finds a VMPal Linux VM to serve as a remote Incus and Docker engine, installs and turns on what it lacks, and checks that this machine reaches it over SSH and through a Docker context.

## Commands

```sh
local-ci vm incus find [--vm <name|id>] [--user <account>] [--start] [--json]
local-ci vm incus setup [--alias incus] [--vm <name|id>] [--user <account>] [--key <path>] [--start] [--dry-run] [--json]
```

| Flag | Default | Meaning |
|---|---|---|
| `--vm` | the best fit | the VMPal VM's name or ID; without it every running Linux VM is probed and ranked |
| `--user` | the account VMPal signs in as (`vmpal info`) | the guest account the SSH host logs in as |
| `--start` | off | start the `--vm` VM when it is not running (never one nobody named) |
| `--alias` | `incus` | the SSH host this machine reaches the engine as, and the Docker context's name |
| `--key` | the first of the SSH host's `IdentityFile`s whose `.pub` exists | the public key to authorize in the guest; with none, the rest is set up and the report says so |
| `--dry-run` | off | print the plan and change nothing; it never starts a VM, even with `--start` |

## How a VM is chosen

`find` lists VMPal's Linux VMs (`vmpal list --json`) and reads each running one as root through `vmpal exec --admin`, which needs no SSH, so a guest whose SSH is off or whose host key changed can still be read and repaired. It changes nothing in any VM; only `--start`, with `--vm`, starts that VM when it is off. Each VM scores:

| Fact | Points |
|---|---|
| Incus initialised (it has a storage pool) | 4 |
| Incus installed, not initialised | 3 |
| Docker installed | 2 |
| SSH running | 1 |
| name contains `incus` | 2 |

The highest score wins. A tie is an error that asks for `--vm`, so the choice never depends on list order. A stopped VM is listed with the command that would use it.

## What setup changes in the guest

Only what the probe found missing, in this order, each as root:

1. install `openssh-server`, `docker.io` and `incus` with apt (Debian and Ubuntu guests; any other guest that lacks a package is refused with the list to install by hand);
2. `systemctl enable --now ssh` (or `sshd`, its name outside Debian);
3. `systemctl enable --now docker`;
4. `incus admin init --minimal`, when Incus has no storage pool;
5. add the account to `docker` and `incus-admin`. **Both groups are root-equivalent in the guest**;
6. append the public key to the account's `~/.ssh/authorized_keys`.

A guest that already has everything gets no steps, so running `setup` twice changes nothing the second time.

## What setup checks on this machine

| Check | Result | What it does |
|---|---|---|
| `ssh -G <alias>` | defined or not | a host is defined when it sets a `HostName` other than the alias (compared without case, since ssh lowercases it), or a `ProxyCommand` |
| `ssh <alias> true` | `ok`, `host-key-changed`, `auth-failed`, `unreachable`, `undefined` | read from ssh's own message |
| `docker context inspect <alias>` | `ok`, `created`, `missing`, `wrong-endpoint`, `no-docker` | creates `ssh://<alias>` when SSH works and the context is missing; never rewrites one that points elsewhere |
| `docker --context <alias> version` | the server version | |
| `ssh <alias> incus version` | the server version | |

`setup` does not write `~/.ssh`. That belongs to whatever manages it, and when something is wrong the report names the fix and the command exits 4:

| Problem | Fix it prints |
|---|---|
| no SSH host | `authama ssh vm add <profile> <alias> --hypervisor vmpal --vm <name> --user <user>` when authama is installed, else the `Host` block to add |
| the pinned host key changed | the guest's real fingerprints (read through VMPal, not over the network), then `authama ssh vm sync --repin` or `ssh-keygen -R <alias>` |
| Incus silent over a working SSH | `ssh -O exit <alias>`: a shared connection opened before the group change keeps the old groups |
| a context pointing elsewhere | `docker context update <alias> --docker host=ssh://<alias>` |

## Example

Measured 2026-11-25 on a VMPal Ubuntu 26.04 guest that already ran Docker and Incus:

```text
$ local-ci vm incus find
gha-runner-adelsaiq            score 7: Incus initialised, Docker installed, SSH running
best: gha-runner-adelsaiq
$ local-ci vm incus setup --alias incus
vm: gha-runner-adelsaiq (Ubuntu 26.04.1 LTS, user runner)
guest: nothing to change
ssh incus: ok
docker context incus: ok 29.1.3
incus over ssh: 7.0.2
```

## Limits

- VMPal is the only hypervisor: it is the one whose CLI runs commands as root in the guest without SSH. Parallels (`prlctl exec`) could be added the same way.
- Packages install only on Debian and Ubuntu guests.
- `vmpal exec` refuses connections from inside a process sandbox (exit 125, "not accepting connections"); run the command from an ordinary terminal.
- The engine is for Docker and Incus work over SSH. local-ci's own container jobs bind-mount the run's snapshot from this machine, so they still need a local runtime.

---

[← Docs index](../../README.md#documentation)
