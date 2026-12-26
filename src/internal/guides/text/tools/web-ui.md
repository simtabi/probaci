# Web UI

```sh
probaci serve                     # this project
probaci serve ../api ../web       # several
probaci ui                        # the same command
```

prints an address, opens it in your browser and shows:

- **Home**: what needs a look, each project with its last run, and what your runners do;
- **Project**: the last run, recent runs with those in progress, and a form to start one;
- **Runs**: the newest 100 runs of the projects, from a terminal, a hook, an agent or this page, all of them or only those that failed or passed. A run's page opens with what there is to read, beside tabs for its jobs and details, and links each job's log;
- **Runners**: [your own runners](../runners.md#in-the-browser), their pools and logs, what they did and what that would have cost at GitHub, their health, the connections and the workflow check;
- **Configuration**: the jobs and the settings a run uses, defaults included and secrets masked, the address of this server and the folder of the runs;
- **Environment**: what `probaci doctor` finds, such as the languages, the container runtime and missing tools, with what needs a look first.

It uses the same `.probaci.yml` and writes the same records as `probaci run`. A run started here appears in `probaci failures` and can be posted with `probaci status post`. With several projects, the form can run every one of them, a chosen number at once; each keeps its own record, and the page then links to them. One run goes at a time. A run of some jobs is partial and never counts as passing the tier.

The pages are built with [Tabler](https://tabler.io) and are inside the `probaci` binary. They load nothing from the network. A tab is part of the address, such as `/config?tab=server`, so it can be bookmarked, and it opens without JavaScript too. Only live updates and choosing the light or dark theme need JavaScript.

## Flags

| Flag | Does |
|---|---|
| `--port <n>` | listens there and fails when it is taken; without it, 7844 or the next free port, and it says when 7844 was taken |
| `--addr <host>` | another address of this machine, such as `::1`, or address and port, such as `127.0.0.1:7850` |
| `--no-open` | opens no browser; so does `PROBACI_NO_BROWSER=1`, `CI`, or output that is not a terminal |
| `--allow-remote` | accepts an `--addr` that other machines can reach; see below |
| `--allow-host <name>` | with `--allow-remote`, another name the server is reached by, such as a proxy's; repeat for more |
| `--read-only` | has no way to start, cancel or stop anything |
| `--manage-runners` | lets the pages pause, resume, resize and add pools of your own runners, and make, refresh and remove their VM images; not with `--read-only` or `--allow-remote` |
| `--json` | prints `url`, `address`, `port`, `projects`, `read_only` and `health_token` as one JSON document, then serves |

## Who can use it

A run executes the commands in the project's `.probaci.yml`, so whoever can use these pages can run them. With `--manage-runners` they can also let more jobs run here. See [Trust](../trust.md#web-ui).

From another machine, use a tunnel, and open the printed address there:

```sh
ssh -L 7844:127.0.0.1:7844 <host> probaci serve --port 7844 --no-open
```

`--allow-remote` opens the server to other machines without a tunnel:

```sh
probaci serve --allow-remote --addr 192.168.1.20 --no-open
```

The server has no TLS. The sign-in, the logs and everything you send cross the network in plain text, and whoever opens the printed address first can start the project's jobs. Use it on a network you trust, or put a proxy with TLS in front and name it: `--allow-host ci.example.com`. A request for any other host name is refused.

## Health check

`GET /healthz` answers `probaci` to a request with the header `X-Probaci-Token`, whose value is `health_token` in the `--json` document, and 401 to any other. That token opens nothing else.

---

[← Docs index](../../README.md#documentation)
