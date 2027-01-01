# Your own runners

probaci can run your jobs of GitHub Actions, GitLab, Gitea, Forgejo, Woodpecker, Buildkite, Azure Pipelines and CircleCI on this computer: it starts a runner in a container or a virtual machine when a job waits, and removes it afterwards. It also finds workflows that would let a stranger run code here.

![probaci checks a project before you push, and runs the jobs of a CI service in a new VM or container](assets/overview.svg)

## Connect a repository

```bash
probaci runners connect github acme/widgets
probaci runners connections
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

### Connect a GitLab project

```bash
probaci runners connect gitlab acme/widgets --token-from keychain:acme-runners
```

For a group, name it and add `--group`; its runners serve the projects in it and in the groups below it. For a server of your own, add `--api-url https://git.example.com/api/v4`.

`--token-from` is needed here, with any value of the table except `gh`. Use a personal access token with the scopes `create_runner`, `manage_runner` and `read_api`, or `api`, of someone with the Owner role in the project or group.

All commands below work for GitLab too, with these differences:

| | GitHub | GitLab |
|---|---|---|
| Where jobs run | a VM or a container | a VM only |
| Labels | `self-hosted` is added | they are GitLab's tags, exactly as written: `Linux` is not `linux` |
| A pool without labels | takes jobs that ask for `self-hosted` only | takes jobs without tags |
| `probaci runners check` | reads the workflows | reads `.gitlab-ci.yml` |

GitLab gives jobs without tags to its own runners too, so name a tag when a job has to run here. Turn off *Instance runners* in the project's CI/CD settings when none may run elsewhere.

### Connect Gitea or Forgejo

```bash
probaci runners connect gitea acme/widgets --api-url https://git.example.com/api/v1 --token-from keychain:acme-runners
probaci runners connect forgejo acme --org --api-url https://codeberg.org/api/v1 --token-from keychain:forge-runners
```

`--api-url` is always needed, because there is no one server. `--token-from` takes any value of the first table except `gh`. The token needs the scope `write:repository`, or `write:organization` with `--org`, and has to be of someone who may administer the place. Actions have to be on for the repository.

Everything works as for GitHub, with these differences:

- **Jobs run in a VM only**, in the clone itself. In one with Linux, which has Docker, a `container:` line works too. Neither runner starts `services:` for a job without one; start those with `docker run` in a step.
- **Labels are your own**, and a pool needs at least one. `ubuntu-latest` can be one of them; then jobs that ask for it come here. Forgejo tells `Linux` from `linux`, Gitea does not.
- **An organisation has to be private itself.** Its members then are the only ones who see its repositories.
- **For Forgejo use a pool with Linux**: it has a runner for Linux only. Actions written in JavaScript run with the Node.js of the image, or with the one that comes with GitHub's runner, which `image build --only forgejo` leaves out.
- **`uses: actions/checkout@v7`** means what the server's settings say, which is not always GitHub. The job that `probaci runners snippet` prints has the whole address.

### Connect Woodpecker

```bash
probaci runners connect woodpecker acme/widgets --api-url https://ci.example.com/api --agent-address grpc.example.com:443 --token-from keychain:acme-runners
probaci runners connect woodpecker acme --org --api-url https://ci.example.com/api --agent-address grpc.example.com:443 --token-from keychain:acme-runners
```

A Woodpecker server has two addresses, and both are needed: `--api-url` is that of its pages with `/api` after it, and `--agent-address` is where its agents connect, as `HOST:PORT`. The agents' one has to use TLS, with a certificate that the VM trusts. `--token-from` takes any value of the first table except `gh`. The token is the personal one from your user settings in Woodpecker, and has to be of an admin of the server, because only admins see which jobs wait. The repository has to be turned on in Woodpecker.

Everything works as for GitHub, with these differences:

- **Jobs run in a VM only.** In one with Linux each step runs in the container its `image` names, `services:` too. In one with macOS the steps run in the VM itself, and `image` names the shell. Windows is not supported yet.
- **Labels are `KEY=VALUE`**, such as `--labels size=small`, and a workflow asks for them with `labels:`. A pool needs none: workflows without labels go to any runner. A pool says its `platform` and `backend` by itself.
- **One runner does one workflow**, with all of its steps. `usage` and the logs name it by repository and pipeline number.
- **An organisation is refused while one of its repositories that is turned on is not private.** A runner for one repository takes the jobs of that one only.
- **`probaci runners check` does not read Woodpecker's files.** Look in the repository's settings in Woodpecker at which pull requests need an approval.

### Connect Buildkite

```bash
probaci runners connect buildkite 'acme/Default cluster' --token-from keychain:acme-buildkite
probaci runners pool add fast --on default-cluster --labels queue=linux
```

A place at Buildkite is a cluster: the short name of the organisation, a slash, and the cluster's name or ID. The token is an [API access token](https://buildkite.com/docs/apis/managing-api-tokens) with the scopes `read_agents`, `write_agents`, `read_clusters`, `write_clusters`, `read_builds` and `read_pipelines`, of someone who manages the cluster.

- **A pool serves one queue**, which `queue=NAME` among its labels names. The queue has to be there already. Other labels are the agent's tags, as `KEY=VALUE`, and a step asks for them under `agents:`.
- **Each agent gets a token of its own**, for that queue only and for one hour. probaci revokes it when it removes the agent. The API token never reaches the VM.
- **A cluster is refused while a pipeline in it is public or builds pull requests from forks.**
- **Jobs run in a VM** with Linux or macOS, as the VM's user.

### Connect Azure Pipelines

```bash
probaci runners connect azure acme/office --token-from keychain:acme-azure
probaci runners pool add fast --on office --labels docker,SIZE=big
```

A place at Azure DevOps is a self-hosted agent pool: the organisation, a slash, and the pool's name. Make the pool in the organisation's settings first. For a server of your own, name the collection in place of the organisation and add `--api-url https://tfs.example.com`. The token is a [personal access token](https://learn.microsoft.com/azure/devops/organizations/accounts/use-personal-access-tokens-to-authenticate) with the scopes *Agent Pools (read and manage)*, *Build (read)* and *Project and Team (read)*, of someone who administers the pool.

- **Labels are capabilities**: `docker`, or `SIZE=big`, in letters, digits and underscores. A job asks for them under `demands:`. A pool also offers what the agent says of itself as `Agent.OS` and `Agent.OSArchitecture`. A job without demands goes to any runner.
- **The token goes into the VM.** Azure has no token for one agent, so the agent registers with yours. The file with it is deleted before that, and it is not in the agent's surroundings when a job starts. Give it no other scope and a short life.
- **An organisation is refused while a project in it is public or a pipeline builds pull requests from forks.**
- **Jobs run in a VM** with Linux, macOS or Windows.
- Which jobs wait is asked at an address that Microsoft does not document, as [KEDA](https://keda.sh/docs/latest/scalers/azure-pipelines/) does. It could change.

### Connect CircleCI

```bash
probaci runners connect circleci acme/office --token-from keychain:acme-circleci --runner-token-from keychain:acme-office-class
probaci runners pool add fast --on office
```

A place at CircleCI is a [resource class](https://circleci.com/docs/guides/execution-runner/runner-concepts/) for self-hosted runners: the namespace, a slash, and the class. Two tokens are needed. `--token-from` is a personal API token, to ask which jobs wait. `--runner-token-from` is the token of the resource class, which CircleCI shows once, when you make the class; its runners start with it.

- **A pool has no labels.** A job names the class as its `resource_class`, with `machine: true`.
- **The token of the class goes into the VM**, because CircleCI has none for one runner. It opens jobs of that class only.
- **CircleCI itself keeps strangers out**: it gives such a runner no job of a public project that builds pull requests from forks. It does not say which projects use a class, so probaci cannot check that.
- **An idle runner cannot be told to stop.** probaci removes one only while no job of the class waits or runs. One that gets a job in that moment is cut off, and the job has to be started again.
- **Jobs run in a VM** with Linux or macOS. The runner fetches the program that does the job from CircleCI each time.

Which token reaches the VM differs, and decides how careful you have to be:

```mermaid
flowchart LR
  subgraph here["Your computer"]
    t1["Buildkite API token"]
    t2["Azure token"]
    t3["CircleCI API token"]
    t4["CircleCI token of the class"]
  end
  subgraph vm["The VM of one job"]
    a1["a token for this queue,<br/>one hour, then revoked"]
    a2["the same Azure token,<br/>file deleted before the job"]
    a4["the same token of the class,<br/>file deleted before the job"]
  end
  t1 -- "makes" --> a1
  t2 --> a2
  t3 -- "stays here" --> t3
  t4 --> a4
```

These three were built from the services' own documentation and tested with stand-ins for their servers, because no account was at hand. The agents of Buildkite and CircleCI were started for real in an Ubuntu VM, and talked to a stand-in; Azure's refuses an address without TLS, so of its script only the start was seen. [Limitations](limitations.md) says so too.

### Other services

| Service | Why it cannot be connected |
|---|---|
| Jenkins, GoCD, Bitbucket | their agents stay for many jobs. probaci promises a new machine for each job |
| TeamCity | the same, unless a plugin of its server makes the agents |
| Semaphore | its agent can do one job and leave, but its API does not say which jobs wait |
| HCP Terraform | its agents run Terraform for its workspaces, not the jobs of a CI |
| OneDev | its API is documented on a running server only, and was not looked at |
| Crow CI | a sister of Woodpecker with an agent of its own. Not tried |

On a computer of your own you can still start any of their agents yourself; probaci then has no part in it. [`probaci vendor`](tools/commands.md) checks the files of CircleCI, Drone, Jenkins and Travis with their own programs.

## Public repositories are refused

Only a private repository, project, group or organisation is accepted; GitLab's `internal` counts as public, and so does an organisation with `limited` visibility at Gitea or Forgejo. Anyone can open a pull request against a public repository, and its code would run on your computer. GitHub's own runners are free there. While `runners up` runs it looks again about every half minute: when the repository has become public, runners without a job are removed and no new ones start. An organisation is refused while its default runner group serves public repositories.

## Pools

A pool is a number of equal runners for one connection:

```bash
probaci runners pool add fast --on widgets --max 2 --labels linux,arm64
probaci runners pools
```

`--backend` says where a job runs:

| Value | What it means |
|---|---|
| `vm` | a new clone of [a VM of yours](#jobs-in-a-vm), which keeps the job furthest from your computer. The default where `vmpal` is installed |
| `container` | a container, which shares this computer's kernel or its Linux VM |
| `server` | a server that is [rented at Hetzner for this job](servers.md#a-server-for-each-job) and deleted after it. It costs money, and serves GitHub only |
| `host` | directly on this computer, as you. It needs `--i-understand` |

All runners of a pool together cannot have more processors or memory than the computer. A job in a VM can take 22 hours at most, because a clone lives for one day. Each place can be connected once.

### Scripts around a job

A pool of VMs can have scripts of yours, for what its throwaway clones need:

```bash
probaci runners pool edit fast --before-job ~/ci/setup.sh --on-end ~/ci/keep-log.sh
```

| Flag | Where it runs | When | If it fails |
|---|---|---|---|
| `--before-job` | in the clone | before the runner starts | no runner starts, and probaci tries again later |
| `--after-job` | in the clone, with `PROBACI_EXIT` | after the runner ends | the runner's log says so |
| `--on-start` | on your computer | before a clone is made | no clone is made |
| `--on-end` | on your computer, with `PROBACI_EXIT` and `PROBACI_LOG` | after a clone is gone | `runners events` says so |

Each is run with `/bin/sh`. Give `--on-end ''` to take one away. Only the terminal sets them, never the web page.

- A clone that is stopped or killed does not run `--after-job`. Put what has to happen in `--on-end`.
- `--on-end` runs after every clone that `--on-start` ran for. When `probaci runners up` was not running as a clone ended, it
  runs at the next start, and it can run twice if that cleaning up was cut off.
- Your computer's scripts get `PROBACI_POOL` and `PROBACI_RUNNER`, and may take a minute; nothing else is looked after meanwhile.
- A script in the clone is readable by the job, so put no secret in it. `--before-job` and `--after-job` are for Linux and
  macOS clones.

## Start runners

```bash
probaci runners pool add fast --on widgets --backend container --max 2 --labels linux,arm64
probaci runners up
```

`up` works in this terminal until Ctrl-C. Every 30 seconds, or less often [when that takes many requests](#how-often-github-is-asked), it asks GitHub which jobs wait for the labels of a pool, and starts a container or a clone of a VM for each, up to `--max`. `--min` keeps some ready. A runner takes one job, then GitHub forgets it and probaci removes its container or clone.

```mermaid
sequenceDiagram
  participant S as CI service
  participant U as probaci runners up
  participant R as VM or container
  loop about every 30 seconds
    U->>S: which jobs wait for my labels?
  end
  S-->>U: one job
  U->>S: register one runner
  U->>R: make it and start the runner
  R->>S: take the job
  S-->>R: its steps
  R-->>S: log and result
  U->>S: remove the runner, if it is still listed
  U->>R: keep the log, delete the rest
```

- **`host` cannot be started yet.** `up` refuses such a pool; choose another with `--pool`.
- **For an organisation**, `up` looks at every private repository that is not archived. The organisation's default runner group has to serve them; for one it does not serve, a runner would start and find no job.
- **`up --once`** starts one runner, waits until it has done a job, and ends. It exits 4 when the runner fails.
- **Ctrl-C** removes idle runners and waits for running jobs. A second Ctrl-C leaves those running, and the next `up` finds them.
- **A job that takes longer than `--timeout`** is stopped. The limit is the one the pool had when the runner started, also when the pool was changed or removed meanwhile. The time starts again when `up` does.
- **A runner that GitHub no longer lists** is stopped once it was missing in 2 looks, or in 6 when it had a job, so one incomplete answer ends no job. GitHub is also asked for that one runner first, and one that has a job stays.
- **When the container runtime is off**, pools of VMs go on. `up` says so once and starts containers again when it answers.
- **A pool that fails** waits 30 seconds, then longer after each failure, up to 10 minutes. A runner that ends without having had a job counts as a failure.
- **`PROBACI_RUNTIME`** chooses the container runtime here too, before your settings.

`probaci runners up --dry-run` looks once and says what it would start and remove.

### Keep it running

```bash
probaci runners service install
```

This computer then starts `up` now, whenever you log in, and again a minute after it fails: with launchd on macOS, systemd on Linux, and the Task Scheduler on Windows. It is yours alone and needs no administrator.

- **`probaci runners service status`** says whether it is installed and running, and why not. `install --dry-run` prints the file it would write.
- **`probaci runners down`** still ends `up`, after the running jobs, also when a server cannot be reached. It then stays down until you log in again or run `service install` again.
- **An `up` in a terminal** keeps the work. The service takes over within a minute after it ends.
- **After an update of probaci**, run `service install` again. Running jobs finish first.
- **The service gets** the `PATH` of your terminal and the variables that say where probaci's settings are and how to reach the network. It never gets a token: one kept in a variable (`--token-from env:NAME`) is refused, so keep it in `gh`, the system's keychain or 1Password. On Windows it gets the variables of your account.
- **On Linux** it stops when you log out, and starts only when you log in. `sudo loginctl enable-linger $USER` has it run without that.
- **`probaci runners service uninstall`** lets running jobs finish and removes it. `probaci uninstall` asks for that first.

While a job runs, `up` keeps a Mac from going to sleep by itself. Closing the lid still does that.

### Pause, resize and change

```bash
probaci runners pause fast
probaci runners resume fast
probaci runners scale fast --min 1 --max 3
probaci runners pool edit fast --labels linux,arm64 --memory 4g
probaci runners pool remove fast
```

A paused pool takes no new job; its idle runners go and its running jobs finish. After `pool edit` idle runners are replaced by ones of the new kind, and running jobs finish as they are. A removed pool lets its running jobs finish too. A running `up` follows a change within seconds. `--dry-run` works with each of these. `--max` is also the most the [pages](#in-the-browser) may set.

### End one runner, or all

| To end | Command |
|---|---|
| one runner, after its job if it has one | `probaci runners drain <runner>` |
| a pool's runners, after their jobs; the pool is paused | `probaci runners drain <pool>` |
| one runner that has no job | `probaci runners remove <runner>` |
| one runner and the job it has, which fails at GitHub | `probaci runners remove <runner> --force`; it asks first, or takes `--yes` |
| every runner and `up` itself, after the running jobs | `probaci runners down` |

These work from any terminal. `up` does what was asked at its next look; `drain` and `remove` also work while it is not running. A pool that still needs a runner starts another in its place.

### See and clear up

| To see or clear up | Command |
|---|---|
| what is missing or broken, and how to fix it | `probaci runners doctor` |
| whether `up` is running, and its runners | `probaci runners status` |
| one runner: its stage, job, result and times | `probaci runners show <runner>` |
| what `up` did, and why | `probaci runners events`, and `--follow` to go on |
| what one runner printed | `probaci runners logs <runner>`, and `--follow` to go on until it ends |
| which versions runners are made from | `probaci runners pins`; `--check` compares those served from GitHub's releases, and names the others |
| what a killed `up` left | `probaci runners clean --dry-run`, then without it |

### How often GitHub is asked

This is about GitHub; [GitLab](#how-often-gitlab-is-asked) is below. The others are asked every 30 seconds: a few requests list the waiting jobs of a whole organisation. Buildkite allows 200 requests a minute, and a look takes one or two, plus one for each hundred pipelines.

GitHub lets a token ask 5000 times an hour, more for some. probaci uses at most half of that for all connections together. A look takes two requests for each repository, and one for each run that has not ended (more for a run of over 100 jobs), so an organisation with 90 private repositories is looked at about every four and a half minutes. `probaci runners doctor` says how often that is for yours. A job waits that long at most before its runner starts; `--min 1` keeps one ready instead.

### How often GitLab is asked

A look takes one request for each project, and more where over 100 jobs wait, plus one or two for the list of runners and projects. probaci counts on 7200 requests an hour, the limit GitLab proposes to those who run a server, and uses at most half. A server can allow fewer; `up` then says that its limit is used up.

### Coming from ci-vm

```bash
probaci runners import ci-vm --repo acme/widgets --dry-run
```

This reads the settings file of [ci-vm](https://github.com/simtabi/ci-vm) and makes the connection and a pool called `ci-vm`, with the same VM, labels, size and time limit; a limit over 22 hours becomes 22 hours, and a value ci-vm cannot have is refused. ci-vm does not keep which place it serves, so name it with `--repo` or `--org`, or name a connection you have with `--on`. Ready the VM once with `probaci runners vm prepare NAME` before `up`: probaci clones no VM that it has no note of. Nothing of ci-vm's changes until then: stop its service first, or both take the jobs. `CI_VM_*` variables are not read.

### Jobs in a VM

This needs a Mac with VMPal and its `vmpal` command, or [Linux with Incus](#vms-on-linux-with-incus). Make an image once, and a pool that uses it:

```bash
probaci runners image build
probaci runners pool add big --on widgets --backend vm --cpus 4 --memory 8g --labels linux,arm64
```

An image is a VM that is only ever cloned. `image build` makes one with Ubuntu, called `probaci-base` unless you name it. `--system windows` makes `probaci-base-windows`, `--system macos` makes `probaci-base-macos` (not yet tried from start to end, see [limitations](limitations.md)), and `--system centos` makes `probaci-base-centos` with CentOS Stream. Into each go:

| What | Ubuntu, CentOS Stream | Windows | macOS |
|---|---|---|---|
| for | arm64, x64 | arm64, x64 | arm64 |
| runners | GitHub Actions, GitLab, Gitea, Forgejo, Buildkite, Azure Pipelines, Woodpecker, CircleCI | the same without Forgejo and CircleCI, and without Woodpecker on arm64 | the same without Forgejo |
| for every job | Docker with buildx and compose, git, build tools with autoconf and automake, Python, SQLite, `sudo` | Git with its `bash`, PowerShell 7, jq | git and Apple's command line tools, Python, `sudo` |
| checks | actionlint, Gitleaks, Grype, Hadolint, ShellCheck, shfmt, Syft, Trivy, yamllint | the same without yamllint | the same without yamllint |
| with `--languages` | Go, Node.js, PHP with Composer and its curl, mbstring, XML, zip, SQLite, bcmath and intl extensions, pip | Go, Node.js | Go, Node.js |

`--only github,gitlab` takes fewer runners.

Each download is checked against the checksum its makers published, and each runner is started once to see that it works. A runner does nothing until a job needs it: none starts with the VM, and an image holds no registration. `--dry-run` lists every version and address.

> An image that was made before 2026-12-28 has no CircleCI runner; make a new one for a pool there. In Windows, probaci can run the jobs of GitHub, GitLab, Gitea and Azure Pipelines.

| To | Command |
|---|---|
| see the images, what is in them and who uses them | `probaci runners image list`, `probaci runners image show <name>` |
| find out whether they are up to date | `probaci runners image check`, or `probaci runners doctor` |
| renew one after an update of probaci | `probaci runners image refresh <name>` |
| remove one, to VMPal's Trash where there is one | `probaci runners image remove <name>` |

`refresh` makes the new image beside the old one and then puts it in its place, so jobs go on meanwhile and a failure changes nothing. A macOS image takes one of the two macOS VMs a Mac can run while it is made. Do it now and then, because GitHub asks for each new version of its runner within 30 days and refuses old ones after some weeks more; `doctor` says when. probaci never renews an image by itself.

- **For x64**, `probaci runners image build --processor x64` makes `probaci-base-x64`. Name it with `--vm`. On Apple silicon its processor is emulated, so its jobs are slower.
- **Windows** needs a licence of yours; probaci brings none and enters none. **macOS** can only run on a Mac, two such VMs at once, so all its pools together have at most two runners. A VM with either needs `--memory 4g` or more. Jobs in them have no Docker.
- **It needs space** while it is made: 15 GB for Ubuntu and CentOS Stream on arm64 and 21 GB on x64, 35 GB for Windows and 78 GB for macOS. `image build` checks that first, and stops and tidies up when less than 3 GB are left meanwhile.
- **Each job gets a clone**, made at once and deleted for good after the job. The VM itself never runs a job, and has to stay shut down.
- **Keep the VM on a disk formatted with APFS**, such as this Mac's own. On an exFAT disk every clone is a full copy: with macOS that is 30 GB and more than ten minutes for each job, and VMPal stops waiting for it.
- **A VM of your own** works too. Shut it down, let `probaci runners vm prepare NAME` put the same things into it, and name it with `--vm NAME`. `vm prepare --show` prints what it would run there, for another system with `--system`. It may also have [another Linux](#other-systems-in-a-vm-of-your-own), for which there is no `image build`. In macOS `sudo` has to work without a password first; `prepare` says how when it does not. A VM from [ci-vm](https://github.com/simtabi/ci-vm) needs `vm prepare` once too, which also removes what its jobs left there: the work folder beside ci-vm's runner, and Docker's unused images and volumes, as ci-vm did.
- **Automatic updates of the system are turned off in it**, because they would start again in every clone. `refresh` brings a new system. macOS may still look for updates, but does not fetch or install them.
- **Keep nothing of yours in it.** A job can read all that is in its clone, and use `sudo`.
- **A runner in a clone goes on without `up`**, so a job survives when `up` is killed, and the next `up` finds it.

### Other systems in a VM of your own

`vm prepare` works in a Linux with apt, dnf or pacman and systemd. Tried from start to end with the runner of Gitea and Docker, on arm64, as a container of Incus on 2026-12-28. The jobs were a stand-in that looked at what it can reach:

| System | Result |
|---|---|
| Debian 13 | ready, and a job ran in a clone |
| CentOS Stream 10 | ready, and a job ran in a clone |
| Ubuntu 24.04 | ready |
| Fedora 43 | ready |
| Kali | ready |
| Arch | ready, without shellcheck, which Arch has no package of for arm64 |

Such a container is the same system as in a VM, apart from the kernel and the installer. Pop!_OS and Omarchy were not tried. They are built on Ubuntu and Arch, so probaci treats them the same.

### VMs on Linux with Incus

On Linux [Incus](https://linuxcontainers.org/incus/) makes the VMs. Install it, run `sudo incus admin init --minimal` once, and put your account in the group `incus-admin`, which is as good as root on that computer. The commands are the same, with `--backend vm` said each time, since a pool there is of containers otherwise:

```bash
probaci runners image build
probaci runners pool add big --on widgets --backend vm --cpus 4 --memory 8g --labels linux,x64
```

- **Images** are of Ubuntu and CentOS Stream, for the processor of the computer. `image build` needs `/dev/kvm`: most rented virtual servers have none.
- **Without `/dev/kvm`** a container of Incus can take the place of the VM. Make one, shut it down, and let `vm prepare` ready it. It is a whole system, with Docker in it if you allow nesting, but it shares the kernel of the computer, so it keeps a job less far away than a VM does. A privileged container is refused.

  ```bash
  incus launch images:ubuntu/26.04 probaci-base -c security.nesting=true && incus stop probaci-base
  probaci runners vm prepare probaci-base
  ```

- **A clone keeps the disk of the VM and nothing else it has**: no folder of the computer and none of its devices. Its network is one that probaci makes, called `probaci`, from which a job reaches the internet, but no private address, no other clone, and not what a cloud answers about its server. A server of your own at a private address, such as a Gitea at home, cannot be used by such a pool.
- **Give Incus storage that can share blocks**: btrfs, ZFS or LVM. A clone is then made at once. On the driver `dir`, which `incus admin init --minimal` takes when the computer has no other, each job waits for a full copy of the disk. `incus storage list` says which you have, and `incus admin init` without `--minimal` lets you choose.
- **`image remove` deletes for good**, as Incus has no Trash.

### What a job can reach

The container has no folder of this computer, no runtime socket, no added rights, and the processors and memory of its pool. It does have your network, so a job can reach what your computer can reach, and the containers of other runners too. A job can read the registration of its own runner, which is good for that one job only. Run only code you trust.

Jobs that need Docker, `sudo` or a `container:` or `services:` line do not work in a container. They do in a VM with Linux. (For `services:` at Gitea and Forgejo see [above](#connect-gitea-or-forgejo).) In one with macOS `sudo` works and Docker does not, and in one with Windows neither does.

A clone of a VM also has none of your folders, and neither your clipboard nor the network between your VMs. It reaches the internet and your network, and a job can become an administrator in it with `sudo`. In Windows a job runs without administrator rights, unlike on GitHub's own runners: a step that installs something for the whole system fails there.

The container image is GitHub's own, named with its checksum. GitHub stops giving jobs to a runner some time after a newer one is out. probaci counts 63 days, which was a little before the real date for the versions looked up in December 2026. `probaci runners pins --check` says when that is. `probaci runners doctor` asks GitHub for the real date with the token of your connection, and keeps the estimate where the server does not answer; `--image NAME@sha256:…` chooses a newer one before probaci does.

## What they did

```bash
probaci runners usage --days 30
```

adds up the jobs your runners did, how long they took, how many failed and how long they waited for a runner, by pool. For jobs of github.com it adds what GitHub's own standard runners would have cost: the prices of 2026-12-26, whole minutes for each job, before the minutes your plan includes. `--json` also has the sums by day and each job. The runners of Gitea and Forgejo do not say how a job ended, so those count as unknown. A workflow of Woodpecker counts as failed when one of its steps failed, one with `failure: ignore` too.

Jobs are counted from the first one done with this version. The times are those of the runner's log. Where it has none, they are those of the looks of `up`, so to about half a minute.

*waited* is the average time from when a job could begin until a runner took it, and *longest* the longest of them. Time spent on jobs it needs first is not part of it. Where it is not known, the job is left out of the average, and `usage` says how many were counted:

| Platform | When it is known |
|---|---|
| GitHub | when `up` read the waiting jobs while the job, or another of the same run, was running. A run that is over between two looks is missed |
| GitLab | for every job whose runner GitLab can still name when it ends |
| the others | never; probaci does not ask them |

## In the browser

[`probaci serve`](tools/web-ui.md) shows your runners under *Runners*: the pools and their state, each runner with its log, what happened and why, the images and what is in them, the connections, and the workflow check. *Activity* lists all that `up` did, by kind and pool, *Usage* what the jobs came to, and *Health* what `probaci runners doctor` finds. Each pool has a card with how many of its runners are up, and the jobs that wait. The pages follow `up` as it works. They show what `up` last saw and do not ask the servers, except when you press *Ask now* on the connections or *Ask the servers too* on Health.

The pages change nothing unless you allow it:

```bash
probaci serve --manage-runners
```

Then a page can pause and resume a pool, change its size up to the limit of the terminal, add a pool of containers or VMs to a connection you already have, remove one runner, after its job or at once, and make, refresh and remove images. Work on an image ends when `probaci serve` does, and then leaves nothing half made. Everything else stays in the terminal: connections and tokens, container images, a VM that probaci has not readied, `host`, `up` itself and its service, and removing a pool. `--manage-runners` does not go with `--read-only` or `--allow-remote`.

## Check your workflows

```bash
probaci runners check
```

For each job that can reach a runner of your own, it reports:

- **no condition that keeps forks away**, which is a problem;
- **labels that no pool has**, which is a problem, because the job would wait;
- **no `timeout-minutes`**, which is a warning;
- **a call to a workflow in another repository**, which is a warning, because probaci cannot read that file here.

It reads `.github/workflows`, `.gitea/workflows`, `.forgejo/workflows` and `.gitlab-ci.yml`.

At GitLab it follows `include` and child pipelines inside the project, `extends`, `default`, `!reference` and `parallel: matrix`. It counts the jobs whose tags are not GitLab's own machines (`saas-...`), and jobs without tags when you have a pool without labels. Tags that no pool has are a problem and give exit 1. A job that a fork's merge request can reach is a warning there: GitLab runs a fork's pipeline in the fork, and only a member of your project can start one in it.

A job counts as one of these unless the file names only runners of GitHub's: labels that begin with `ubuntu-`, `windows-` or `macos-`. In the folders of Gitea and Forgejo every job counts. So a runner chosen by a variable counts, and so does a larger GitHub runner with a name of its own. A workflow that others call is taken for one that a pull request starts.

probaci knows the usual forms of the condition and reports any other, even one that is right.

`probaci runners snippet fast` prints a job with the condition, the pool's labels and a time limit. For a pool on GitLab it prints one for `.gitlab-ci.yml`, with `tags:`.

In GitLab a merge request from a fork runs in the fork, on the fork's runners. It runs in your project, and so here, only when a member starts a pipeline for it there. The rule in the snippet leaves those out too.

## Where it is kept

In `runners.yml`, beside [your own settings](configuration.md#your-own-settings). A project cannot change it, so cloning a repository can never start a runner. What is in each image is written down in `images/` beside it. Events, the jobs that were done and the logs of ended runners are in `runners/`, beside probaci's own logs, as are the files of runners in VMs and `status.json`, what `up` last saw, with secrets it recognises replaced by `***`.

---

[← Docs index](../README.md#documentation)
