// Package runner executes a planned run: snapshot, install, jobs, builtins,
// retries, guardrails, and the run record.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/vm"
)

// Spec is one command execution.
type Spec struct {
	RunID    string
	Job      string
	Image    string
	Platform string
	Work     string // host path of the run snapshot
	Subdir   string // package dir inside the snapshot
	Out      string // host path exposed as $LOCAL_CI_OUT
	Script   string
	Env      map[string]string
	Network  string // none | registry | open | internal:<net>
	Proxy    string // proxy URL for registry mode, as seen from inside
	CPUs     string
	Memory   string
	Caches   string // host cache root
	// Replay is the AI replay server's host:port, for a container job that has no
	// route to it. The job then finds it at the same port on its own loopback.
	Replay string
	join   string // container whose network namespace the job shares
	Stdout io.Writer
	VM     *config.VM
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
// the runner inside local-ci's own image (which is itself the sandbox) and the
// fallback when no container runtime exists; it provides no isolation of its own.
type Host struct{}

func (Host) Name() string { return "host" }

func (Host) Exec(ctx context.Context, s Spec) (int, error) {
	shell := "sh"
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("bash"); err == nil {
			shell = "bash"
		}
	}
	if _, err := exec.LookPath(shell); err != nil {
		return -1, envErr("host runner needs %s on PATH", shell)
	}
	cmd := exec.Command(shell, "-c", s.Script)
	cmd.Dir = filepath.Join(s.Work, filepath.FromSlash(s.Subdir))
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && passHostVar(k) {
			env[k] = v
		}
	}
	for k, v := range s.Env {
		env[k] = v
	}
	env["LOCAL_CI_OUT"] = s.Out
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
	cmd.Env = sortedEnv(env)
	cmd.Stdout, cmd.Stderr = s.Stdout, s.Stdout
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return -1, envErr("start: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return exitStatus(err)
	case <-ctx.Done():
		killProcessGroup(cmd)
		if err := <-done; err != nil && ctx.Err() == nil {
			return exitStatus(err)
		}
		return -1, ctx.Err()
	}
}

// passHostVar decides which host variables a host-runner job inherits. Secrets
// and tokens in the parent environment are not passed: a job sees only what its
// config declares.
func passHostVar(k string) bool {
	switch k {
	case "PATH", "HOME", "USER", "LANG", "LC_ALL", "TMPDIR", "TEMP", "TMP", "SHELL", "TERM", "SystemRoot", "ComSpec", "PATHEXT", "GOPATH", "GOROOT", "GOMODCACHE", "GOCACHE", "GOFLAGS", "GOTOOLCHAIN", "GOPROXY", "GOPRIVATE", "GONOSUMDB", "CARGO_HOME", "RUSTUP_HOME", "JAVA_HOME", "ANDROID_HOME", "DOTNET_ROOT", "NVM_DIR", "PYENV_ROOT", "VIRTUAL_ENV", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "SSL_CERT_FILE", "COMPOSER_HOME", "GOLANGCI_LINT_CACHE", "npm_config_cache", "PIP_CACHE_DIR":
		return true
	}
	return false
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

func (c Container) Name() string { return "container:" + c.Bin }

func defaultCLI(ctx context.Context, stdout io.Writer, name string, args ...string) (int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = stdout, stdout
	cmd.WaitDelay = 10 * time.Second
	return exitStatus(cmd.Run())
}

// ContainerName is unique per run and job, so two runs never share a container.
func ContainerName(runID, job string) string {
	return "lci-" + strings.ToLower(runID) + "-" + slug(job)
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
	args := []string{"run", "--rm", "--name", name,
		"--label", "local-ci.run=" + s.RunID, "--label", "local-ci.job=" + s.Job,
		"--init", "--pids-limit", "1024",
		"--security-opt", "no-new-privileges",
		"--cap-drop", "ALL",
		"--cpus", s.CPUs, "--memory", s.Memory,
		"--tmpfs", "/tmp:rw,exec,size=1g",
		"-e", "HOME=/tmp/home", "-e", "CI=true", "-e", "LOCAL_CI_OUT=/out",
		"-v", s.Work + ":/work", "-v", s.Out + ":/out",
		"-w", "/work/" + strings.TrimPrefix(filepath.ToSlash(s.Subdir), "./"),
	}
	if uid := hostUser(); uid != "" {
		args = append(args, "--user", uid)
	}
	if s.Platform != "" {
		args = append(args, "--platform", s.Platform)
	}
	if s.Caches != "" {
		args = append(args, "-v", s.Caches+":/cache")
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
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			args = append(args, "-e", k+"="+s.Proxy)
		}
		args = append(args, "-e", "NO_PROXY=localhost,127.0.0.1", "-e", "no_proxy=localhost,127.0.0.1")
	}
	for _, kv := range sortedEnv(s.Env) {
		args = append(args, "-e", kv)
	}
	if s.Image == config.ToolsImage {
		// Built on this machine only; a pull would go looking for a registry.
		args = append(args, "--pull", "never")
	}
	return append(args, s.Image, "sh", "-c", "mkdir -p \"$HOME\" && "+s.Script)
}

// cacheEnv points every ecosystem's cache at the shared /cache mount.
var cacheEnv = map[string]string{
	"npm_config_cache": "/cache/npm", "YARN_CACHE_FOLDER": "/cache/yarn", "PNPM_STORE_DIR": "/cache/pnpm", "BUN_INSTALL_CACHE_DIR": "/cache/bun",
	"COMPOSER_CACHE_DIR": "/cache/composer", "PIP_CACHE_DIR": "/cache/pip", "UV_CACHE_DIR": "/cache/uv", "POETRY_CACHE_DIR": "/cache/poetry",
	"GOMODCACHE": "/cache/gomod", "GOCACHE": "/cache/gobuild", "CARGO_HOME": "/cache/cargo", "GRADLE_USER_HOME": "/cache/gradle",
	"MAVEN_OPTS": "-Dmaven.repo.local=/cache/m2", "NUGET_PACKAGES": "/cache/nuget", "BUNDLE_PATH": "/cache/bundle", "PUB_CACHE": "/cache/pub",
	"MIX_HOME": "/cache/mix", "HEX_HOME": "/cache/hex", "TF_PLUGIN_CACHE_DIR": "/cache/terraform",
}

func (c Container) Exec(ctx context.Context, s Spec) (int, error) {
	run := c.Run
	if run == nil {
		run = defaultCLI
	}
	if s.Image == "" {
		return -1, envErr("job %s has no image; set image: or images.<key> in .local-ci.yml", s.Job)
	}
	if s.Image == config.ToolsImage {
		if code, err := run(ctx, io.Discard, c.Bin, "image", "inspect", s.Image); err != nil || code != 0 {
			return -1, envErr("job %s needs the local-ci tools image %s, which is built on this machine and never pulled; build it once with: %s", s.Job, s.Image, config.ToolsImageBuild)
		}
	}
	if s.Replay != "" {
		stop, err := c.startRelay(ctx, run, &s)
		if err != nil {
			// Most jobs of an AI project never call a model, so this is not fatal. One
			// that does fails on its own, with this line above it.
			fmt.Fprintf(s.Stdout, "local-ci: AI recordings are not reachable from this job: %v\n", err)
		} else {
			defer stop()
		}
	}
	code, err := run(ctx, s.Stdout, c.Bin, c.Args(s)...)
	if ctx.Err() != nil {
		// The CLI was killed with the context; make sure the container goes too.
		cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = run(cctx, io.Discard, c.Bin, "rm", "-f", ContainerName(s.RunID, s.Job))
		cancel()
		return -1, ctx.Err()
	}
	if err != nil {
		return -1, envErr("%s: %v", c.Bin, err)
	}
	// 125 is the runtime's own "could not start the container" status.
	if code == 125 {
		return code, envErr("%s could not start the container (image pull, daemon or flag problem); see the job log", c.Bin)
	}
	return code, nil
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
}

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
	fmt.Fprintf(s.Stdout, "local-ci: resetting %s %s to snapshot %s\n", p.Name(), s.VM.Name, s.VM.Snapshot)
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
	wd := s.VM.Workdir
	if wd == "" {
		wd = "/tmp/local-ci"
		if s.VM.OS == "windows" {
			wd = "C:/local-ci"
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
	if err := run(ctx, "", tarball, s.Stdout, ssh[0], append(ssh[1:], prep)...); err != nil {
		return -1, envErr("copy into %s: %v", s.VM.Name, err)
	}
	var envs []string
	for _, kv := range sortedEnv(s.Env) {
		envs = append(envs, "export "+shellQuote(kv)+";")
	}
	dir := wd
	if s.Subdir != "" {
		dir = wd + "/" + s.Subdir
	}
	script := fmt.Sprintf("cd %s && export LOCAL_CI_OUT=%s CI=true; %s %s", remotePath(dir), qout, strings.Join(envs, " "), s.Script)
	err = run(ctx, "", nil, s.Stdout, ssh[0], append(ssh[1:], script)...)
	code := 0
	var ee *vm.ExitError
	if errors.As(err, &ee) {
		code = ee.Code
		fmt.Fprintln(s.Stdout, ee.Stderr)
	} else if err != nil {
		return -1, envErr("exec in %s: %v", s.VM.Name, err)
	}
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(run(ctx, "", nil, pw, ssh[0], append(ssh[1:], "tar -czf - -C "+qout+" .")...))
	}()
	if err := untar(pr, s.Out); err != nil {
		// Unblock the copy-out command if untar stopped reading early.
		_ = pr.CloseWithError(err)
		return code, envErr("copy %s/out back from %s: %v", wd, s.VM.Name, err)
	}
	return code, nil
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
