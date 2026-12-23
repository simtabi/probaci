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
| `--read-only` | has no way to start, cancel or stop anything |
| `--json` | prints `url`, `address`, `port`, `projects` and `read_only` as one JSON document, then serves |

## Who can use it

A run executes the commands in the project's `.local-ci.yml`, so whoever can use these pages can run them. See [Trust](../trust.md#web-ui).

From another machine, use a tunnel, and open the printed address there:

```sh
ssh -L 7844:127.0.0.1:7844 <host> local-ci serve --port 7844 --no-open
```

---

[← Docs index](../../README.md#documentation)
