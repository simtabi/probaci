# Web UI

```sh
local-ci serve                     # this project
local-ci serve ../api ../web       # several
local-ci ui                        # the same command
```

prints an address, opens it in your browser and shows:

- **Overview**: the last run, recent runs with those in progress, and a form to start one;
- **Runs**: every run of the projects, from a terminal, a hook, an agent or this page, with each job's failures and log;
- **Configuration**: the jobs and the settings a run uses, defaults included and secrets masked, the address of this server and the folder of the runs;
- **Environment**: what `local-ci doctor` finds, such as the languages, the container runtime and missing tools.

It uses the same `.local-ci.yml` and writes the same records as `local-ci run`. A run started here appears in `local-ci failures` and can be posted with `local-ci status post`. With several projects, the form can run every one of them, a chosen number at once; each keeps its own record, and the page then links to them. One run goes at a time. A run of some jobs is partial and never counts as passing the tier.

The pages are built with [Tabler](https://tabler.io) and are inside the `local-ci` binary. They load nothing from the network.

## Flags

| Flag | Does |
|---|---|
| `--port <n>` | listens there and fails when it is taken; without it, 7844 or the next free port, and it says when 7844 was taken |
| `--addr <host>` | another address of this machine, such as `::1`, or address and port, such as `127.0.0.1:7850` |
| `--no-open` | opens no browser; so does `LOCAL_CI_NO_BROWSER=1`, `CI`, or output that is not a terminal |
| `--allow-remote` | accepts an `--addr` that other machines can reach; see below |
| `--allow-host <name>` | with `--allow-remote`, another name the server is reached by, such as a proxy's; repeat for more |
| `--read-only` | has no way to start, cancel or stop anything |
| `--json` | prints `url`, `address`, `port`, `projects`, `read_only` and `health_token` as one JSON document, then serves |

## Who can use it

A run executes the commands in the project's `.local-ci.yml`, so whoever can use these pages can run them. See [Trust](../trust.md#web-ui).

From another machine, use a tunnel, and open the printed address there:

```sh
ssh -L 7844:127.0.0.1:7844 <host> local-ci serve --port 7844 --no-open
```

`--allow-remote` opens the server to other machines without a tunnel:

```sh
local-ci serve --allow-remote --addr 192.168.1.20 --no-open
```

The server has no TLS. The sign-in, the logs and everything you send cross the network in plain text, and whoever opens the printed address first can start the project's jobs. Use it on a network you trust, or put a proxy with TLS in front and name it: `--allow-host ci.example.com`. A request for any other host name is refused.

## Health check

`GET /healthz` answers `local-ci` to a request with the header `X-Local-CI-Token`, whose value is `health_token` in the `--json` document, and 401 to any other. That token opens nothing else.

---

[← Docs index](../../README.md#documentation)
