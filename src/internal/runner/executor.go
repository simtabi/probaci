// Package runner executes a planned run: snapshot, install, jobs, builtins,
// retries, guardrails, and the run record.
package runner

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/store"
	"github.com/simtabi/probaci/src/internal/vm"
)

// Spec is one command execution.
type Spec struct {
	RunID    string
	Job      string
	Image    string
	Platform string
	Work     string // host path of the run snapshot
	Subdir   string // package dir inside the snapshot
	Out      string // host path exposed as $PROBACI_OUT
	Script   string
	Env      map[string]string
	Secrets  map[string]string // like Env, but never on a command line
	Network  string            // none | registry | open | internal:<net>
	Proxy    string            // proxy URL for registry mode, as seen from inside
	CPUs     string
	Memory   string
	PIDs     int    // 0 is 1024
	Caches   string // host cache root
	// ServiceNet is a network with the job's services on it, for a registry job.
	ServiceNet string
	// Replay is the AI replay server's host:port, for a container job that has no
	// route to it. The job then finds it at the same port on its own loopback.
	Replay string
	join   string // container whose network namespace the job shares
	Stdout io.Writer
	VM     *config.VM
	// How the container is started; empty is the runtime's own default.
	Pull, OCIRuntime, AppArmor string
	TmpNoExec                  bool
	Socket                     bool // mount the runtime's own socket
}

// Executor runs a Spec and returns the command's exit status.
type Executor interface {
	Name() string
	Exec(ctx context.Context, s Spec) (int, error)
}

// ErrEnvironment marks a failure of the environment rather than the check.
type ErrEnvironment struct{ Msg string }

func (e *ErrEnvironment) Error() string { return e.Msg }

func envErr(format string, a ...any) error { return &ErrEnvironment{Msg: fmt.Sprintf(format, a...)} }

// IsEnvironment reports whether err is an environment problem.
func IsEnvironment(err error) bool {
	var e *ErrEnvironment
	return errors.As(err, &e)
}

func sortedEnv(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// ---------- host ----------

// Host runs jobs directly on this machine, in the run's snapshot directory. It is
// the runner inside probaci's own image (which is itself the sandbox) and the
// fallback when no container runtime exists; it provides no isolation of its own.
type Host struct{}

func (Host) Name() string { return "host" }

func (Host) Exec(ctx context.Context, s Spec) (int, error) {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if name := hostVar(k, runtime.GOOS == "windows"); name != "" {
			env[name] = v
		}
	}
	maps.Copy(env, s.Env)
	maps.Copy(env, s.Secrets)
	env["PROBACI_OUT"] = s.Out
	env["CI"] = "true"
	if s.Network != "none" && s.Proxy == "" {
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
			if v, ok := os.LookupEnv(k); ok {
				env[k] = v
			}
		}
	}
	if s.Network == "registry" && s.Proxy != "" {
		env["HTTP_PROXY"], env["HTTPS_PROXY"], env["http_proxy"], env["https_proxy"] = s.Proxy, s.Proxy, s.Proxy, s.Proxy
		env["NO_PROXY"], env["no_proxy"] = "localhost,127.0.0.1", "localhost,127.0.0.1"
	}
	args := []string{"-c", s.Script}
	if runtime.GOOS == "windows" { // where sh is bash, which splits a file name at its spaces unless told to be sh
		args = append([]string{"--posix"}, args...)
	}
	shell, err := gitx.Shell()
	cmd := exec.Command(shell, args...)
	if err != nil && runtime.GOOS == "windows" {
		var done func()
		if cmd, done, err = inPowerShell(s, env); err == nil {
			defer done()
		}
	}
	if err != nil {
		return -1, envErr("host runner: %v", err)
	}
	cmd.Dir = filepath.Join(s.Work, filepath.FromSlash(s.Subdir))
	cmd.Env = sortedEnv(env)
	read, write, err := os.Pipe()
	if err != nil {
		return -1, envErr("output: %v", err)
	}
	defer read.Close()
	cmd.Stdout, cmd.Stderr = write, write
	kill, err := startInGroup(cmd)
	write.Close()
	if err != nil {
		return -1, envErr("start: %v", err)
	}
	out := copyOutput(read, s.Stdout)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	cancelled := false
	select {
	case err = <-done:
		kill() // what the job left running ends with it
	case <-ctx.Done():
		kill()
		err = <-done
		cancelled = true
	}
	out.finish(ctx)
	if cancelled {
		return -1, ctx.Err()
	}
	return exitStatus(err)
}

const (
	// outputIdle is how long to wait for more output once the job's process ended
	// and nothing arrives: a process that left its group can hold the pipe open.
	outputIdle = 2 * time.Second
	// outputLeft is more than a pipe holds. What comes after that much is not the
	// job's any more.
	outputLeft = 2 << 20
	// outputMost is how long the rest may take in all: a process that left the group
	// and prints now and then would otherwise hold the job for as long as it likes.
	outputMost = 30 * time.Second
)

// jobOutput copies a job's output to its log.
type jobOutput struct {
	mu    sync.Mutex
	to    io.Writer
	n     int64
	limit int64 // no more than this is taken; 0 while the job runs
	shut  bool
	done  chan struct{}
}

func copyOutput(from io.Reader, to io.Writer) *jobOutput {
	o := &jobOutput{to: to, done: make(chan struct{})}
	go func() {
		defer close(o.done)
		_, _ = io.Copy(o, from)
	}()
	return o
}

func (o *jobOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.shut || o.limit > 0 && o.n > o.limit {
		return 0, io.ErrClosedPipe
	}
	o.n += int64(len(p))
	return o.to.Write(p)
}

// finish waits for the rest of the output while it keeps coming, up to outputMost,
// or outputIdle once ctx is done. Nothing is written after it returns.
func (o *jobOutput) finish(ctx context.Context) {
	end := time.Now().Add(outputMost)
	o.mu.Lock()
	last := o.n
	o.limit = o.n + outputLeft
	o.mu.Unlock()
	for {
		select {
		case <-o.done:
			return
		case <-time.After(outputIdle):
		}
		o.mu.Lock() // waits for a write that is going on
		o.shut = o.n == last || ctx.Err() != nil || time.Now().After(end)
		last = o.n
		shut := o.shut
		o.mu.Unlock()
		if shut {
			return
		}
	}
}

// hostVars are the variables of this machine that a job on the host sees. Secrets and
// tokens in the parent environment are not passed: a job sees only what its config
// declares.
var hostVars = []string{"PATH", "HOME", "USER", "LANG", "LC_ALL", "TMPDIR", "TEMP", "TMP", "SHELL", "TERM", "SystemRoot", "ComSpec", "PATHEXT", "GOPATH", "GOROOT", "GOMODCACHE", "GOCACHE", "GOFLAGS", "GOTOOLCHAIN", "GOPROXY", "GOPRIVATE", "GONOSUMDB", "CARGO_HOME", "RUSTUP_HOME", "JAVA_HOME", "ANDROID_HOME", "DOTNET_ROOT", "NVM_DIR", "PYENV_ROOT", "VIRTUAL_ENV", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "SSL_CERT_FILE", "COMPOSER_HOME", "GOLANGCI_LINT_CACHE", "npm_config_cache", "PIP_CACHE_DIR"}

// windowsVars are those that programs on Windows need beside them, to find their own
// caches, settings and libraries.
var windowsVars = []string{"USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "ProgramData", "ProgramFiles", "ProgramFiles(x86)", "SystemDrive", "windir", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE"}

// hostVar is the name under which a job sees the variable k, or "" when it does not.
// Windows does not tell capitals apart in these names, and calls PATH "Path".
func hostVar(k string, windows bool) string {
	for _, name := range hostVars {
		if k == name || windows && strings.EqualFold(k, name) {
			return name
		}
	}
	if windows {
		for _, name := range windowsVars {
			if strings.EqualFold(k, name) {
				return name
			}
		}
	}
	return ""
}

func exitStatus(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	return -1, err
}

// ---------- container ----------

// Container runs each job in a fresh container (`run --rm`) on a Docker-compatible
// CLI. The flags used exist in docker, podman and nerdctl alike.
type Container struct {
	Bin string // docker | podman | nerdctl
	// Run executes the CLI; replaced in tests.
	Run func(ctx context.Context, stdout io.Writer, name string, args ...string) (int, error)
	// Attach runs the CLI with its stdin and stdout connected; replaced in tests.
	Attach func(ctx context.Context, stdin io.Reader, stdout io.Writer, name string, args ...string) error
}

type runFunc = func(ctx context.Context, stdout io.Writer, name string, args ...string) (int, error)

// cli is the function that runs the CLI, with secrets in its environment.
func (c Container) cli(secrets map[string]string) runFunc {
	if c.Run != nil {
		return c.Run
	}
	return func(ctx context.Context, stdout io.Writer, name string, args ...string) (int, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = append(os.Environ(), sortedEnv(secrets)...)
		cmd.Stdout, cmd.Stderr = stdout, stdout
		cmd.WaitDelay = 10 * time.Second
		return exitStatus(cmd.Run())
	}
}

func (c Container) Name() string { return "container:" + c.Bin }

// ContainerName is unique per run and job, so two never share a container. A name
// that slug shortens or changes gets a hash of the original.
func ContainerName(runID, job string) string {
	name := "probaci-" + strings.ToLower(runID) + "-" + slug(job)
	if slug(job) != job {
		name += "-" + shortHash(job)
	}
	return name
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:4])
}

// Labels mark what probaci starts, so that clean finds what a killed run left and
// leaves alone other people's containers and runs still going.
func Labels(runID string) []string {
	return []string{"--label", "probaci.run=" + runID, "--label", "probaci.owner=" + Owner(), "--label", "probaci.pid=" + strconv.Itoa(os.Getpid())}
}

// Owner names this user on this machine; a container runtime can be shared.
func Owner() string {
	host, _ := os.Hostname()
	return slug(host) + "." + strings.ReplaceAll(hostUser(), ":", ".")
}

func slug(s string) string {
	b := make([]rune, 0, len(s))
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			b = append(b, r)
		} else {
			b = append(b, '-')
		}
	}
	out := string(b)
	if len(out) > 60 {
		out = out[:60]
	}
	return strings.Trim(out, "-.")
}

// Args builds the `run` argv. Exposed for tests: it is the security boundary.
func (c Container) Args(s Spec) []string {
	name := ContainerName(s.RunID, s.Job)
	tmp := "exec"
	if s.TmpNoExec {
		tmp = "noexec"
	}
	args := append([]string{"run", "--rm", "--name", name, "--label", "probaci.job=" + s.Job}, Labels(s.RunID)...)
	args = append(args,
		"--init", "--pids-limit", strconv.Itoa(cmp.Or(s.PIDs, 1024)),
		"--security-opt", "no-new-privileges",
		"--cap-drop", "ALL",
		"--cpus", s.CPUs, "--memory", s.Memory,
		// Jobs write to /work, /out, /cache and /tmp; the image itself stays as built.
		"--read-only", "--tmpfs", "/tmp:rw,"+tmp+",nosuid,nodev,size=1g",
		"-e", "HOME=/tmp/home", "-e", "CI=true", "-e", "PROBACI_OUT=/out",
		"-w", "/work/"+strings.TrimPrefix(filepath.ToSlash(s.Subdir), "./"),
	)
	args = append(args, bind(s.Work, "/work")...)
	args = append(args, bind(s.Out, "/out")...)
	args = append(args, c.user()...)
	if s.Platform != "" {
		args = append(args, "--platform", s.Platform)
	}
	if s.OCIRuntime != "" {
		args = append(args, "--runtime", s.OCIRuntime)
	}
	if s.AppArmor != "" {
		args = append(args, "--security-opt", "apparmor="+s.AppArmor)
	}
	if s.Socket {
		socket, group := runtimeSocket()
		args = append(append(args, bind(socket, "/var/run/docker.sock")...), "--group-add", group)
	}
	if s.Caches != "" {
		args = append(args, bind(s.Caches, "/cache")...)
		for k, v := range cacheEnv {
			args = append(args, "-e", k+"="+v)
		}
	}
	switch {
	case s.join != "":
		args = append(args, "--network", "container:"+s.join)
	case s.Network == "none":
		args = append(args, "--network", "none")
	case strings.HasPrefix(s.Network, "internal:"):
		args = append(args, "--network", strings.TrimPrefix(s.Network, "internal:"))
	case s.Network == "registry":
		args = append(args, "--add-host", "host.docker.internal:host-gateway")
		if s.ServiceNet != "" {
			args = append(args, "--network", s.ServiceNet)
		}
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			args = append(args, "-e", k+"="+s.Proxy)
		}
		args = append(args, "-e", "NO_PROXY=localhost,127.0.0.1", "-e", "no_proxy=localhost,127.0.0.1")
	}
	for _, kv := range sortedEnv(s.Env) {
		args = append(args, "-e", kv)
	}
	for _, kv := range sortedEnv(s.Secrets) {
		// The name alone: the runtime takes the value from its own environment.
		name, _, _ := strings.Cut(kv, "=")
		args = append(args, "-e", name)
	}
	if s.Image == config.ToolsImage {
		// Built on this machine only; a pull would go looking for a registry.
		args = append(args, "--pull", "never")
	} else if s.Pull != "" {
		args = append(args, "--pull", s.Pull)
	}
	start := "mkdir -p \"$HOME\" && "
	if s.Caches != "" {
		start = "export PATH=\"$PATH:" + cacheEnv["GOPATH"] + "/bin\" && " + start // where go install puts a program
	}
	if s.Caches != "" {
		// Java asks for the user's entry in /etc/passwd where others read HOME, and there is none.
		java := "-Duser.home=/tmp/home"
		start += `mkdir -p "$HOME/.m2" && ln -sfn /cache/m2 "$HOME/.m2/repository" && { mkdir -p /cache/m2 /cache/terraform 2>/dev/null || :; } && `
		if at, err := url.Parse(s.Proxy); err == nil && s.Network == "registry" && at.User != nil {
			// It reads no HTTPS_PROXY either, and Maven only its own settings.
			password, _ := at.User.Password()
			if sbtRe.MatchString(s.Script) {
				start += fmt.Sprintf("cat > /tmp/Relay.java <<'RELAY'\n%sRELAY\n{ java /tmp/Relay.java %s %s %s %s > /tmp/relay 2>&1 & } && for i in $(seq 100); do [ -s /tmp/relay ] && break; sleep 0.2; done && ", javaRelay, at.Hostname(), at.Port(), at.User.Username(), password)
				at = &url.URL{Host: "127.0.0.1:3128", User: at.User}
			}
			for _, scheme := range []string{"http", "https"} {
				java += fmt.Sprintf(" -D%[1]s.proxyHost=%[2]s -D%[1]s.proxyPort=%[3]s -D%[1]s.proxyUser=%[4]s -D%[1]s.proxyPassword=%[5]s", scheme, at.Hostname(), at.Port(), at.User.Username(), password)
			}
			java += " -Djdk.http.auth.tunneling.disabledSchemes="
			start += fmt.Sprintf(`echo '<settings><proxies><proxy><id>probaci</id><active>true</active><protocol>http</protocol><host>%s</host><port>%s</port><username>%s</username><password>%s</password></proxy></proxies></settings>' > "$HOME/.m2/settings.xml" && `,
				at.Hostname(), at.Port(), at.User.Username(), password)
		}
		args = append(args, "-e", "JAVA_TOOL_OPTIONS="+java)
	}
	// An image can have a program of its own as its entry point.
	return append(args, "--entrypoint", "sh", s.Image, "-c", start+s.Script)
}

// sbt's launcher and its downloader answer a proxy that asks for a name with an error, so
// they get one inside the container that does not ask.
var (
	sbtRe = regexp.MustCompile(`(?m)(^|\s)(\./)?sbt\s`)
	//go:embed Relay.java
	javaRelay string
)

// runtimeSocket is the socket of the container runtime and the group that may use it.
// On macOS and Windows the socket is inside the runtime's own VM, where it is root's.
func runtimeSocket() (path, group string) {
	path = "/var/run/docker.sock"
	if runtime.GOOS != "linux" {
		return path, "0"
	}
	if p, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		path = p
	}
	return path, fileGroup(path)
}

// bind mounts a host folder. -v splits at colons, so a path with one takes the
// long form, except on Windows, where every path has one and -v knows it.
func bind(host, at string) []string {
	if runtime.GOOS != "windows" && strings.Contains(host, ":") {
		return []string{"--mount", "type=bind,source=" + host + ",target=" + at}
	}
	return []string{"-v", host + ":" + at}
}

// user runs the job as whoever started probaci, so its files are theirs. Rootless
// Podman maps users, and needs to be told to keep this one.
func (c Container) user() []string {
	return userArgs(c.Bin, hostUser())
}

// jobUID runs the jobs of a probaci that is itself root: a job never is.
const jobUID = 10001

func userArgs(bin, uid string) []string {
	switch {
	case uid == "":
		return nil
	case strings.HasPrefix(uid, "0:"):
		return []string{"--user", fmt.Sprintf("%d:%d", jobUID, jobUID)}
	case bin == "podman":
		return []string{"--userns=keep-id", "--user", uid}
	}
	return []string{"--user", uid}
}

// cacheEnv points every ecosystem's cache at the shared /cache mount. Go also keeps the
// checksum database there, in GOPATH, which the image has on its read-only root.
var cacheEnv = map[string]string{
	"npm_config_cache": "/cache/npm", "YARN_CACHE_FOLDER": "/cache/yarn", "PNPM_STORE_DIR": "/cache/pnpm", "BUN_INSTALL_CACHE_DIR": "/cache/bun",
	"COMPOSER_CACHE_DIR": "/cache/composer", "PIP_CACHE_DIR": "/cache/pip", "UV_CACHE_DIR": "/cache/uv", "POETRY_CACHE_DIR": "/cache/poetry",
	"GOPATH": "/cache/go", "GOMODCACHE": "/cache/gomod", "GOCACHE": "/cache/gobuild", "CARGO_HOME": "/cache/cargo", "GRADLE_USER_HOME": "/cache/gradle",
	"MAVEN_OPTS": "-Dmaven.repo.local=/cache/m2", "NUGET_PACKAGES": "/cache/nuget", "BUNDLE_PATH": "/cache/bundle", "PUB_CACHE": "/cache/pub",
	"MIX_HOME": "/cache/mix", "HEX_HOME": "/cache/hex", "TF_PLUGIN_CACHE_DIR": "/cache/terraform",
	"DENO_DIR": "/cache/deno", "GITLIBS": "/cache/gitlibs", "BUF_CACHE_DIR": "/cache/buf", "REBAR_CACHE_DIR": "/cache/rebar3", "CABAL_DIR": "/cache/cabal", "JULIA_DEPOT_PATH": "/cache/julia:",
	"R_LIBS_USER": "/cache/r", "PERL_CPANM_HOME": "/cache/cpanm", "SHARDS_CACHE_PATH": "/cache/shards", "ZIG_GLOBAL_CACHE_DIR": "/cache/zig", "OPAMROOT": "/cache/opam", "NIMBLE_DIR": "/cache/nimble", "PROBACI_PEST": "/cache/pest", "PROBACI_TIA": "/cache/tia", "PRE_COMMIT_HOME": "/cache/pre-commit", "COURSIER_CACHE": "/cache/coursier",
	"SBT_OPTS":        "-Dsbt.boot.directory=/cache/sbt/boot -Dsbt.global.base=/cache/sbt/global -Dsbt.ivy.home=/cache/ivy",
	"TRIVY_CACHE_DIR": "/cache/trivy", "GRYPE_DB_CACHE_DIR": "/cache/grype",
}

func (c Container) Exec(ctx context.Context, s Spec) (int, error) {
	run := c.cli(s.Secrets)
	if strings.HasPrefix(hostUser(), "0:") {
		for _, dir := range []string{s.Work, s.Out, s.Caches} {
			if dir == "" {
				continue
			}
			if err := giveTo(dir, jobUID); err != nil {
				return -1, fmt.Errorf("give %s to the job's user: %w", dir, err)
			}
		}
	}
	if s.Image == "" {
		return -1, envErr("job %s has no image; set image: or images.<key> in .probaci.yml", s.Job)
	}
	if s.Image == config.ToolsImage {
		if code, err := run(ctx, io.Discard, c.Bin, "image", "inspect", s.Image); err != nil || code != 0 {
			return -1, envErr("job %s needs the probaci tools image %s, which is built on this machine and never pulled; build it once with: %s", s.Job, s.Image, config.ToolsImageBuild)
		}
	}
	if s.Replay != "" {
		stop, err := c.startRelay(ctx, run, &s)
		if err != nil {
			// Most jobs of an AI project never call a model, so this is not fatal. One
			// that does fails on its own, with this line above it.
			fmt.Fprintf(s.Stdout, "probaci: AI recordings are not reachable from this job: %v\n", err)
		} else {
			defer stop()
		}
	}
	out := &pullWatch{Writer: s.Stdout}
	code, err := run(ctx, out, c.Bin, c.Args(s)...)
	if ctx.Err() != nil {
		// The CLI was killed with the context; make sure the container goes too.
		cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = run(cctx, io.Discard, c.Bin, "rm", "-f", "-v", ContainerName(s.RunID, s.Job))
		cancel()
		return -1, ctx.Err()
	}
	if err != nil {
		return -1, envErr("%s: %v", c.Bin, err)
	}
	// 125 is the runtime's own "could not start the container" status.
	if code == 125 && out.limited {
		return code, envErr("the registry of %s lets this address download no more images for now; wait up to 6 hours, sign in with `%s login`, or name a mirror as runner.registry_mirror", s.Image, c.Bin)
	}
	if code == 125 {
		return code, envErr("%s could not start the container (image pull, daemon or flag problem); see the job log", c.Bin)
	}
	return code, nil
}

// pullWatch passes on what the runtime prints, and notes when a registry's limit stopped it.
type pullWatch struct {
	io.Writer
	limited bool
}

func (w *pullWatch) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte("pull rate limit")) || bytes.Contains(b, []byte("toomanyrequests")) {
		w.limited = true
	}
	return w.Writer.Write(b)
}

// DetectRuntime picks the first Docker-compatible CLI on PATH.
func DetectRuntime(pref string) (string, error) {
	cands := []string{"docker", "podman", "nerdctl"}
	if pref != "" && pref != "auto" {
		cands = []string{pref}
	}
	for _, c := range cands {
		if _, err := exec.LookPath(c); err == nil {
			return c, nil
		}
	}
	return "", envErr("no container runtime found (tried %s); install Docker, OrbStack, Colima, Podman or Rancher Desktop, or set runner.isolation: host", strings.Join(cands, ", "))
}

// ---------- vm ----------

// VMExec runs a job inside a VM reset to its clean snapshot first. The snapshot
// is copied in as a tarball over SSH and outputs are copied back.
type VMExec struct {
	Run vm.Commander
	// Locks is the folder of the per-VM locks. Empty means the user's cache folder.
	Locks string
}

// How long a guest may take to answer over SSH after it starts; shorter in tests.
var vmReady, vmRetry = 90 * time.Second, 2 * time.Second

// sshLost is ssh's own status for a connection it could not make or keep.
const sshLost = 255

func (VMExec) Name() string { return "vm" }

func (v VMExec) Exec(ctx context.Context, s Spec) (int, error) {
	if s.VM == nil {
		return -1, envErr("job %s: no vm configured", s.Job)
	}
	run := v.Run
	if run == nil {
		run = vm.Exec
	}
	p, err := vm.For(s.VM.Provider, run)
	if err != nil {
		return -1, envErr("%v", err)
	}
	if v.Run == nil && !vm.Available(p) {
		return -1, envErr("%s not found on PATH; install it or remove vm: from job %s", p.Binary(), s.Job)
	}
	// Resetting a VM ends whatever else runs in it, in this run or another.
	locks := v.Locks
	if locks == "" {
		if d, err := os.UserCacheDir(); err == nil {
			locks = filepath.Join(d, "probaci")
		} else {
			locks = os.TempDir()
		}
	}
	lock, err := store.AcquireFile(ctx, filepath.Join(locks, ".lock-vm-"+store.Slug(p.Name()+"-"+s.VM.Name)), 2*time.Hour)
	if err != nil {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		return -1, envErr("wait for %s: %v", s.VM.Name, err)
	}
	defer lock.Release()
	fmt.Fprintf(s.Stdout, "probaci: resetting %s %s to snapshot %s\n", p.Name(), s.VM.Name, s.VM.Snapshot)
	if err := p.Reset(ctx, *s.VM); err != nil {
		return -1, envErr("reset %s: %v", s.VM.Name, err)
	}
	if err := p.Start(ctx, *s.VM); err != nil {
		return -1, envErr("start %s: %v", s.VM.Name, err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		_ = p.Stop(sctx, *s.VM)
		cancel()
	}()
	ssh, err := p.SSHArgs(ctx, *s.VM)
	if err != nil {
		return -1, envErr("%v", err)
	}
	wd := guestDir(*s.VM)
	// Without ssh:, Vagrant finds the machine by its Vagrantfile's folder.
	remote := func(stdin io.Reader, stdout io.Writer, script string) (int, error) {
		err := run(ctx, s.VM.Dir, stdin, stdout, ssh[0], append(slices.Clone(ssh[1:]), script)...)
		var ee *vm.ExitError
		if errors.As(err, &ee) {
			if ee.Stderr != "" {
				fmt.Fprintln(s.Stdout, ee.Stderr)
			}
			if ee.Code == sshLost {
				return ee.Code, envErr("the SSH connection to %s failed or was lost (exit 255): %s", s.VM.Name, ee.Stderr)
			}
			return ee.Code, nil
		}
		return 0, err
	}
	for deadline := time.Now().Add(vmReady); ; {
		code, err := remote(nil, s.Stdout, "true")
		if code != sshLost {
			break // reached it; any other problem shows in the next step
		}
		if time.Now().After(deadline) {
			return -1, err
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(vmRetry):
		}
	}
	tarball, err := tarDir(s.Work)
	if err != nil {
		return -1, err
	}
	// The remote shell is sh on Linux/macOS guests; Windows guests are expected to
	// have Git for Windows' sh on PATH (vm/packer/windows provisions it).
	qwd, qout := remotePath(wd), remotePath(wd+"/out")
	prep := fmt.Sprintf("rm -rf %s && mkdir -p %s && tar -xzf - -C %s", qwd, qout, qwd)
	if code, err := remote(tarball, s.Stdout, prep); err != nil || code != 0 {
		return -1, envErr("copy into %s: exit %d, %v", s.VM.Name, code, err)
	}
	dir := wd
	if s.Subdir != "" {
		dir = wd + "/" + s.Subdir
	}
	// Variables go through stdin, because a command line can be read by other users.
	var vars strings.Builder
	for _, m := range []map[string]string{s.Env, s.Secrets} {
		for _, kv := range sortedEnv(m) {
			vars.WriteString("export " + shellQuote(kv) + "\n")
		}
	}
	script := fmt.Sprintf("eval \"$(cat)\" && cd %s && export PROBACI_OUT=%s CI=true && {\n%s\n} 2>&1", remotePath(dir), qout, s.Script)
	code, err := remote(strings.NewReader(vars.String()), s.Stdout, script)
	if err != nil {
		return code, err
	}
	pr, pw := io.Pipe()
	go func() {
		c, err := remote(nil, pw, "tar -czf - -C "+qout+" .")
		if err == nil && c != 0 {
			err = fmt.Errorf("tar exited %d", c)
		}
		pw.CloseWithError(err)
	}()
	if err := untar(pr, s.Out); err != nil {
		// Unblock the copy-out command if untar stopped reading early.
		_ = pr.CloseWithError(err)
		if code != 0 {
			// The job failed on its own; that is the answer.
			fmt.Fprintf(s.Stdout, "probaci: could not copy %s/out back from %s: %v\n", wd, s.VM.Name, err)
			return code, nil
		}
		return code, envErr("copy %s/out back from %s: %v", wd, s.VM.Name, err)
	}
	return code, nil
}

// guestDir is the folder in a VM that a job runs in.
func guestDir(v config.VM) string {
	switch {
	case v.Workdir != "":
		return v.Workdir
	case v.OS == "windows":
		return "C:/probaci"
	}
	return "/tmp/probaci"
}

// remotePath quotes p for the guest's shell, keeping a leading ~ expandable so
// workdir: ~/ci still means the guest user's home.
func remotePath(p string) string {
	switch {
	case p == "~":
		return `"$HOME"`
	case strings.HasPrefix(p, "~/"):
		return `"$HOME"/` + shellQuote(p[2:])
	}
	return shellQuote(p)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
