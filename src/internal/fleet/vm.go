package fleet

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/store"
)

// A runner in a VM is one `vmpal run`, or a script that does the same with Incus: it clones the base VM, runs one job in the clone,
// and deletes the clone, also when it is stopped. It goes on without the supervisor, so
// what the next supervisor needs to find it is in files beside its log:
//
//	NAME.vm    what it is, as vmFile
//	NAME.lock  locked for as long as one of its processes lives; holds the first one's number
//	NAME.exit  how it ended
//	NAME.raw   what it prints
//	NAME.jit   its registration, until it is online

// BaseVM is the VM that is cloned for a pool that names no other.
const BaseVM = "probaci-base"

// inClone starts the runner in the clone. The registration is in a file, which goes
// before the job begins, and never in an argument.
const inClone = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/github
[ -x "$r/run.sh" ] || r="$HOME/actions-runner" # where ci-vm and the first probaci put it
ACTIONS_RUNNER_INPUT_JITCONFIG="$(cat "$j")"; rm -f "$j"; export ACTIONS_RUNNER_INPUT_JITCONFIG
[ -x "$r/run.sh" ] || { echo "the VM has no runner in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH" ;; esac
cd "$r" && exec ./run.sh`

// inWindows does the same there. The account's home is where the command starts.
const inWindows = `$ErrorActionPreference = 'Stop'; $j = Join-Path $HOME 'probaci-jit'
$env:ACTIONS_RUNNER_INPUT_JITCONFIG = (Get-Content -Raw $j).Trim(); Remove-Item -Force $j
if (-not (Test-Path C:\probaci\runners\github\run.cmd)) { [Console]::Error.WriteLine('the VM has no runner in it; run: probaci runners image build, or vm prepare for a VM of yours'); exit 78 }
Set-Location C:\probaci\runners\github; & .\run.cmd; exit $LASTEXITCODE`

// inCloneGitLab does the same for GitLab's runner, which reads a settings file. That is a
// pipe here, gone once it was read; a job that looked into one would wait for ever. SHLVL
// keeps Ubuntu's .bash_logout from clearing a screen: that fails in a clone, where nobody is
// signed in at one, and each part of a job is a login shell that stops at a failure.
const inCloneGitLab = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/gitlab/gitlab
t="$(cat "$j")"; rm -f "$j"
[ -x "$r" ] || { echo "the VM has no GitLab runner in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH"; export PATH ;; esac
d="$(mktemp -d "$HOME/probaci-XXXXXX")" && mkfifo -m 600 "$d/config.toml" || exit 78
{ printf '%s\n' "$t" >"$d/config.toml"; rm -f "$d/config.toml"; } >/dev/null 2>&1 &
unset t; SHLVL=1; export SHLVL; cd "$HOME" && exec "$r" run-single --config "$d/config.toml" --runner probaci --max-builds 1`

// inWindowsGitLab has a file for it. The runner writes .runner_system_id once it has read
// the file, before it asks for a job.
const inWindowsGitLab = `$ErrorActionPreference = 'Stop'; $j = Join-Path $HOME 'probaci-jit'; $r = 'C:\probaci\runners\gitlab\gitlab.exe'
$t = (Get-Content -Raw $j).TrimEnd(); Remove-Item -Force $j
if (-not (Test-Path $r)) { [Console]::Error.WriteLine('the VM has no GitLab runner in it; run: probaci runners image build, or vm prepare for a VM of yours'); exit 78 }
$d = Join-Path $HOME ('probaci-' + [guid]::NewGuid().ToString('n')); New-Item -ItemType Directory $d | Out-Null; $c = Join-Path $d 'config.toml'
Set-Content -Encoding ascii $c ($t, '  shell = "powershell"'); $t = $null; Set-Location $HOME
$p = Start-Process $r -NoNewWindow -PassThru -ArgumentList ('run-single --config "' + $c + '" --runner probaci --max-builds 1')
$null = $p.Handle # else its exit code is lost
while (-not $p.HasExited -and -not (Test-Path (Join-Path $d '.runner_system_id'))) { Start-Sleep -Milliseconds 20 }
Remove-Item -Force $c; $p.WaitForExit(); exit $p.ExitCode`

// inCloneGitea does the same for Gitea's runner, which reads what it keeps of a registration.
// Without the timeout, which the pool's own replaces, it would end a job after 3 hours.
const inCloneGitea = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/gitea/gitea
t="$(cat "$j")"; rm -f "$j"
[ -x "$r" ] || { echo "the VM has no Gitea runner in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH"; export PATH ;; esac
d="$(mktemp -d "$HOME/probaci-XXXXXX")" && mkfifo -m 600 "$d/runner" || exit 78
printf 'runner:\n  file: "%s/runner"\n  timeout: 24h\n' "$d" >"$d/config.yaml"
{ printf '%s\n' "$t" >"$d/runner"; rm -f "$d/runner"; } >/dev/null 2>&1 &
unset t; SHLVL=1; export SHLVL; cd "$HOME" && exec "$r" daemon --config "$d/config.yaml"`

// inWindowsGitea has a file for it. The runner makes the .lock beside it once it has read it.
const inWindowsGitea = `$ErrorActionPreference = 'Stop'; $j = Join-Path $HOME 'probaci-jit'; $r = 'C:\probaci\runners\gitea\gitea.exe'
$t = (Get-Content -Raw $j).TrimEnd(); Remove-Item -Force $j
if (-not (Test-Path $r)) { [Console]::Error.WriteLine('the VM has no Gitea runner in it; run: probaci runners image build, or vm prepare for a VM of yours'); exit 78 }
$d = Join-Path $HOME ('probaci-' + [guid]::NewGuid().ToString('n')); New-Item -ItemType Directory $d | Out-Null; $f = Join-Path $d 'runner'; $c = Join-Path $d 'config.yaml'
Set-Content -Encoding ascii $f $t; $t = $null; Set-Location $HOME
Set-Content -Encoding ascii $c ('runner:', ("  file: '" + $f + "'"), '  timeout: 24h')
$p = Start-Process $r -NoNewWindow -PassThru -ArgumentList ('daemon --config "' + $c + '"')
$null = $p.Handle # else its exit code is lost
while (-not $p.HasExited -and -not (Test-Path ($f + '.lock'))) { Start-Sleep -Milliseconds 20 }
Remove-Item -Force -ErrorAction SilentlyContinue $f; $p.WaitForExit(); exit $p.ExitCode`

// inCloneForgejo does the same for Forgejo's runner, which reads a settings file. It has no
// Node.js of its own for the actions that need it, so it gets that of GitHub's runner where
// the image has no other.
const inCloneForgejo = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/forgejo/forgejo
t="$(cat "$j")"; rm -f "$j"
[ -x "$r" ] || { echo "the VM has no Forgejo runner in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH" ;; esac
for n in /opt/probaci/runners/github/externals/node*/bin; do command -v node >/dev/null 2>&1 || PATH="$PATH:$n"; done; export PATH
d="$(mktemp -d "$HOME/probaci-XXXXXX")" && mkfifo -m 600 "$d/config.yaml" || exit 78
{ printf '%s\n' "$t" >"$d/config.yaml"; rm -f "$d/config.yaml"; } >/dev/null 2>&1 &
unset t; SHLVL=1; export SHLVL; cd "$HOME" && exec "$r" --config "$d/config.yaml" one-job --wait`

// inCloneWoodpecker does the same for Woodpecker's agent, which reads its token from a file
// and takes the name of that out of its environment before a step starts. On Linux each
// step runs in the container image that the workflow names; macOS has none, so there the
// steps run in the clone. By itself the agent would not check the server's certificate.
const inCloneWoodpecker = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/woodpecker/woodpecker-agent
{ read -r t; read -r a; read -r n; read -r l; } <"$j"; rm -f "$j"
[ -x "$r" ] || { echo "the VM has no Woodpecker agent in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH"; export PATH ;; esac
case "$(uname -s)" in Darwin) b=local ;; *) b=docker ;; esac
d="$(mktemp -d "$HOME/probaci-XXXXXX")" && mkfifo -m 600 "$d/token" || exit 78
{ printf '%s\n' "$t" >"$d/token"; rm -f "$d/token"; } >/dev/null 2>&1 &
unset t; cd "$HOME" && exec env WOODPECKER_AGENT_SECRET_FILE="$d/token" WOODPECKER_SERVER="$a" WOODPECKER_HOSTNAME="$n" WOODPECKER_AGENT_LABELS="$l" \
  WOODPECKER_GRPC_SECURE=true WOODPECKER_GRPC_SKIP_VERIFY=false WOODPECKER_BACKEND="$b" WOODPECKER_AGENT_SINGLE_WORKFLOW=true WOODPECKER_AGENT_CONFIG_FILE= \
  WOODPECKER_HEALTHCHECK=false WOODPECKER_LOG_LEVEL=debug WOODPECKER_DEBUG_PRETTY=false "$r"`

// inCloneBuildkite does the same for Buildkite's agent, which reads its token from a file.
const inCloneBuildkite = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/buildkite/buildkite-agent
{ read -r t; read -r n; read -r l; } <"$j"; rm -f "$j"
[ -x "$r" ] || { echo "the VM has no Buildkite agent in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH" ;; esac
case ":$PATH:" in *:/opt/probaci/runners/buildkite:*) ;; *) PATH="$PATH:/opt/probaci/runners/buildkite" ;; esac; export PATH
d="$(mktemp -d "$HOME/probaci-XXXXXX")" && mkfifo -m 600 "$d/token" || exit 78
{ printf '%s' "$t" >"$d/token"; rm -f "$d/token"; } >/dev/null 2>&1 &
unset t; cd "$HOME" && exec "$r" start --token "file://$d/token" --name "$n" --tags "$l" --build-path "$HOME/builds" --disconnect-after-job --no-color`

// inCloneAzure registers the agent, which needs the token, and starts it without: what it
// keeps of that is a key of its own. The labels are capabilities as variables.
const inCloneAzure = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/azure
{ read -r u; read -r t; read -r p; read -r n; read -r l; } <"$j"; rm -f "$j"
[ -x "$r/config.sh" ] || { echo "the VM has no Azure Pipelines agent in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH"; export PATH ;; esac
cd "$r" && VSTS_AGENT_INPUT_URL="$u" VSTS_AGENT_INPUT_AUTH=pat VSTS_AGENT_INPUT_TOKEN="$t" VSTS_AGENT_INPUT_POOL="$p" VSTS_AGENT_INPUT_AGENT="$n" VSTS_AGENT_INPUT_WORK=_work \
  ./config.sh --unattended </dev/null || exit 78
unset t; IFS=,; for c in $l; do case "$c" in *=*) export "$c" ;; *) export "$c=true" ;; esac; done; unset IFS
exec ./run.sh --once`

// inWindowsAzure does the same there.
const inWindowsAzure = `$ErrorActionPreference = 'Stop'; $j = Join-Path $HOME 'probaci-jit'; $r = 'C:\probaci\runners\azure'
$u, $t, $p, $n, $l = Get-Content $j; Remove-Item -Force $j
if (-not (Test-Path "$r\config.cmd")) { [Console]::Error.WriteLine('the VM has no Azure Pipelines agent in it; run: probaci runners image build, or vm prepare for a VM of yours'); exit 78 }
Set-Location $r; $env:VSTS_AGENT_INPUT_URL = $u; $env:VSTS_AGENT_INPUT_AUTH = 'pat'; $env:VSTS_AGENT_INPUT_TOKEN = $t; $env:VSTS_AGENT_INPUT_POOL = $p; $env:VSTS_AGENT_INPUT_AGENT = $n; $env:VSTS_AGENT_INPUT_WORK = '_work'
& .\config.cmd --unattended; $code = $LASTEXITCODE; $t = $null; Get-ChildItem env:VSTS_AGENT_INPUT_* | Remove-Item; if ($code -ne 0) { exit 78 }
foreach ($c in ($l -split ',' | Where-Object { $_ })) { $k, $v = $c -split '=', 2; if ($null -eq $v) { $v = 'true' }; Set-Item "env:$k" $v }
& .\run.cmd --once; exit $LASTEXITCODE`

// inCloneCircleCI does the same for CircleCI's runner, which reads a settings file. It
// downloads the program that does the job by itself.
const inCloneCircleCI = `j="$HOME/probaci-jit"; r=/opt/probaci/runners/circleci/circleci-runner
{ read -r t; read -r u; read -r n; } <"$j"; rm -f "$j"
[ -x "$r" ] || { echo "the VM has no CircleCI runner in it; run: probaci runners image build, or vm prepare for a VM of yours" >&2; exit 78; }
case ":$PATH:" in *:/usr/local/bin:*) ;; *) PATH="/usr/local/bin:$PATH"; export PATH ;; esac
d="$(mktemp -d "$HOME/probaci-XXXXXX")" && mkfifo -m 600 "$d/config.yaml" || exit 78
{ printf 'api:\n  auth_token: "%s"\n' "$t" >"$d/config.yaml"; rm -f "$d/config.yaml"; } >/dev/null 2>&1 &
unset t; cd "$HOME" && exec env CIRCLECI_RUNNER_API_URL="$u" CIRCLECI_RUNNER_NAME="$n" CIRCLECI_RUNNER_MODE=single-task CIRCLECI_RUNNER_MAX_RUN_TIME=24h \
  CIRCLECI_RUNNER_WORK_DIR="$HOME/work" CIRCLECI_RUNNER_LOGGING_FORMAT=json "$r" machine --config "$d/config.yaml"`

// around keeps how vmpal ended, and the registration no longer than that. The lock is its file 3.
const around = `echo $$ >&3; exit=$1 jit=$2; shift 2
"$@"
code=$?
rm -f "$jit"
echo "$code" >"$exit.new" && mv "$exit.new" "$exit"`

type vmFile struct {
	Pool    string `json:"pool"`
	On      string `json:"on"`
	Place   string `json:"place,omitempty"`
	Limit   string `json:"limit,omitempty"`
	Runner  int64  `json:"runner"`
	Started int64  `json:"started"`
	OnEnd   string `json:"on_end,omitempty"` // kept here, so a pool that is gone still has it run
}

// cloneLimit is how long a clone lives, less some time to end in. vmpal counts the time a
// runner waits for a job too.
const cloneLimit = 24*time.Hour - 15*time.Minute

// Base is the VM that is cloned for each job.
func (p Pool) Base() string { return cmp.Or(p.VM, BaseVM) }

// VMArgs is the command that does one job in a clone. Exposed for tests: it is the
// security boundary. --isolated keeps this computer's folders, ports and clipboard, and
// the network of its VMs, out of the clone.
func VMArgs(p Pool, platform, guest, name, jit string) []string {
	args := []string{
		"run", p.Base(), "--name", name, "--isolated", "--in-background",
		"--cpus", strconv.Itoa(p.CPUs), "--memory", strings.ToUpper(p.Memory),
		"--timeout", "24h", // the most it takes, counted from the start; see cloneLimit
		"--copy-in", jit + ":probaci-jit",
	}
	h := p.hooks()
	if h.BeforeJob != "" {
		args = append(args, "--copy-in", h.BeforeJob+":probaci-before")
	}
	if h.AfterJob != "" {
		args = append(args, "--copy-in", h.AfterJob+":probaci-after")
	}
	start := inGuest(platform, guest)
	start[len(start)-1] = hooked(p, start[len(start)-1])
	return append(append(args, "--"), start...)
}

// inGuest is the command that starts a platform's runner in a clone.
func inGuest(platform, guest string) []string {
	unix, windows := inClone, inWindows
	switch platform {
	case "gitlab":
		unix, windows = inCloneGitLab, inWindowsGitLab
	case "gitea":
		unix, windows = inCloneGitea, inWindowsGitea
	case "forgejo":
		unix, windows = inCloneForgejo, "" // there is none for Windows, so no image has it
	case "woodpecker":
		unix, windows = inCloneWoodpecker, "" // CheckBase refuses Windows
	case "buildkite":
		unix, windows = inCloneBuildkite, "" // and here
	case "azure":
		unix, windows = inCloneAzure, inWindowsAzure
	case "circleci":
		unix, windows = inCloneCircleCI, "" // and here
	}
	if guest == "windows" {
		return []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", windows}
	}
	return []string{"/bin/sh", "-c", unix}
}

// ErrNoNote says that probaci never readied a VM, or forgot what it put in it.
var ErrNoNote = errors.New("probaci has no note of what is in")

// CheckBase reports why jobs of a platform cannot run in clones of a VM.
func CheckBase(ctx context.Context, bin, name, platform string) error {
	vm, err := checkBase(ctx, bin, name)
	if err != nil {
		return err
	}
	i, known, err := FindImage(name)
	if err != nil {
		return err
	}
	if known && i.VM != vm.ID && i.Runs() != vm.Guest { // a clone is started as the note says
		return exitcode.New(exitcode.Environment, "what probaci has noted about %s is about another VM; probaci runners vm prepare %q readies this one", name, name)
	}
	known = known && i.VM == vm.ID
	if known && !i.Has(platform) {
		return exitcode.New(exitcode.Environment, "%s's runner is not in the image %s", Connection{Platform: platform}.Site(), name)
	}
	if vm.Guest == "windows" && slices.Contains([]string{"woodpecker", "buildkite", "circleci"}, platform) {
		return exitcode.New(exitcode.Environment, "%s has Windows, where probaci cannot run %s's jobs yet; use a VM with Linux or macOS", name, Connection{Platform: platform}.Site())
	}
	if !known {
		return exitcode.New(exitcode.Environment, "%w %s; probaci runners vm prepare %q readies it", ErrNoNote, name, name)
	}
	return nil
}

func checkBase(ctx context.Context, bin, name string) (vmInfo, error) {
	vm, err := makerOf(bin).info(ctx, name)
	if err != nil {
		return vm, fmt.Errorf("%w; probaci runners image build %q makes an image", err, name)
	}
	switch {
	case !slices.ContainsFunc(Systems, func(s System) bool { return s.Guest == vm.Guest }):
		return vm, exitcode.New(exitcode.Environment, "%s is a %s VM; probaci can use those with Linux, macOS and Windows", name, clean(vm.Guest))
	case vm.State != "stopped":
		return vm, exitcode.New(exitcode.Environment, "%s is %s, and only a VM that is shut down can be cloned; %s stop %q shuts it down", name, clean(vm.State), filepath.Base(bin), name)
	}
	return vm, nil
}

func vmPath(name, kind string) (string, error) {
	dir, err := Dir()
	return filepath.Join(dir, name+"."+kind), err
}

func (s *Supervisor) launchVM(c Connection, p Pool, m machine, registration string) error {
	file, err := vmPath(m.name, "")
	if err != nil {
		return err
	}
	// First, so that whatever follows is found if this is cut off.
	if err := store.WriteJSON(file+"vm", vmFile{Pool: m.pool, On: m.on, Place: m.place, Limit: p.Timeout, Runner: m.runner, Started: m.started.Unix(), OnEnd: p.hooks().OnEnd}); err != nil {
		return err
	}
	if err := hook(context.Background(), "on-start", p.hooks().OnStart, "PROBACI_POOL="+p.Name, "PROBACI_RUNNER="+m.name); err != nil {
		return err
	}
	if err := os.WriteFile(file+"jit", []byte(registration), 0o600); err != nil {
		return err
	}
	image, _, err := FindImage(p.Base())
	if err != nil {
		return err
	}
	job, err := makerOf(s.VMPal).job(context.Background(), p, c.Platform, image.Runs(), m.name, file+"jit")
	if err != nil {
		return err
	}
	args := append([]string{"-c", around, "sh", file + "exit", file + "jit"}, job...)
	return detach(file+"lock", file+"raw", "/bin/sh", args...)
}

// vms finds the runners in VMs.
func (s *Supervisor) vms() ([]machine, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	files, _ := filepath.Glob(filepath.Join(dir, prefix+"*.vm"))
	var found []machine
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".vm")
		part := runnerRe.FindStringSubmatch(name)
		if part == nil || part[2] != s.id || s.Only != "" && part[1] != s.Only {
			continue
		}
		var v vmFile
		if err := store.ReadJSON(file, &v); err != nil {
			return nil, exitcode.New(exitcode.Environment, "%s: %v", file, err)
		}
		m := machine{name: name, pool: part[1], on: v.On, place: v.Place, vm: true, runner: v.Runner, started: time.Unix(v.Started, 0), exit: -1}
		m.limit, _ = time.ParseDuration(v.Limit)
		// The lock is asked first: a runner that ends in between has written its exit by then.
		m.alive = locked(strings.TrimSuffix(file, "vm") + "lock")
		if raw, err := os.ReadFile(strings.TrimSuffix(file, "vm") + "exit"); err == nil && !m.alive {
			if m.exit, err = strconv.Atoi(strings.TrimSpace(string(raw))); err != nil {
				m.exit = -1
			}
		}
		found = append(found, m)
	}
	return found, nil
}

// haltVM asks that program to end, which deletes the clone, and makes it end after a minute.
// What it leaves then is deleted by removeVM.
func haltVM(m machine) error {
	file, err := vmPath(m.name, "lock")
	if err != nil {
		return err
	}
	for _, hard := range []bool{false, true} {
		if !locked(file) { // so the number is still that of the runner
			return nil
		}
		raw, _ := os.ReadFile(file)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err := signalGroup(pid, hard); err != nil {
			return exitcode.New(exitcode.Environment, "%s cannot be stopped: %v", m.name, err)
		}
		for end := time.Now().Add(haltWait); locked(file) && time.Now().Before(end); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return nil
}

// haltWait is how long vmpal may take to delete a clone; shorter in tests.
var haltWait = time.Minute

// removeVM deletes the clone if one is left, and the files.
func (s *Supervisor) removeVM(ctx context.Context, m machine) error {
	there, err := makerOf(s.VMPal).list(ctx)
	if err != nil {
		return err
	}
	// Only a VM with exactly the name this program gave it.
	if slices.ContainsFunc(there, func(v vmInfo) bool { return v.Name == m.name }) {
		if err := makerOf(s.VMPal).discard(ctx, m.name); err != nil {
			return err
		}
	}
	file, err := vmPath(m.name, "")
	if err != nil {
		return err
	}
	s.ended(ctx, m, file)
	for _, kind := range []string{"jit", "raw", "exit", "exit.new", "lock", "vm"} { // the one that finds it last
		if e := os.Remove(file + kind); e != nil && !errors.Is(e, fs.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// ended runs the on-end script, while the log is still there. One that fails is said, and
// the clone's files go all the same.
func (s *Supervisor) ended(ctx context.Context, m machine, file string) {
	var v vmFile
	if err := store.ReadJSON(file+"vm", &v); err != nil || v.OnEnd == "" {
		return
	}
	env := []string{"PROBACI_POOL=" + m.pool, "PROBACI_RUNNER=" + m.name, "PROBACI_LOG=" + file + "raw", "PROBACI_EXIT="}
	if raw, err := os.ReadFile(file + "exit"); err == nil {
		env = append(env, "PROBACI_EXIT="+strings.TrimSpace(string(raw)))
	}
	if err := hook(context.WithoutCancel(ctx), "on-end", v.OnEnd, env...); err != nil {
		s.problem(m.name, err)
	}
}

// vmLog is the end of what a runner in a VM has printed so far.
func vmLog(name string) (string, bool) {
	file, err := vmPath(name, "raw")
	if err != nil {
		return "", false
	}
	f, err := os.Open(file)
	if err != nil {
		return "", false
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > logBytes {
		_, _ = f.Seek(-logBytes, io.SeekEnd)
	}
	raw, err := io.ReadAll(io.LimitReader(f, logBytes))
	return clean(string(raw)), err == nil
}

// lastLine is why a runner ended, as far as it said.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
