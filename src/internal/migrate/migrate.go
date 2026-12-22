// Package migrate turns the configuration of the tools local-ci replaced
// (probaci, its shell predecessor and FlowForge) into a .local-ci.yml. What has
// no equivalent is listed, never dropped in silence.
package migrate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/detect"
)

// Files are the configurations Apply reads, in the order they are looked for.
var Files = []string{"probaci.json", "ci-local.config.json", "flowforge.toml"}

// Find returns the first of Files in dir, or "".
func Find(dir string) string {
	for _, f := range Files {
		if fi, err := os.Stat(filepath.Join(dir, f)); err == nil && fi.Mode().IsRegular() {
			return filepath.Join(dir, f)
		}
	}
	return ""
}

// Unmapped is a setting of the old file that the new one does not carry.
type Unmapped struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// Apply changes cfg, the configuration init would write, to do what the old file
// says, and returns the settings it could not carry over.
func Apply(file string, det *detect.Result, cfg *config.Config) ([]Unmapped, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	m := &migration{det: det, cfg: cfg, old: map[string]any{}}
	switch filepath.Base(file) {
	case "probaci.json", "ci-local.config.json":
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		m.flatten("", doc)
		if filepath.Base(file) == "probaci.json" {
			err = m.probaci()
		} else {
			err = m.legacy()
		}
	case "flowforge.toml":
		if m.old, err = readTOML(raw); err == nil {
			err = m.flowforge()
		}
	default:
		return nil, fmt.Errorf("%s is not one of %s", filepath.Base(file), strings.Join(Files, ", "))
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	for key := range m.old { // whatever nothing above asked for
		m.note(key, "local-ci has no such setting")
	}
	sort.Slice(m.notes, func(i, j int) bool { return m.notes[i].Key < m.notes[j].Key })
	return m.notes, nil
}

type migration struct {
	det   *detect.Result
	cfg   *config.Config
	old   map[string]any // dotted key to value; a key is deleted once it is dealt with
	notes []Unmapped
}

func (m *migration) note(key, reason string) {
	m.notes = append(m.notes, Unmapped{key, reason})
}

func (m *migration) flatten(prefix string, v map[string]any) {
	for k, val := range v {
		if sub, ok := val.(map[string]any); ok {
			m.flatten(prefix+k+".", sub)
			continue
		}
		m.old[prefix+k] = val
	}
}

// take returns a setting as text and marks it as dealt with. Unset and empty are
// the same: nothing to carry over.
func (m *migration) take(key string) string {
	v, ok := m.old[key]
	delete(m.old, key)
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// refuse lists settings with no equivalent, when they are set to anything but
// what the old tool did by itself.
func (m *migration) refuse(key, byDefault, reason string) {
	if v := m.take(key); v != "" && v != byDefault && v != "[]" {
		m.note(key, reason)
	}
}

// languages are the ecosystems the old tools had commands for.
var languages = []string{"node", "python", "go", "rust", "ruby", "jvm"}

// dropJobs removes jobs by name test and reports how many went.
func (m *migration) dropJobs(match func(config.Job) bool) {
	m.cfg.Jobs = slices.DeleteFunc(m.cfg.Jobs, match)
}

// languageJobs names the generated jobs of one kind that belong to a language.
func (m *migration) languageJobs(kind string) map[string]bool {
	out := map[string]bool{}
	for _, p := range m.det.Packages {
		if !slices.Contains(languages, p.Ecosystem) {
			continue
		}
		for _, c := range p.Checks {
			if c.Kind == kind {
				out[c.Name] = true
			}
		}
	}
	return out
}

// command replaces what detection chose for a kind with the command the project
// had written down, which ran at the project root.
func (m *migration) command(kind, run, install string) {
	names := m.languageJobs(kind)
	job := config.Job{Name: kind, Kind: kind, Tiers: []string{"pre-push", "full"}, Run: run, Install: install, Image: "base", Network: "none"}
	for _, j := range m.cfg.Jobs {
		if names[j.Name] {
			job.Image, job.Services = j.Image, j.Services
			break
		}
	}
	if kind == detect.KindAudit {
		job.Network = "registry"
	}
	m.dropJobs(func(j config.Job) bool { return names[j.Name] || j.Name == kind })
	m.cfg.Jobs = append(m.cfg.Jobs, job)
}

func (m *migration) commands(install, test, lint, audit string) {
	if test != "" {
		m.command(detect.KindTest, test, install)
	}
	if lint != "" {
		m.command(detect.KindLint, lint, install)
	}
	if audit != "" {
		m.command(detect.KindAudit, audit, install)
	}
	if install != "" && test == "" && lint == "" && audit == "" {
		names := m.languageJobs(detect.KindTest)
		for i := range m.cfg.Jobs {
			if names[m.cfg.Jobs[i].Name] {
				m.cfg.Jobs[i].Install = install
			}
		}
	}
}

const (
	noImagePolicy = "local-ci pins images by digest instead; there is no signature check or mirror setting"
	noSocket      = "local-ci never mounts a container runtime socket"
	noDotenv      = "declare each name under secrets: with from: dotenv and list it on the job that needs it"
)

func (m *migration) probaci() error {
	delete(m.old, "version")
	m.commands(m.take("project.install_cmd"), m.take("project.test_cmd"), m.take("project.lint_cmd"), m.take("project.audit_cmd"))
	m.refuse("project.languages", "", "local-ci always detects the languages; edit the jobs instead")
	m.refuse("members", "", "each project has its own .local-ci.yml; pass their paths to `local-ci run`")

	if m.take("docker.enabled") == "false" {
		m.cfg.Runner.Isolation = "host"
	}
	switch b := m.take("docker.backend"); b {
	case "docker", "podman":
		m.cfg.Runner.Runtime = b
	case "rootless":
		m.cfg.Runner.Runtime = "docker"
		m.note("docker.backend", "local-ci uses whatever daemon the docker command reaches; point the docker context at the rootless one")
	}
	m.cfg.Runner.CPUs = first(m.take("docker.resources.cpus"), m.cfg.Runner.CPUs)
	if mem := m.take("docker.resources.memory"); mem != "" {
		m.cfg.Runner.Memory = mem
	}
	m.refuse("docker.resources.pids_limit", "512", "the limit is fixed at 1024 processes per job")
	m.refuse("docker.pull", "missing", "an image pinned by digest is pulled once and never changes")
	m.refuse("docker.network", "", "set network: none, registry or open on each job")
	m.refuse("docker.allow_socket_mount", "false", noSocket)
	m.refuse("security.verify_images", "advisory", noImagePolicy)
	for _, k := range []string{"allow_unsigned", "registry_mirror", "cosign_identity", "cosign_issuer"} {
		m.refuse("security."+k, "", noImagePolicy)
	}
	m.refuse("secrets_file", ".probaci/secrets", noDotenv)
	m.refuse("env_file", ".env", noDotenv)
	m.refuse("tui.theme", "auto", "the terminal view follows the terminal's colours")

	for _, key := range m.keys("platforms.") {
		name, field, _ := strings.Cut(strings.TrimPrefix(key, "platforms."), ".")
		switch v := m.take(key); {
		case field == "enabled" && v == "false":
			m.dropJobs(func(j config.Job) bool { return j.Name == "workflow-lint-"+name })
		case field == "base_url" && v != "":
			m.note(key, "local-ci reads GitHub only")
		case field == "token_env" && v != "" && v != "GITLAB_TOKEN":
			m.note(key, "local-ci reads GitHub only, with GITHUB_TOKEN or gh")
		case field != "enabled" && field != "base_url" && field != "token_env":
			m.note(key, "local-ci has no such setting")
		}
	}
	for _, key := range m.keys("tools.") {
		m.take(key)
		m.note(key, "set the image under images: and the command in the job's run:")
	}
	return m.stages()
}

func (m *migration) keys(prefix string) []string {
	var out []string
	for k := range m.old {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (m *migration) stages() error {
	list, ok := m.old["stages"].([]any)
	delete(m.old, "stages")
	if !ok {
		return nil
	}
	for i, s := range list {
		st, ok := s.(map[string]any)
		name, _ := st["name"].(string)
		if !ok || name == "" {
			return fmt.Errorf("stages[%d] has no name", i)
		}
		if o, ok := st["options"].(map[string]any); ok && len(o) > 0 {
			m.note("stages."+name+".options", "write the options into the job's run: command")
		}
		on, _ := st["enabled"].(bool)
		m.stage(name, on)
	}
	return nil
}

// stage carries one stage's switch over. A stage that is on needs its job; one
// that is off must not run.
func (m *migration) stage(name string, on bool) {
	drop := func(match func(config.Job) bool) {
		if !on {
			m.dropJobs(match)
		}
	}
	needs := func(job, why string) {
		if on && !slices.ContainsFunc(m.cfg.Jobs, func(j config.Job) bool { return j.Name == job }) {
			m.note("stages."+name, why)
		}
	}
	switch name {
	case "detect": // always happens
	case "workflow-lint":
		drop(func(j config.Job) bool { return strings.HasPrefix(j.Name, "workflow-lint-") })
	case "secrets":
		if !on {
			m.note("stages.secrets", "the secret scan always runs")
		}
	case "versions", "yaml-lint", "commitlint":
		drop(func(j config.Job) bool { return j.Name == name })
		needs(name, map[string]string{
			"versions":   "there is no workflow with a version to compare",
			"yaml-lint":  "add a yamllint configuration, then a job that runs `yamllint -f parsable .`",
			"commitlint": "add a commitlint configuration, then a job with builtin: commitlint",
		}[name])
	case "lint", "audit":
		names := m.languageJobs(name)
		drop(func(j config.Job) bool { return names[j.Name] || j.Name == name })
	case "clean-clone":
		if on {
			m.note("stages.clean-clone", "run `local-ci run --committed`, which tests the last commit with every job")
		}
	case "sast":
		drop(func(j config.Job) bool { return j.Kind == detect.KindSAST })
		needs("sast", "write your own rules in .semgrep.yml, then add a sast job; local-ci ships none")
	case "dockerfile-lint":
		drop(func(j config.Job) bool { return strings.Contains(j.Name, "hadolint:") })
	case "container-scan":
		drop(func(j config.Job) bool { return j.Kind == detect.KindImageScan })
	case "workflow-run":
		drop(func(j config.Job) bool { return strings.HasPrefix(j.Name, "gha:") })
	default:
		m.note("stages."+name, "local-ci has no such stage")
	}
}

// legacyStages are the shell tool's stage names.
var legacyStages = map[string]string{"actionlint": "workflow-lint", "act": "workflow-run"}

func (m *migration) legacy() error {
	m.commands(m.take("install_cmd"), m.take("test_cmd"), m.take("lint_cmd"), m.take("audit_cmd"))
	m.refuse("remote_url", "", "the repository's own remote is used")
	m.refuse("secrets_file", "", noDotenv)
	m.refuse("env_file", "", noDotenv)
	list, ok := m.old["stages"].([]any)
	delete(m.old, "stages")
	if !ok || len(list) == 0 {
		return nil
	}
	on := map[string]bool{}
	for _, s := range list {
		name := fmt.Sprint(s)
		if to := legacyStages[name]; to != "" {
			name = to
		}
		on[name] = true
	}
	// The list is the whole pipeline: what it leaves out did not run.
	for _, name := range []string{"workflow-lint", "secrets", "versions", "lint", "clean-clone", "audit", "sast", "dockerfile-lint", "yaml-lint", "container-scan", "commitlint", "workflow-run"} {
		m.stage(name, on[name])
		delete(on, name)
	}
	for name := range on {
		m.stage(name, true)
	}
	return nil
}

func (m *migration) flowforge() error {
	r := &m.cfg.Runner
	if n := m.take("max_concurrent"); n != "" {
		v, err := strconv.Atoi(n)
		if err != nil || v < 1 {
			return fmt.Errorf("max_concurrent is %q, not a number of jobs", n)
		}
		r.Parallel = v
	}
	r.CPUs = first(m.take("cpu_limit"), r.CPUs)
	r.Memory = first(m.take("memory_limit"), r.Memory)
	if s := m.take("timeout_seconds"); s != "" {
		if _, err := strconv.Atoi(s); err != nil {
			return fmt.Errorf("timeout_seconds is %q, not a number", s)
		}
		r.Timeout = s + "s"
	}
	if img := m.take("runner_image"); img != "" {
		if m.cfg.Images == nil {
			m.cfg.Images = map[string]string{}
		}
		m.cfg.Images["base"] = img
	}
	closed := m.take("network") == "none"
	if m.take("profile") == "hardened" && m.take("allow_network") != "true" {
		closed = true
	}
	delete(m.old, "allow_network")
	if closed {
		for i := range m.cfg.Jobs {
			if strings.HasPrefix(m.cfg.Jobs[i].Name, "gha:") {
				m.cfg.Jobs[i].Network = "none"
			}
		}
	}
	m.refuse("vcs_type", "github", "local-ci detects the version-control system")
	m.refuse("sandbox", "runc", "local-ci uses the container runtime's own default; choose gVisor or Kata there")
	m.refuse("pids_limit", "512", "the limit is fixed at 1024 processes per job")
	m.refuse("state_dir", ".flowforge", "runs are kept in .local-ci/runs")
	m.refuse("workspace", "", "pass the project's path to the command")
	m.refuse("refresh_hz", "10", "the terminal view updates when something happens")
	m.refuse("json_output", "false", "pass --json")
	return nil
}

func first(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

var tomlLine = regexp.MustCompile(`^([A-Za-z0-9_.-]+)\s*=\s*(.+)$`)

// readTOML reads the flat tables of plain values that flowforge.toml is made of.
// Anything else is an error rather than a setting that goes missing.
func readTOML(raw []byte) (map[string]any, error) {
	out := map[string]any{}
	prefix := ""
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if t, _, _ := strings.Cut(line, "#"); strings.HasPrefix(t, "[") {
			t = strings.TrimSpace(t)
			if !strings.HasSuffix(t, "]") || strings.HasPrefix(t, "[[") {
				return nil, fmt.Errorf("line %d: %q is not understood", n, line)
			}
			prefix = strings.TrimSpace(t[1:len(t)-1]) + "."
			continue
		}
		kv := tomlLine.FindStringSubmatch(line)
		if kv == nil {
			return nil, fmt.Errorf("line %d: %q is not understood", n, line)
		}
		v, err := tomlValue(kv[2])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		out[prefix+kv[1]] = v
	}
	return out, sc.Err()
}

func tomlValue(s string) (string, error) {
	switch s[0] {
	case '"':
		q, err := strconv.QuotedPrefix(s)
		if err != nil || !onlyComment(s[len(q):]) {
			return "", fmt.Errorf("%s is not a plain string", s)
		}
		return strconv.Unquote(q)
	case '\'':
		v, rest, ok := strings.Cut(s[1:], "'")
		if !ok || !onlyComment(rest) {
			return "", fmt.Errorf("%s is not a plain string", s)
		}
		return v, nil
	}
	v, _, _ := strings.Cut(s, "#")
	v = strings.TrimSpace(v)
	if _, err := strconv.ParseFloat(strings.ReplaceAll(v, "_", ""), 64); err == nil {
		return strings.ReplaceAll(v, "_", ""), nil
	}
	if v == "true" || v == "false" {
		return v, nil
	}
	return "", fmt.Errorf("%s is not a string, a number, true or false", v)
}

func onlyComment(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || strings.HasPrefix(s, "#")
}
