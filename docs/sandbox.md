# Sandbox

The local-ci tools image doubles as an agent sandbox. It is built on this machine, never pulled: run `make tools-image` in a local-ci checkout first, and the launcher stops with that command if the image is missing.

```sh
bin/local-ci-sandbox ~/code/shop                                   # a shell
LOCAL_CI_ALLOW=api.anthropic.com bin/local-ci-sandbox ~/code/shop -- claude   # an agent CLI in a variant image
```

What the launcher enforces:

| Control | How |
|---|---|
| Only the project is writable | the project is the only bind mount; the root filesystem is read-only; `/tmp` and `$HOME` are tmpfs |
| Not root | uid 10001, `--cap-drop ALL`, `--security-opt no-new-privileges` |
| Limits | `--pids-limit 2048`, `--cpus` (`LOCAL_CI_CPUS`, default 4), `--memory` (`LOCAL_CI_MEMORY`, default 8g); jobs inside keep their own timeouts |
| Egress off by default | the container sits on an `--internal` network; its only route out is a proxy sidecar (`local-ci egress-proxy`) that allows package registries plus `LOCAL_CI_ALLOW` |
| No host runtime socket | not mounted unless `LOCAL_CI_DOCKER_SOCKET=1` |

A program that ignores proxy variables cannot get out either: the internal network has no gateway.

## Jobs that need containers

Mounting the host socket (`LOCAL_CI_DOCKER_SOCKET=1`) gives whatever runs inside root-equivalent control of the host. Prefer a rootless runtime: a Podman machine (`podman machine init --rootful=false`) exposes a socket that maps to an unprivileged user, and `LOCAL_CI_RUNTIME=podman` makes the launcher use it. Or run container jobs outside the sandbox and only the agent inside it.

## What this covers

Container jobs and the launcher against two published lists: the CIS Docker Benchmark, numbered as in version 1.6.0 (the one [docker-bench-security](https://github.com/docker/docker-bench-security) checks), and the countermeasures in [NIST SP 800-190](https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-190.pdf). This is a map for a reviewer, not a certification.

| Control | Jobs | Launcher | CIS | NIST |
|---|---|---|---|---|
| Runs as an ordinary user | your own user; uid 10001 when local-ci is root | uid 10001 | 4.1 | 4.1.2 |
| No Linux capabilities, no new privileges, never privileged | yes | yes | 5.4, 5.5, 5.26 | 4.4.3 |
| The runtime's default seccomp profile | kept | kept | 5.22 | 4.4.3 |
| Read-only root file system | yes | yes | 5.13 | 4.4.4 |
| Limits on processes, memory and processors | 1024 processes; `runner.memory`, `runner.cpus` | 2048 processes | 5.11, 5.12, 5.29 | 4.4.3 |
| No access to the host's network, processes or shared memory | yes; a `registry` job also reaches the proxy on this machine | yes | 5.10, 5.16, 5.17 | 4.4.2, 4.4.3 |
| Only the job's own folders are mounted | a copy of the project, its output and the caches | the project itself | 5.6 | 4.5.5 |
| No Docker socket | never | unless `LOCAL_CI_DOCKER_SOCKET=1` | 5.32 | 4.4.3 |
| Network off, or through a proxy with an allowlist | yes, but see below | yes | | 4.4.2 |
| Images pinned by digest | the defaults; `doctor` lists the others | built on this machine | | 4.1.5 |
| Images scanned, secrets kept out of them | `image-scan` where there is a Dockerfile; `secret-scan` | | 4.4, 4.10 | 4.1.1, 4.1.4 |

Not covered: service containers, which start with their image's own user and none of these limits, on a network without a way out unless a `registry` job uses them; the user of a job on a Windows host, which is the one its image names; the host and its Docker daemon, whose settings are yours; who signed an image, unless `runner.image_signer` is set; and programs in a `network: registry` or `open` job that ignore the proxy variables ([limitations](limitations.md)). On the host runner (`isolation: host`) none of this applies.

## Devcontainer

`init` writes `.devcontainer/devcontainer.json` with the same capability drops and limits, for editors that open projects in containers. It cannot express the egress sidecar; use the launcher when egress control matters.

---

[← Docs index](../README.md#documentation)
