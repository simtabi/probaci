# Trust after push

Reviewers need to know a local run really passed, for this exact commit, under the agreed rules.

## The commit status

```sh
probaci status post            # after a passing pre-push run on a clean tree
probaci status post --dry-run --json
probaci status post --api-url https://git.example.com/api/v4   # a GitLab of your own
```

posts `probaci/pre-push` (`remote.status_context`) = `success` on HEAD, with a description carrying the first eight characters of the config hash, the image digest (a hash over every image reference the run used) and the record hash. `--json` prints the full values. It refuses unless the run passed, was a whole pre-push or full tier (not `--job`, `--changed-only` or `--only-failed`), ran on a clean tree at that commit, its record hash verifies, and this machine's key signed it. Post from the machine that ran the tier. Anyone can check a record:

```sh
probaci verify .probaci/runs/<id>/record.json
```

Records are signed with an ed25519 key kept in the user's config directory (`~/Library/Application Support/probaci` on macOS, `~/.config/probaci` on Linux), outside every project, so a sandboxed agent that sees only the project cannot sign one. An agent that runs as you, without a sandbox, can read the key. `verify` reports `signed_by_this_machine`; an unsigned record can still be `valid`, which only means its hash matches.

It posts to the server that `origin` pushes to:

| Server | Token | What it needs |
|---|---|---|
| github.com, or GitHub Enterprise with `--api-url https://HOST/api/v3` | `GITHUB_TOKEN`, `GH_TOKEN` or `gh auth token` | *Commit statuses: write* |
| gitlab.com, or your own GitLab with `--api-url https://HOST/api/v4` | `GITLAB_TOKEN` | the `api` scope and the Developer role |

GitLab shows the status as a job in the newest pipeline of the commit. Where the commit has none, GitLab makes one for it, called *external*. The token goes to that server only.

A [hook](hooks.md) can post the status after each run, show that a run is going on, and write a summary on the pull request.

## Bypasses are visible

The pre-push git hook (`probaci hooks install`) refuses a push of anything but the checked-out commit with no uncommitted changes, because that is all the tier tests. It then runs the pre-push tier, blocks a failing push, and posts the status if GitHub or GitLab already has the commit. git runs the hook before it sends a new commit, so for one of those the hook asks you to run `probaci status post` once the push is through. The status goes to the repository that `origin` pushes to. Deleting a remote branch is allowed. To push another branch or an older tag, check it out first. The hooks run with `--reviewed-only`, which refuses a run that `.env`, a variable or a flag changes. A hook installed by an earlier version lacks these checks until you run `probaci hooks install` again; `doctor` says when that is so.

A hook checks one project. For a project in a subfolder, name it: `probaci hooks install app`. A second project in the same repository is refused. Where [husky](https://typicode.github.io/husky/) runs the hooks, probaci changes nothing and prints the lines to add. Where sange guards the repository and can run probaci, no hook is written, because every check would run twice; `--manager git` writes them anyway.

`git push --no-verify` skips the hook, so no status is posted, and the trimmed workflow fails the pull request for the missing status.

## The trimmed remote workflow

```sh
probaci remote workflow > .github/workflows/probaci-verify.yml   # or: probaci init --remote-workflow
```

One Linux job, 10-minute timeout, first-party actions only, cancelled when superseded, skipped for drafts:

1. the `probaci/pre-push` status exists and is `success` for the PR head;
2. a secret scan of the changed files;
3. a guardrail re-check: skip, focus and suppression markers added in the diff, and a warning when `.probaci.yml` changed;
4. `remote.quick_test`, a fast lint and test subset, if you set one.

At GitLab:

```sh
probaci remote workflow --gitlab > .gitlab/probaci-verify.yml
```

Then add `include: [{local: .gitlab/probaci-verify.yml}]` to `.gitlab-ci.yml`, set the CI/CD variable `PROBACI_READ_TOKEN` (masked, not protected) to a project access token with the scope `read_api`, and turn on "Pipelines must succeed". The token is needed in public projects too: GitLab shows statuses only to somebody who is signed in, and a job's own token may not read them. The job wants a status that was posted for this exact commit; a job of the pipeline that only has the same name does not count. `remote.quick_test` becomes a job of its own, with your default image.

## Branch protection

```sh
probaci remote protection > ruleset.json
gh api -X POST repos/{owner}/{repo}/rulesets --input ruleset.json
```

The ruleset requires a pull request with one approval (zero for a solo maintainer), resolved conversations, the `probaci/pre-push` status and the `verify` job, and blocks force-pushes and deletion. Rulesets need a public repository or a paid plan for private ones. Make `.probaci.yml`, `.probaci/**` and test directories CODEOWNERS-owned by a person.

## <a name="web-ui"></a>The web UI

`probaci serve` starts runs, and **a run executes the commands in the project's `.probaci.yml` as you**, exactly as `probaci run` does. Read that file before you run a project you do not know. The start form names it.

- It listens on this machine only, unless you start it with `--allow-remote`. It has no TLS, so then the sign-in crosses the network in plain text ([Web UI](tools/web-ui.md)).
- The printed address signs in one browser, once. The session ends after 12 hours or with the server.
- A page elsewhere cannot use it: requests need this server's own host name, a same-site cookie, this server's origin and a token from the page.
- The browser sends a project number, a tier, job names that are in the config and two switches. It cannot send a command, a path or a setting.
- With `--manage-runners` it can also pause, resume and resize a pool of [your own runners](runners.md), up to the limit set in the terminal, add a pool of containers or VMs with a name, labels, numbers and one of the images, remove one runner, after its job or at once, and make an image with a name, a processor and runners off a list, or refresh or remove one that probaci made. A form with any other field is refused, and so is the flag together with `--allow-remote`.
- Records and logs are shown masked, as plain text. A log is opened only inside its own run's folder, because a repository could ship a forged record.
- `--read-only` leaves out the routes that start or stop anything.
- A browser sends the session cookie to every server on the same host name, whatever its port. A page you open from another server on `127.0.0.1`, such as a development server or a container's published port, therefore gets the cookie, and with it that server could read these pages and start the project's runs. It could not send a command. Do not open a server you do not trust in the same browser while `probaci serve` runs, or use a private window for one of them.

Other programs running as you can read the address from the terminal or the process, as they can read your files.

## Cost

`probaci remote cost` models a private web project: 20 pull requests per developer per month, 4 pushes each; a full hosted pipeline of 12 Linux, 6 macOS and 6 Windows minutes per push, against the 2-minute Linux verify job. Prices checked 2026-11-04 (Linux $0.006, Windows $0.010, macOS $0.062 per minute; each account or organisation gets one monthly allowance, Free $12, Team $18):

| Team | Minutes/month without | Billed $ without | Minutes/month with | Billed $ with |
|---|---:|---:|---:|---:|
| solo | 1920 | 28.32 | 160 | 0.00 |
| 10-person | 19200 | 385.20 | 1600 | 0.00 |
| 50-person | 96000 | 1998.00 | 8000 | 30.00 |

Public repositories run standard hosted runners free, so there the saving is time, not money. Self-hosted runners are free today; GitHub postponed (not cancelled) a $0.002/minute platform fee and has set no new date. The local machine's own cost (power, wear, a Parallels or VMware licence for VM jobs) is not in the table.

---

[← Docs index](../README.md#documentation)
