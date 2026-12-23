# Your own runners

local-ci can keep the places your own GitHub Actions runners serve, list the runners there, and find workflows that would let a stranger run code on your computer. It does not start runners yet.

## Connect a repository

```bash
local-ci runners connect github acme/widgets
local-ci runners connections
```

`connect` asks GitHub whether the token may manage runners there, and keeps nothing if it may not. For an organisation, add `--org`.

The token itself is never kept. `--token-from` says where it is:

| Value | The token is |
|---|---|
| `gh` (the default) | the one the GitHub CLI uses, or `GITHUB_TOKEN` or `GH_TOKEN` |
| `env:NAME` | in an environment variable, whose name is in capitals |
| `keychain:NAME` | in the macOS keychain |
| `op://VAULT/ITEM/FIELD` | in 1Password, read with `op` |

A repository needs a token with admin rights to it. An organisation needs one that may manage its runners, such as a classic token with `admin:org`.

## Public repositories are refused

Anyone can open a pull request against a public repository, and its code would run on your computer. GitHub's own runners are free there. An organisation is refused while its default runner group serves public repositories.

## Pools

A pool is a number of equal runners for one connection:

```bash
local-ci runners pool add fast --on widgets --max 2 --labels linux,arm64
local-ci runners pools
```

`--backend` says where a job runs:

| Value | What it means |
|---|---|
| `vm` | a VM, which keeps the job furthest from your computer. The default where `vmpal` is installed |
| `container` | a container, which shares this computer's kernel or its Linux VM |
| `host` | directly on this computer, as you. It needs `--i-understand` |

All runners of a pool together cannot have more processors than the computer.

## Check your workflows

```bash
local-ci runners check
```

For each job that can reach a runner of your own, it reports:

- **no condition that keeps forks away**, which is a problem;
- **labels that no pool has**, which is a problem, because the job would wait;
- **no `timeout-minutes`**, which is a warning.

A job counts as one of these unless the file names only runners of GitHub's: labels that begin with `ubuntu-`, `windows-` or `macos-`. So a runner chosen by a variable counts, and so does a larger GitHub runner with a name of its own. A workflow that others call is taken for one that a pull request starts.

local-ci knows the usual forms of the condition and reports any other, even one that is right.

`local-ci runners snippet fast` prints a job with the condition, the pool's labels and a time limit.

## Where it is kept

In `runners.yml`, beside [your own settings](configuration.md#your-own-settings). A project cannot change it, so cloning a repository can never start a runner.

---

[← Docs index](../README.md#documentation)
