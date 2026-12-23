// Package migrate turns the configuration of the tools local-ci replaced
// (probaci 0.1, its shell predecessor and FlowForge) into a .local-ci.yml. What has
// no equivalent is listed, never dropped in silence.
package migrate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/ghimport"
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
	m := &migration{dir: filepath.Dir(file), det: det, cfg: cfg, old: map[string]any{}}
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
	m.others(filepath.Dir(file), filepath.Base(file))
	for key := range m.old { // whatever nothing above asked for
		m.note(key, "local-ci has no such setting")
	}
	sort.Slice(m.notes, func(i, j int) bool { return m.notes[i].Key < m.notes[j].Key })
	return m.notes, nil
}

type migration struct {
	dir   string // where the old file is
	det   *detect.Result
	cfg   *config.Config
	old   map[string]any // dotted key to value; a key is deleted once it is dealt with
	notes []Unmapped
}

// others lists the old files beside the one that is read.
func (m *migration) others(dir, read string) {
	for _, f := range Files {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil && f != read {
			m.note(f, "only "+read+" was read; run `local-ci config migrate "+f+" --force` to use this one instead")
		}
	}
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

func (m *migration) commands(prefix string) {
	install, test, lint, audit := m.take(prefix+"install_cmd"), m.take(prefix+"test_cmd"), m.take(prefix+"lint_cmd"), m.take(prefix+"audit_cmd")
	if test != "" {
		m.command(detect.KindTest, test, install)
		why := "it runs as it was written, so its tests are not counted; have it write a JUnit report and name that under junit:"
		if m.cfg.Coverage != nil {
			// Nothing says the command writes the report the generated job wrote.
			m.cfg.Coverage = nil
			m.dropJobs(func(j config.Job) bool { return j.Builtin == "coverage" })
			why += "; the coverage check is left out until it writes a coverage report"
		}
		m.note(prefix+"test_cmd", why)
	}
	if lint != "" {
		m.command(detect.KindLint, lint, install)
	}
	if audit != "" {
		m.command(detect.KindAudit, audit, install)
	}
	if install == "" || test != "" {
		return
	}
	used := lint != "" || audit != ""
	names := m.languageJobs(detect.KindTest)
	for i := range m.cfg.Jobs {
		if names[m.cfg.Jobs[i].Name] {
			m.cfg.Jobs[i].Install = install
			used = true
		}
	}
	if !used {
		m.note(prefix+"install_cmd", "no job needs it; set install: on the one that does")
	}
}

const noDotenv = "declare each name under secrets: with from: dotenv and list it on the job that needs it"

func (m *migration) probaci() error {
	m.refuse("version", "1", "only version 1 is known; check the result with care")
	m.commands("project.")
	m.refuse("project.languages", "", "local-ci always detects the languages; edit the jobs instead")
	m.refuse("members", "", "each project has its own .local-ci.yml; pass their paths to `local-ci run`")

	if m.take("docker.enabled") == "false" {
		m.cfg.Runner.Isolation = "host"
		m.note("docker.enabled", "it skipped what needs a container; now every job runs on this machine, with no sandbox around it")
	}
	switch b := m.take("docker.backend"); b {
	case "docker", "podman":
		m.cfg.Runner.Runtime = b
	case "rootless":
		m.cfg.Runner.Runtime = "docker"
		m.note("docker.backend", "local-ci uses whatever daemon the docker command reaches; point the docker context at the rootless one")
	case "", "auto":
	default:
		m.note("docker.backend", "local-ci knows docker, podman and nerdctl; set runner.runtime")
	}
	m.cfg.Runner.CPUs = first(m.take("docker.resources.cpus"), m.cfg.Runner.CPUs)
	m.memory("docker.resources.memory")
	m.pids("docker.resources.pids_limit")
	switch p := m.take("docker.pull"); p {
	case "always", "missing", "never":
		m.cfg.Runner.Pull = p
	case "":
	default:
		m.note("docker.pull", "runner.pull can be missing, always or never")
	}
	m.refuse("docker.network", "", "set network: none, registry or open on each job, or --network for one run")
	if m.take("docker.allow_socket_mount") == "true" {
		m.cfg.Runner.AllowSocket = true
		m.note("docker.allow_socket_mount", "it is allowed again, but no job has the socket yet; set socket: true on the one that needs it, which can then control this machine")
	}
	m.images()
	m.valuesFile("secrets_file", ".probaci/secrets")
	m.valuesFile("env_file", ".env")
	m.refuse("tui.theme", "auto", "it is your own setting now, not the project's: tui.theme in the file `local-ci config edit` opens")

	for _, key := range m.keys("platforms.") {
		name, field, _ := strings.Cut(strings.TrimPrefix(key, "platforms."), ".")
		switch v := m.take(key); {
		case !slices.Contains([]string{"github", "gitlab", "bitbucket", "gitea", "azure"}, name):
			m.note(key, "local-ci has no such setting")
		case field == "enabled":
			if v == "false" { // probaci 0.1 never read this, and checked the platform's files
				m.note(key, "the platform's CI files are still checked; remove the workflow-lint-"+name+" job to stop that")
			}
		case field == "base_url":
			if v != "" {
				m.note(key, "local-ci takes the server from the git remote")
			}
		case field == "token_env":
			if v != "" && (name != "gitlab" || v != "GITLAB_TOKEN") {
				m.note(key, "local-ci reads GitHub with GITHUB_TOKEN or gh, and GitLab with GITLAB_TOKEN")
			}
		default:
			m.note(key, "local-ci has no such setting")
		}
	}
	for _, key := range m.keys("tools.") {
		m.take(key)
		m.note(key, "set the image under images: and the command in the job's run:")
	}
	return m.stages()
}

// valuesFile lists a file the old tool took values from, and masked, when the
// project has one or names another than the usual.
func (m *migration) valuesFile(key, usual string) {
	name := first(m.take(key), usual)
	if _, err := os.Stat(filepath.Join(m.dir, name)); name != usual || err == nil {
		m.note(key, noDotenv+"; local-ci does not know the values in "+name+", so it does not mask them by itself")
	}
}

var memoryRe = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?) ?([kmgt]?)i?b?$`)

// memory carries over a limit written in any way docker takes: 512M, 1.5g, 2gb, or bytes.
func (m *migration) memory(key string) {
	old := m.take(key)
	if old == "" {
		return
	}
	p := memoryRe.FindStringSubmatch(strings.ToLower(old))
	size := math.Inf(1)
	if p != nil {
		n, _ := strconv.ParseFloat(p[1], 64)
		size = math.Ceil(n * map[string]float64{"": 1.0 / 1024, "k": 1, "m": 1 << 10, "g": 1 << 20, "t": 1 << 30}[p[2]])
	}
	if size > 1<<40 { // a pebibyte
		m.note(key, fmt.Sprintf("%q is not an amount of memory; set runner.memory", old))
		return
	}
	kib := int64(size)
	switch {
	case kib == 0: // no limit
		m.note(key, "local-ci always sets a limit; set runner.memory")
	case kib%(1<<20) == 0:
		m.cfg.Runner.Memory = fmt.Sprintf("%dg", kib>>20)
	case kib%(1<<10) == 0:
		m.cfg.Runner.Memory = fmt.Sprintf("%dm", kib>>10)
	default:
		m.cfg.Runner.Memory = fmt.Sprintf("%dk", kib)
	}
}

// pids carries over the process limit, where local-ci can hold a job to it.
func (m *migration) pids(key string) {
	old := m.take(key)
	if old == "" || old == "0" {
		return
	}
	n, err := strconv.Atoi(old)
	if err != nil || n < 16 || n > 65536 {
		m.note(key, "local-ci takes a limit from 16 to 65536; set runner.pids")
		return
	}
	m.cfg.Runner.PIDs = n
}

// images carries over which images may be used and where they come from.
func (m *migration) images() {
	r := &m.cfg.Runner
	if mirror := strings.TrimRight(m.take("security.registry_mirror"), "/"); mirror != "" {
		if strings.Contains(mirror, "://") {
			m.note("security.registry_mirror", "it is a host with an optional path, not an address; set runner.registry_mirror")
		} else {
			r.Mirror = mirror
		}
	}
	// The old tool took an entry as the beginning of any name; here it ends at a slash.
	list, _ := m.old["security.allow_unsigned"].([]any)
	delete(m.old, "security.allow_unsigned")
	for _, v := range list {
		r.AllowUnpinned = append(r.AllowUnpinned, fmt.Sprint(v))
	}
	strict := m.take("security.verify_images") == "strict"
	if strict {
		r.Unpinned = "refuse"
		if err := m.cfg.CheckPinned(); err != nil {
			r.Unpinned = ""
			m.note("security.verify_images", err.Error()+"; then set runner.unpinned_images: refuse")
		}
	}
	who, issuer := m.take("security.cosign_identity"), m.take("security.cosign_issuer")
	switch {
	case who == "": // the issuer alone did nothing
	case issuer == "":
		m.note("security.cosign_identity", "cosign needs the issuer as well; set both under runner.image_signer")
	case !strict:
		r.Signer = &config.ImageSigner{Identity: who, Issuer: issuer, Advice: true}
	default:
		r.Signer = &config.ImageSigner{Identity: who, Issuer: issuer}
	}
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

// allStages are the stages of the old tools, in the order they ran.
var allStages = []string{"workflow-lint", "secrets", "versions", "lint", "clean-clone", "audit", "sast", "dockerfile-lint", "yaml-lint", "container-scan", "commitlint", "workflow-run"}

func (m *migration) stages() error {
	v, ok := m.old["stages"]
	delete(m.old, "stages")
	if !ok || v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		return fmt.Errorf("stages is not a list")
	}
	seen := map[string]bool{}
	for i, s := range list {
		st, ok := s.(map[string]any)
		name, _ := st["name"].(string)
		if !ok || name == "" {
			return fmt.Errorf("stages[%d] has no name", i)
		}
		for _, k := range slices.Sorted(maps.Keys(st)) {
			switch o, isMap := st[k].(map[string]any); {
			case k == "name" || k == "enabled" || k == "options" && (st[k] == nil || isMap && len(o) == 0):
			case k == "options":
				m.note("stages."+name+".options", "write the options into the job's run: command")
			default:
				m.note("stages."+name+"."+k, "local-ci has no such setting")
			}
		}
		on, isBool := st["enabled"].(bool)
		if !isBool && st["enabled"] != nil {
			return fmt.Errorf("stages[%d].enabled is not true or false", i)
		}
		seen[name] = true
		m.stage(name, on)
	}
	// The list is the whole pipeline: what it leaves out did not run.
	for _, name := range allStages {
		if len(list) > 0 && !seen[name] {
			m.stage(name, false)
		}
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
	needs := func(match func(config.Job) bool, why string) {
		if on && !slices.ContainsFunc(m.cfg.Jobs, match) {
			m.note("stages."+name, why)
		}
	}
	switch name {
	case "detect": // always happens
	case "workflow-lint":
		lint := func(j config.Job) bool { return strings.HasPrefix(j.Name, "workflow-lint-") }
		drop(lint)
		needs(lint, "there are no CI files to check")
	case "secrets":
		if !on {
			m.note("stages.secrets", "the secret scan always runs")
		}
	case "versions", "yaml-lint", "commitlint":
		named := func(j config.Job) bool { return j.Name == name }
		drop(named)
		needs(named, map[string]string{
			"versions":   "there is no workflow with a version to compare",
			"yaml-lint":  "add a yamllint configuration, then a job that runs `yamllint -f parsable .`",
			"commitlint": "add a commitlint configuration, then a job with builtin: commitlint",
		}[name])
	case "lint", "audit":
		names := m.languageJobs(name)
		own := func(j config.Job) bool { return names[j.Name] || j.Name == name }
		drop(own)
		needs(own, "local-ci found nothing it can "+name+" by itself; add a job with your command")
	case "clean-clone":
		if !on {
			m.note("stages.clean-clone", "it was off, and it was the stage that ran the tests; local-ci runs them, so remove the test job if you do not want that")
		} else {
			m.note("stages.clean-clone", "run `local-ci run --committed`, which tests the last commit with every job")
		}
	case "sast":
		sast := func(j config.Job) bool { return j.Kind == detect.KindSAST }
		drop(sast)
		needs(sast, "the sast-registry job fetches Semgrep's p/default rules on each run, without telemetry; the old stage used the rules it calls auto, which need it")
		if on && !slices.ContainsFunc(m.cfg.Jobs, sast) {
			m.cfg.AddExtra("semgrep-registry")
		}
	case "dockerfile-lint":
		lint := func(j config.Job) bool { return strings.Contains(j.Name, "hadolint:") && !imported(j) }
		drop(lint)
		needs(lint, "there is no Dockerfile")
	case "container-scan":
		scan := func(j config.Job) bool { return j.Kind == detect.KindImageScan }
		drop(scan)
		if on && !slices.ContainsFunc(m.cfg.Jobs, scan) {
			m.cfg.AddExtra("fs-scan")
		}
	case "workflow-run":
		drop(imported)
		needs(imported, "no GitHub workflow has a job local-ci can run")
	default:
		m.note("stages."+name, "local-ci has no such stage")
	}
}

// legacyStages are the shell tool's stage names.
var legacyStages = map[string]string{"actionlint": "workflow-lint", "act": "workflow-run"}

func (m *migration) legacy() error {
	m.commands("")
	m.refuse("remote_url", "", "the repository's own remote is used")
	m.refuse("secrets_file", "", noDotenv)
	m.refuse("env_file", "", noDotenv)
	v := m.old["stages"]
	delete(m.old, "stages")
	list, ok := v.([]any)
	if !ok && v != nil {
		return fmt.Errorf("stages is not a list")
	}
	if len(list) == 0 {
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
	for _, name := range allStages {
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
	m.memory("memory_limit")
	if s := m.take("timeout_seconds"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return fmt.Errorf("timeout_seconds is %q, not a number of seconds", s)
		}
		r.Timeout = s + "s"
		for i := range m.cfg.Jobs { // it was also the most a workflow's job could ask for
			if d, err := time.ParseDuration(m.cfg.Jobs[i].Timeout); err == nil && d > time.Duration(n)*time.Second {
				m.cfg.Jobs[i].Timeout = r.Timeout
			}
		}
	}
	if img := m.take("runner_image"); img != "" {
		if m.cfg.Images == nil {
			m.cfg.Images = map[string]string{}
		}
		m.cfg.Images["base"] = img
		if slices.ContainsFunc(m.cfg.Jobs, func(j config.Job) bool { return imported(j) && j.Image != "base" }) {
			m.note("runner_image", "it is images.base, which a workflow's job uses unless it sets up a language; set image: base on the others if they need it")
		}
	}
	network, profile, allow := m.take("network"), m.take("profile"), m.take("allow_network")
	closed := network == "none" || profile == "hardened" && allow != "true"
	for i := range m.cfg.Jobs {
		j := &m.cfg.Jobs[i]
		if !imported(*j) {
			continue
		}
		if closed {
			j.Network = "none"
		}
		j.Run = `export FLOWFORGE_ARTIFACTS="$LOCAL_CI_OUT"` + "\n" + j.Run // for the scripts a step starts too
	}
	if !closed && network+allow != "" && slices.ContainsFunc(m.cfg.Jobs, func(j config.Job) bool { return imported(j) && j.Network != "open" }) {
		m.note("network", "a workflow's job reaches the package registries only; set network: open on one that needs more")
	}
	if !slices.Contains([]string{"", "standard", "hardened"}, profile) {
		m.note("profile", "local-ci has no such profile; set network: and isolation: yourself")
	}
	const personal = "it is your own setting now, not the project's: "
	m.refuse("vcs_type", "github", personal+"vcs in the file `local-ci config edit` opens")
	switch s := m.take("sandbox"); s {
	case "", "runc":
	case "gvisor":
		r.OCIRuntime = "runsc"
	case "kata":
		r.OCIRuntime = "kata-runtime"
	default:
		r.OCIRuntime = s
	}
	m.pids("pids_limit")
	m.refuse("state_dir", ".flowforge", personal+"state_dir, or LOCAL_CI_STATE_DIR")
	m.refuse("workspace", "", "pass the project's path to the command, or set LOCAL_CI_PROJECTS")
	m.refuse("refresh_hz", "10", personal+"tui.refresh_hz")
	m.refuse("json_output", "false", "pass --json")
	return nil
}

// imported reports whether a job comes from a workflow.
func imported(j config.Job) bool { return ghimport.Imported(j.Name) }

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
