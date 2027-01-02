// Package doctor checks the environment and says how to fix each problem.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/ghimport"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/hooks"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/settings"
	"github.com/simtabi/probaci/src/internal/store"
)

// Check is one finding.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

// Report is the doctor output.
type Report struct {
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`
}

// Probe runs a command with a short timeout; replaced in tests.
var Probe = func(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// LookPath, Shell and GOOS are replaced in tests.
var (
	LookPath = exec.LookPath
	Shell    = gitx.Shell
	GOOS     = runtime.GOOS
)

// FreeBytes is the free space at a path; replaced in tests.
var FreeBytes = freeBytes

// Run checks everything relevant to root and its config (cfg may be nil).
func Run(root string, cfg *config.Config, cfgErr error) Report {
	var cs []Check
	add := func(c Check) {
		if GOOS == "windows" { // which has no Homebrew
			c.Fix = strings.ReplaceAll(c.Fix, "brew install ", "install ")
		}
		cs = append(cs, c)
	}

	if _, err := LookPath("git"); err != nil {
		add(Check{Name: "git", Status: "fail", Fix: "install git"})
	} else if !gitx.IsRepo(root) {
		add(Check{Name: "git", Status: "warn", Detail: "not a git repository: guardrails, --changed-only and status posting are unavailable", Fix: "git init"})
	} else {
		add(Check{Name: "git", Status: "ok"})
	}
	project(root, cfg, add)

	switch {
	case cfgErr != nil:
		add(Check{Name: "config", Status: "fail", Detail: cfgErr.Error(), Fix: "probaci init, or fix the field named above"})
	case cfg != nil:
		add(Check{Name: "config", Status: "ok", Detail: config.FileName + " valid, " + cfg.Hash()})
	}

	if _, err := settings.Load(); err != nil {
		add(Check{Name: "settings", Status: "fail", Detail: err.Error(), Fix: "probaci config edit, or probaci config reset, which keeps a copy"})
	}
	if old := hooks.Outdated(root); len(old) > 0 {
		add(Check{Name: "hooks", Status: "warn", Detail: "an earlier probaci wrote " + strings.Join(old, " and ") + "; they accept a run that .env or a variable relaxed", Fix: "probaci hooks install"})
	}

	isolation := "container"
	// The same choice runner.DetectRuntime makes for a run.
	runtimes := []string{"docker", "podman", "nerdctl"}
	if cfg != nil {
		isolation = cfg.Runner.Isolation
		if r := cfg.Runner.Runtime; r != "" && r != "auto" {
			runtimes = []string{r}
		}
	}
	runtimeFound := ""
	for _, bin := range runtimes {
		if _, err := LookPath(bin); err == nil {
			runtimeFound = bin
			break
		}
	}
	switch {
	case runtimeFound == "" && isolation == "container":
		add(Check{Name: "container-runtime", Status: "fail", Detail: "not on PATH: " + strings.Join(runtimes, ", "), Fix: "install OrbStack, Colima, Podman, Rancher Desktop or Docker Desktop; or set runner.isolation: host inside the probaci image"})
	case runtimeFound != "":
		out, err := Probe(runtimeFound, runtimeQuery(runtimeFound)...)
		if err != nil {
			status := "fail"
			if isolation == "host" {
				status = "warn" // no job needs it
			}
			add(Check{Name: "container-runtime", Status: status, Detail: runtimeFound + " is installed but the daemon is not reachable: " + firstLine(out), Fix: "start the runtime (Docker Desktop, OrbStack, `colima start`, `podman machine start`)"})
		} else {
			c := Check{Name: "container-runtime", Status: "ok", Detail: runtimeFound + " " + lastLine(out)}
			switch rights(runtimeFound) {
			case "rootless":
				c.Detail += ", rootless"
			case "rootful":
				c.Detail += ", rootful (its daemon has root rights, in its own VM on macOS and Windows)"
				if GOOS == "linux" { // no VM between the daemon and this machine
					c.Status, c.Detail = "warn", strings.TrimSuffix(c.Detail, ", in its own VM on macOS and Windows)")+" on this machine)"
					c.Fix = "use rootless Podman or rootless Docker (https://docs.docker.com/engine/security/rootless/), so a job that breaks out is an ordinary user"
				}
			}
			add(c)
			if strings.Contains(out, "Docker Desktop") {
				add(Check{Name: "docker-desktop-licence", Status: "warn", Detail: "Docker Desktop needs a paid subscription in organisations with 250+ employees or $10M+ annual revenue (docker.com/pricing, checked 2026-11-04)", Fix: "use Colima (MIT), Podman or Rancher Desktop (Apache-2.0) if your company is above either threshold; OrbStack is $8/user/month for commercial use"})
			}
			if runtime.GOARCH == "arm64" {
				if _, err := Probe(runtimeFound, "buildx", "version"); err != nil {
					add(Check{Name: "buildx", Status: "warn", Detail: "buildx missing: amd64 images cannot be emulated", Fix: "install the buildx plugin"})
				}
			}
		}
	}

	if GOOS == "windows" {
		c := Check{Name: "shell", Status: "ok"}
		var err error
		if c.Detail, err = Shell(); err != nil {
			c.Status, c.Detail, c.Fix = "warn", "jobs that run without a container need sh", "install Git for Windows, which brings one"
			if isolation == "host" {
				c.Status = "fail"
			}
			for _, name := range []string{"pwsh", "powershell"} {
				if _, err := LookPath(name); err == nil {
					c.Status, c.Detail = "warn", "no sh: a job without a container runs in PowerShell when every line is a program with plain words, and ends with exit 4 when one needs sh"
					break
				}
			}
		}
		add(c)
	}

	if free, ok := FreeBytes(root); ok {
		gb := float64(free) / (1 << 30)
		c := Check{Name: "disk", Status: "ok", Detail: formatGB(gb) + " free"}
		if gb < 5 {
			c.Status, c.Fix = "fail", "free disk space: probaci clean, docker system prune"
		} else if gb < 20 {
			c.Status, c.Fix = "warn", "images and VM snapshots need space; probaci clean frees run artifacts"
		}
		add(c)
	}

	optional := []struct{ bin, why, fix string }{
		{"gitleaks", "second secret scanner alongside the builtin one", "brew install gitleaks, or use the probaci image"},
		{"syft", "full SBOM with licences (otherwise a lockfile-derived SBOM)", "brew install syft"},
		{"grype", "the grype job of `init --with grype`", "brew install grype, or use the probaci image"},
		{"trivy", "image-scan jobs and the audit of Java, Ruby and Yarn 1 projects", "brew install trivy"},
		{"actionlint", "workflow-lint jobs for GitHub, Gitea and Forgejo", "brew install actionlint, or use the probaci image"},
		{"yamllint", "yaml-lint jobs, and workflow-lint for the other CI platforms", "brew install yamllint, or use the probaci image"},
		{"lefthook", "only if you prefer lefthook to plain git hooks", "brew install lefthook"},
		{"gh", "status post via `gh auth token` when GITHUB_TOKEN is unset", "brew install gh"},
	}
	for _, o := range optional {
		if _, err := LookPath(o.bin); err != nil {
			add(Check{Name: o.bin, Status: "warn", Detail: "not installed: " + o.why, Fix: o.fix})
		} else {
			add(Check{Name: o.bin, Status: "ok"})
		}
	}

	if cfg != nil {
		providers := map[string]string{"parallels": "prlctl", "vmware": "vmrun", "vagrant": "vagrant"}
		names := make([]string, 0, len(cfg.VMs))
		for n := range cfg.VMs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			v := cfg.VMs[n]
			bin := providers[v.Provider]
			if _, err := LookPath(bin); err != nil {
				add(Check{Name: "vm:" + n, Status: "fail", Detail: bin + " not found for provider " + v.Provider, Fix: vmFix(v.Provider)})
			} else {
				add(Check{Name: "vm:" + n, Status: "ok", Detail: v.Provider + " " + v.Name + " @ " + v.Snapshot})
			}
			if v.OS == "macos" {
				add(Check{Name: "vm:" + n + ":licence", Status: "warn", Detail: "Apple's macOS licence allows at most two additional macOS VMs per Apple-branded host, for development and testing", Fix: "keep macOS guests on Apple hardware; see docs/vms.md"})
			}
		}
		if isolation == "host" {
			for _, j := range cfg.Jobs {
				if j.Tool != "" {
					if _, err := LookPath(j.Tool); err != nil {
						add(Check{Name: "tool:" + j.Tool, Status: "fail", Detail: "job " + j.Name + " needs " + j.Tool, Fix: "install it or switch runner.isolation to container"})
					}
				}
			}
		}
		pinned := func(name, ref string) {
			if ref != "" && ref != config.ToolsImage && !strings.Contains(ref, "@sha256:") {
				add(Check{Name: name, Status: "warn", Detail: ref + " is not pinned by digest", Fix: "pin it: image@sha256:<digest> (docs/images.md)"})
			}
		}
		for _, k := range slices.Sorted(maps.Keys(cfg.Images)) {
			ref := cfg.Images[k]
			if ref != "" && cfg.Image(config.Job{Image: k}) == config.ToolsImage {
				if ref != config.ToolsImage {
					add(Check{Name: "image:" + k, Status: "warn", Detail: ref + " was never published; probaci uses the locally built " + config.ToolsImage, Fix: "set images." + k + ": " + config.ToolsImage + " in .probaci.yml"})
				}
				continue
			}
			pinned("image:"+k, ref)
		}
		for _, j := range cfg.Jobs {
			if ref := cfg.Image(j); ref == j.Image { // not a key of images: or a built-in one
				pinned("job-image:"+j.Name, ref)
			}
		}
		if cfg.Runner.Signer != nil {
			if _, err := LookPath("cosign"); err != nil {
				add(Check{Name: "cosign", Status: "fail", Detail: "runner.image_signer needs cosign, which is not installed", Fix: "brew install cosign"})
			} else {
				add(Check{Name: "cosign", Status: "ok", Detail: "images must be signed by " + cfg.Runner.Signer.Identity})
			}
		}
		if f := cfg.Guardrails.ApprovalsFile; f != "" {
			if _, err := os.Stat(filepath.Join(root, f)); err == nil {
				c := Check{Name: "approvals", Status: "ok", Detail: "a commit that approves something has to be signed"}
				if !cfg.Guardrails.RequireSignedApprovals {
					c = Check{Name: "approvals", Status: "warn", Detail: "the name under by: in " + f + " is not checked; only the committer is, against agent_identities", Fix: "sign your commits and set guardrails.require_signed_approvals: true"}
				}
				add(c)
			}
		}
		if len(cfg.Matrix) > 0 {
			add(Check{Name: "matrix", Status: "warn", Detail: "matrix: in " + config.FileName + " has no effect", Fix: "write one job for each platform, with platform: or vm:"})
		}
		for _, k := range slices.Sorted(maps.Keys(cfg.Services)) {
			if cfg.Services[k].Port != 0 {
				add(Check{Name: "service-port:" + k, Status: "warn", Detail: "services." + k + ".port has no effect", Fix: "remove it; a job reaches the service by its name, on the port its image uses"})
			}
			pinned("service-image:"+k, cfg.Services[k].Image)
		}
		if cfg.AI.Mode == "local" && cfg.AI.LocalModel != nil && cfg.AI.LocalModel.Backend == "ollama" {
			if _, err := LookPath("ollama"); err != nil {
				add(Check{Name: "ollama", Status: "fail", Detail: "ai.mode is local but ollama is not installed", Fix: "brew install ollama && ollama pull " + cfg.AI.LocalModel.Model})
			}
		}
	}
	if d := report.KeyDir(); d != "" {
		if _, err := report.PublicKey(d); err != nil && !errors.Is(err, os.ErrNotExist) {
			add(Check{Name: "signing-key", Status: "warn", Detail: err.Error() + "; records are not signed and cannot be posted", Fix: "move that file aside; the next run makes a new key"})
		} else if err != nil {
			add(Check{Name: "signing-key", Status: "warn", Detail: "no run-record signing key yet; one is created on the first run", Fix: ""})
		} else {
			add(Check{Name: "signing-key", Status: "ok"})
		}
	}
	rep := Report{OK: true, Checks: cs}
	for _, c := range cs {
		if c.Status == "fail" {
			rep.OK = false
		}
	}
	return rep
}

// maxRuns is how many runs a project may keep before doctor mentions them.
const maxRuns = 50

// project describes what probaci sees in the folder.
func project(root string, cfg *config.Config, add func(Check)) {
	if n := len(store.New(root).Runs()); n > maxRuns {
		add(Check{Name: "runs", Status: "warn", Detail: fmt.Sprintf("%d runs are kept in %s", n, store.New(root).RunsDir()), Fix: "probaci clean --keep 20"})
	}
	det, err := detect.Run(root, detect.Options{})
	if err != nil {
		return
	}
	var languages, platforms []string
	for _, p := range det.Packages {
		languages = append(languages, p.Languages...)
	}
	for _, ci := range det.CIPlatforms {
		platforms = append(platforms, ci.Name)
	}
	slices.Sort(languages)
	for _, c := range []Check{
		{Name: "languages", Detail: strings.Join(slices.Compact(languages), ", ")},
		{Name: "ci-platforms", Detail: strings.Join(platforms, ", ")},
	} {
		if c.Detail != "" {
			c.Status = "ok"
			add(c)
		}
	}
	if det.VCS != nil {
		add(Check{Name: "version-control", Status: "ok", Detail: det.VCS.System})
	}
	if now, err := ghimport.Import(root); err == nil && cfg != nil {
		if changed := now.Changed(cfg.Jobs); len(changed) > 0 {
			add(Check{Name: "workflows", Status: "warn", Detail: "the workflows are not what " + config.FileName + " was made from: " + strings.Join(changed, ", "), Fix: "copy those jobs from `probaci detect --json`, or run `probaci init --force`, which keeps a copy of the file"})
		}
	}
	replaying(root, cfg, det.Packages, add)
	for _, p := range det.Packages {
		if tool := p.MissingLinter(); tool != "" && !lints(cfg, p.Dir, tool) {
			add(Check{Name: "linter:" + p.Dir, Status: "warn", Detail: tool + ", the usual linter for " + p.Ecosystem + ", is not used here", Fix: "add " + tool + " to the project and a lint job to " + config.FileName + ", if you want one"})
		}
	}
}

var pestCall = regexp.MustCompile(`vendor/bin/pest(\s|$)`)

// replaying warns of a saved job that lets Pest answer from earlier results: the project
// turns TIA on for every run and the job does not turn it off. init writes --no-tia, but
// it never rewrites a configuration, and an imported workflow has its own command.
func replaying(root string, cfg *config.Config, packages []detect.Package, add func(Check)) {
	if cfg == nil {
		return
	}
	for _, p := range packages {
		pest, err := os.ReadFile(filepath.Join(root, p.Dir, "tests", "Pest.php"))
		if err != nil || !strings.Contains(string(pest), "tia()") || !strings.Contains(string(pest), "->always()") {
			continue
		}
		for _, j := range cfg.Jobs {
			if path.Clean(j.Dir) != path.Clean(p.Dir) {
				continue
			}
			for _, line := range strings.Split(j.Run, "\n") {
				if pestCall.MatchString(line) && !strings.Contains(line, "-tia") && !strings.Contains(line, "--type-coverage") && !strings.Contains(line, "--mutate") {
					add(Check{Name: "pest-tia:" + j.Name, Status: "warn", Detail: "tests/Pest.php turns TIA on for every run, so this job can pass on results of an earlier one", Fix: "add --no-tia to vendor/bin/pest in job " + j.Name + " of " + config.FileName})
					break
				}
			}
		}
	}
}

// lints reports whether a job of the configuration checks dir, or runs tool.
func lints(cfg *config.Config, dir, tool string) bool {
	return cfg != nil && slices.ContainsFunc(cfg.Jobs, func(j config.Job) bool {
		return strings.Contains(j.Run, tool) || j.Kind == detect.KindLint && filepath.Clean(j.Dir) == filepath.Clean(dir)
	})
}

// rights is "rootless" or "rootful", as the runtime's daemon is, or "" when it does not
// tell.
func rights(bin string) string {
	format := "{{json .SecurityOptions}}"
	if bin == "podman" {
		format = "{{.Host.Security.Rootless}}"
	}
	out, err := Probe(bin, "info", "--format", format)
	switch {
	case err != nil:
		return ""
	case lastLine(out) == "true" || strings.Contains(out, "rootless"):
		return "rootless"
	}
	return "rootful"
}

// runtimeQuery asks a runtime for its server's version, which fails when the server
// is not reachable. Only docker has Server.Platform; podman and nerdctl reject it.
func runtimeQuery(bin string) []string {
	switch bin {
	case "podman":
		return []string{"info", "--format", "{{.Version.Version}}"}
	case "nerdctl":
		return []string{"info", "--format", "{{.ServerVersion}}"}
	}
	return []string{"version", "--format", "{{.Server.Version}} {{.Server.Platform.Name}}"}
}

func vmFix(p string) string {
	switch p {
	case "parallels":
		return "install Parallels Desktop (Pro or Business edition for prlctl automation)"
	case "vmware":
		return "install VMware Fusion (macOS) or Workstation (Windows/Linux); vmrun ships with both"
	}
	return "install Vagrant and the vagrant-parallels or vagrant-vmware-desktop provider"
}

// lastLine is the answer of a program that may print warnings before it.
func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndexByte(s, '\n')+1:]
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func formatGB(gb float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(gb, 'f', 1, 64), "0"), ".") + " GiB"
}
