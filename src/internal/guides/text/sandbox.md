# Sandbox

The probaci tools image doubles as an agent sandbox. It is built on this machine, never pulled: run `make tools-image` in a probaci checkout first, and the launcher stops with that command if the image is missing.

```sh
bin/probaci-sandbox ~/code/shop                                   # a shell
PROBACI_ALLOW=api.anthropic.com bin/probaci-sandbox ~/code/shop -- claude   # an agent CLI in a variant image
```

What the launcher enforces:

| Control | How |
|---|---|
| Only the project is writable | the project is the only bind mount; the root filesystem is read-only; `/tmp` and `$HOME` are tmpfs |
| Not root | uid 10001, `--cap-drop ALL`, `--security-opt no-new-privileges` |
| Limits | `--pids-limit 2048`, `--cpus` (`PROBACI_CPUS`, default 4), `--memory` (`PROBACI_MEMORY`, default 8g); jobs inside keep their own timeouts |
| Egress off by default | the container sits on an `--internal` network; its only route out is a proxy sidecar (`probaci egress-proxy`) that allows [the registries every project reaches](configuration.md#registries) plus `PROBACI_ALLOW`. It does not know the project, so name the host of a tool such as `opam` or `cabal` there |
| No host runtime socket | not mounted unless `PROBACI_DOCKER_SOCKET=1` |

A program that ignores proxy variables cannot get out either: the internal network has no gateway.

## Jobs that need containers

Mounting the host socket (`PROBACI_DOCKER_SOCKET=1`) gives whatever runs inside root-equivalent control of the host. Prefer a rootless runtime: a Podman machine (`podman machine init --rootful=false`) exposes a socket that maps to an unprivileged user, and `PROBACI_RUNTIME=podman` makes the launcher use it. Or run container jobs outside the sandbox and only the agent inside it.

A job in a run can have the socket too: `socket: true` on the job and `runner.allow_socket_mount: true`, both in the reviewed `.probaci.yml`. Everything in this page's table is void for that job, since it can start a container that mounts your whole disk. Guardrails report the change that turns it on, as a loosened check.

To run probaci itself in a container that starts the jobs, build the `socket` image and mount the project at the same path it has on the host, because the jobs' folders are mounted from the host. The same goes for `/tmp`, where probaci keeps its copies and here its caches:

```sh
make -C ~/src/probaci socket-image
docker run --rm --network host -v /var/run/docker.sock:/var/run/docker.sock \
  --group-add "$(stat -c %g /var/run/docker.sock)" --user "$(id -u)" -e HOME=/tmp/probaci-home \
  -v "$PWD:$PWD" -w "$PWD" -v /tmp:/tmp localhost/probaci:socket probaci run --tier pre-push
```

This is for Linux, where `--network host` lets the jobs reach the proxy of the run. It is not isolation: whoever can use the socket is root on the machine.

## The hardened profile

`runner.profile: hardened` gives no job a network. An install still reaches the package registries, through the proxy. `runner.allow_network: true` lets each job keep its own `network`. `run --profile hardened` does the same for one run, which is then partial.

## <a name="gvisor-and-kata"></a>gVisor and Kata

An ordinary container shares the host's kernel. [gVisor](https://gvisor.dev/docs/user_guide/install/) answers a job's system calls itself, and [Kata Containers](https://katacontainers.io/) gives each container a small VM. Install one, register it with your container runtime, then name it:

```sh
probaci run --oci-runtime runsc            # kata-runtime for Kata
```

`runner.oci_runtime` in `.probaci.yml` sets it for the project, and `oci_runtime` in [your own settings](configuration.md#your-own-settings) for this machine. A runtime the daemon does not know is an environment error, exit 4. Both need Linux; on macOS and Windows the daemon is already in a VM.

## AppArmor and `/tmp`

Where AppArmor is on, Docker applies its `docker-default` profile by itself. `runner.apparmor` names another, or that one explicitly. `runner.tmp_noexec: true` keeps programs in `/tmp` from starting; `go test` and many compilers start theirs from there, so try it on a job at a time.

## What this covers

Container jobs and the launcher against two published lists: the CIS Docker Benchmark, numbered as in version 1.6.0 (the one [docker-bench-security](https://github.com/docker/docker-bench-security) checks), and the countermeasures in [NIST SP 800-190](https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-190.pdf). This is a map for a reviewer, not a certification.

| Control | Jobs | Launcher | CIS | NIST |
|---|---|---|---|---|
| Runs as an ordinary user | your own user; uid 10001 when probaci is root | uid 10001 | 4.1 | 4.1.2 |
| No Linux capabilities, no new privileges, never privileged | yes | yes | 5.4, 5.5, 5.26 | 4.4.3 |
| The runtime's default seccomp profile | kept | kept | 5.22 | 4.4.3 |
| Read-only root file system | yes | yes | 5.13 | 4.4.4 |
| Limits on processes, memory and processors | 1024 processes; `runner.memory`, `runner.cpus` | 2048 processes | 5.11, 5.12, 5.29 | 4.4.3 |
| No access to the host's network, processes or shared memory | yes; a `registry` or `open` job also reaches the proxy on this machine, which refuses to pass it on to this machine's own services unless `registry_allowlist` names them | yes | 5.10, 5.16, 5.17 | 4.4.2, 4.4.3 |
| Only the job's own folders are mounted | a copy of the project, its output and the caches | the project itself | 5.6 | 4.5.5 |
| No Docker socket | unless the job sets `socket: true` | unless `PROBACI_DOCKER_SOCKET=1` | 5.32 | 4.4.3 |
| Network off, or through a proxy with an allowlist | yes, but see below | yes | | 4.4.2 |
| Images pinned by digest | the defaults; `doctor` lists the others, and warns about a daemon with root rights on Linux | built on this machine | | 4.1.5 |
| Images scanned, secrets kept out of them | `image-scan` where there is a Dockerfile; `secret-scan` | | 4.4, 4.10 | 4.1.1, 4.1.4 |

Not covered: service containers, which start with their image's own user and none of these limits, on a network without a way out unless a `registry` job uses them; the user of a job on a Windows host, which is the one its image names; the host and its Docker daemon, whose settings are yours; who signed an image, unless `runner.image_signer` is set; and programs in a `network: registry` or `open` job that ignore the proxy variables ([limitations](limitations.md)). On the host runner (`isolation: host`) none of this applies.

## Devcontainer

`init` writes `.devcontainer/devcontainer.json` with the same capability drops and limits, for editors that open projects in containers. It cannot express the egress sidecar; use the launcher when egress control matters.

---

[← Docs index](../README.md#documentation)
