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

## Devcontainer

`init` writes `.devcontainer/devcontainer.json` with the same capability drops and limits, for editors that open projects in containers. It cannot express the egress sidecar; use the launcher when egress control matters.

---

[← Docs index](../README.md#documentation)
