// Package config reads, validates, generates and hashes .probaci.yml.
//
// The file is the only place tiers, guardrails and spending limits can be changed.
// There is deliberately no command-line flag for any of them, and the file is
// itself a protected path, so an agent cannot relax a check without a diff a human
// has to approve.
package config

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/personal"
	"github.com/simtabi/probaci/src/internal/version"
)

// FileName is the config file looked up at the project root.
const FileName = ".probaci.yml"

// OldFileName is what the file was called when the program was local-ci. It is not
// read, except by the guardrails in commits from that time.
const OldFileName = ".local-ci.yml"

//go:embed schema/probaci.schema.json
var SchemaJSON []byte

// Config is the whole file. Field docs live in the JSON Schema, which is what
// editors and agents read.
type Config struct {
	Version    int                `yaml:"version" json:"version"`
	Project    string             `yaml:"project,omitempty" json:"project,omitempty"`
	Runner     Runner             `yaml:"runner,omitempty" json:"runner"`
	Tiers      map[string]Tier    `yaml:"tiers,omitempty" json:"tiers,omitempty"`
	Images     map[string]string  `yaml:"images,omitempty" json:"images,omitempty"`
	Jobs       []Job              `yaml:"jobs" json:"jobs"`
	Services   map[string]Service `yaml:"services,omitempty" json:"services,omitempty"`
	Secrets    map[string]Secret  `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	Guardrails Guardrails         `yaml:"guardrails,omitempty" json:"guardrails"`
	Coverage   *Coverage          `yaml:"coverage,omitempty" json:"coverage,omitempty"`
	AI         AI                 `yaml:"ai,omitempty" json:"ai"`
	VMs        map[string]VM      `yaml:"vms,omitempty" json:"vms,omitempty"`
	Matrix     []MatrixEntry      `yaml:"matrix,omitempty" json:"matrix,omitempty"`
	Remote     Remote             `yaml:"remote,omitempty" json:"remote"`
	Hooks      []Hook             `yaml:"hooks,omitempty" json:"hooks,omitempty"`
	Personal   *PersonalData      `yaml:"personal_data,omitempty" json:"personal_data,omitempty"`

	aiDeclared bool
	given      map[string]bool // the runner settings the file has
	frozen     string          // the hash before this machine's settings were applied
}

// RunnerGives reports whether the file sets this key of runner, and does not leave it
// to its default.
func (c *Config) RunnerGives(key string) bool { return c.given[key] }

// Freeze keeps the hash of the configuration as it is now, for records and statuses.
func (c *Config) Freeze() { c.frozen = c.Hash() }

// AIDeclared reports whether the file has an ai: section. The replay server, and
// the base-URL variables that point SDKs at it, exist only for such projects.
func (c *Config) AIDeclared() bool {
	return c.aiDeclared || c.AI.LocalModel != nil || c.AI.Eval != nil || c.AI.Goldens != nil
}

// PersonalData narrows what the personal-data builtin looks for, and where.
type PersonalData struct {
	Regions []string `yaml:"regions,omitempty" json:"regions,omitempty"` // EU or country codes; none means all
	Exclude []string `yaml:"exclude,omitempty" json:"exclude,omitempty"` // globs from the project root
}

// Runner sets the isolation defaults for every job.
type Runner struct {
	Isolation string `yaml:"isolation,omitempty" json:"isolation,omitempty"` // container | host | vm
	Runtime   string `yaml:"runtime,omitempty" json:"runtime,omitempty"`     // auto | docker | podman | nerdctl
	CPUs      string `yaml:"cpus,omitempty" json:"cpus,omitempty"`
	Memory    string `yaml:"memory,omitempty" json:"memory,omitempty"`
	Timeout   string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Registry  Hosts  `yaml:"registry_allowlist,omitempty" json:"registry_allowlist"`
	Parallel  int    `yaml:"parallel,omitempty" json:"parallel,omitempty"`
	Platform  string `yaml:"platform,omitempty" json:"platform,omitempty"`
	Workspace string `yaml:"workspace,omitempty" json:"workspace,omitempty"` // isolated | shared | checkout
	PIDs      int    `yaml:"pids,omitempty" json:"pids,omitempty"`           // processes per container
	// Mirror is a registry, with an optional path, that Docker Hub's images come from.
	Mirror string `yaml:"registry_mirror,omitempty" json:"registry_mirror,omitempty"`
	// Unpinned is what happens to an image without a digest: warn | refuse.
	Unpinned      string       `yaml:"unpinned_images,omitempty" json:"unpinned_images,omitempty"`
	AllowUnpinned []string     `yaml:"allow_unpinned,omitempty" json:"allow_unpinned,omitempty"` // names or name:tag
	Signer        *ImageSigner `yaml:"image_signer,omitempty" json:"image_signer,omitempty"`
	Pull          string       `yaml:"pull,omitempty" json:"pull,omitempty"`               // missing | always | never
	OCIRuntime    string       `yaml:"oci_runtime,omitempty" json:"oci_runtime,omitempty"` // what starts the containers: runsc (gVisor), kata-runtime
	Profile       string       `yaml:"profile,omitempty" json:"profile,omitempty"`         // standard | hardened
	AllowNetwork  bool         `yaml:"allow_network,omitempty" json:"allow_network,omitempty"`
	AppArmor      string       `yaml:"apparmor,omitempty" json:"apparmor,omitempty"` // a profile by name
	TmpNoExec     bool         `yaml:"tmp_noexec,omitempty" json:"tmp_noexec,omitempty"`
	MaxTimeout    string       `yaml:"max_timeout,omitempty" json:"max_timeout,omitempty"` // no job runs longer, whatever its own timeout
	Clean         bool         `yaml:"clean_leftovers,omitempty" json:"clean_leftovers,omitempty"`
	AllowSocket   bool         `yaml:"allow_socket_mount,omitempty" json:"allow_socket_mount,omitempty"`

	// Network stands in for every job's own, for one run. No file sets it.
	Network string `yaml:"-" json:"-"`
}

// ImageSigner is who must have signed every image a run uses, as cosign checks it.
type ImageSigner struct {
	Identity string `yaml:"identity" json:"identity"`
	Issuer   string `yaml:"issuer" json:"issuer"`
	Advice   bool   `yaml:"advice,omitempty" json:"advice,omitempty"` // a bad signature is a warning
}

// Tier holds a tier's wall-clock budget.
type Tier struct {
	Budget string `yaml:"budget,omitempty" json:"budget,omitempty"`
}

// Job is one check.
type Job struct {
	Name       string            `yaml:"name" json:"name"`
	Kind       string            `yaml:"kind" json:"kind"`
	Tiers      []string          `yaml:"tiers" json:"tiers"`
	Dir        string            `yaml:"dir,omitempty" json:"dir,omitempty"`
	Run        string            `yaml:"run,omitempty" json:"run,omitempty"`
	TIA        string            `yaml:"tia,omitempty" json:"tia,omitempty"` // in place of run under --tia: only the tests a change can break
	Builtin    string            `yaml:"builtin,omitempty" json:"builtin,omitempty"`
	Install    string            `yaml:"install,omitempty" json:"install,omitempty"`
	Image      string            `yaml:"image,omitempty" json:"image,omitempty"`
	Parser     string            `yaml:"parser,omitempty" json:"parser,omitempty"`
	JUnit      string            `yaml:"junit,omitempty" json:"junit,omitempty"`
	SARIF      string            `yaml:"sarif,omitempty" json:"sarif,omitempty"`
	Needs      []string          `yaml:"needs,omitempty" json:"needs,omitempty"`
	Paths      []string          `yaml:"paths,omitempty" json:"paths,omitempty"`
	AffectedBy []string          `yaml:"affected_by,omitempty" json:"affected_by,omitempty"`
	Timeout    string            `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Retries    int               `yaml:"retries,omitempty" json:"retries,omitempty"`
	Secrets    []string          `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	Services   []string          `yaml:"services,omitempty" json:"services,omitempty"`
	Network    string            `yaml:"network,omitempty" json:"network,omitempty"` // none | registry | open
	VM         string            `yaml:"vm,omitempty" json:"vm,omitempty"`
	Platform   string            `yaml:"platform,omitempty" json:"platform,omitempty"`
	Tool       string            `yaml:"tool,omitempty" json:"tool,omitempty"`
	Env        map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	Explain    string            `yaml:"explain,omitempty" json:"explain,omitempty"`
	Socket     bool              `yaml:"socket,omitempty" json:"socket,omitempty"` // the container runtime's socket, when runner.allow_socket_mount is on
}

// Hook does one thing at a moment of a run: a command, a message to a web address, or a
// report to the server the code is on.
type Hook struct {
	Name string `yaml:"name" json:"name"`
	At   string `yaml:"at" json:"at"`                         // before | job | after
	When string `yaml:"when,omitempty" json:"when,omitempty"` // always | pass | fail

	Run     string   `yaml:"run,omitempty" json:"run,omitempty"`
	Dir     string   `yaml:"dir,omitempty" json:"dir,omitempty"`
	Image   string   `yaml:"image,omitempty" json:"image,omitempty"`
	Network string   `yaml:"network,omitempty" json:"network,omitempty"` // none | registry
	Timeout string   `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Secrets []string `yaml:"secrets,omitempty" json:"secrets,omitempty"`

	Webhook string `yaml:"webhook,omitempty" json:"webhook,omitempty"` // an address, or secret:NAME
	Format  string `yaml:"format,omitempty" json:"format,omitempty"`   // json | slack | discord
	Sign    string `yaml:"sign,omitempty" json:"sign,omitempty"`       // the secret that signs the message

	Report string `yaml:"report,omitempty" json:"report,omitempty"` // status | comment | sange
	APIURL string `yaml:"api_url,omitempty" json:"api_url,omitempty"`

	Details bool `yaml:"details,omitempty" json:"details,omitempty"` // names files and messages of failures
}

// Sends reports whether the hook tells something to a place outside this machine's sandbox.
func (h Hook) Sends() bool { return h.Run == "" }

// SecretNames lists the secrets the hook uses.
func (h Hook) SecretNames() []string {
	names := slices.Clone(h.Secrets)
	if h.Sign != "" {
		names = append(names, h.Sign)
	}
	if n, ok := strings.CutPrefix(h.Webhook, "secret:"); ok {
		names = append(names, n)
	}
	return names
}

// Service is a backing container started for integration tests.
type Service struct {
	Image string            `yaml:"image" json:"image"`
	Env   map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	Port  int               `yaml:"port,omitempty" json:"port,omitempty"`
	Tmpfs string            `yaml:"tmpfs,omitempty" json:"tmpfs,omitempty"`
	// Ready is a command, without a shell, that succeeds in the container once the service answers.
	Ready []string `yaml:"ready,omitempty" json:"ready,omitempty"`
	// Platform is for an image that is made for one only, such as linux/amd64.
	Platform string `yaml:"platform,omitempty" json:"platform,omitempty"`
	// Command is what the image is started with, where its own default does not serve.
	Command []string `yaml:"command,omitempty" json:"command,omitempty"`
}

// Secret names where a value comes from; the value itself is never stored here.
type Secret struct {
	From string `yaml:"from" json:"from"` // env | dotenv | keychain | 1password | sops
	Ref  string `yaml:"ref,omitempty" json:"ref,omitempty"`
	File string `yaml:"file,omitempty" json:"file,omitempty"`
}

// Guardrails govern anti-gaming checks.
type Guardrails struct {
	Protected              []string `yaml:"protected,omitempty" json:"protected,omitempty"`
	ApprovalsFile          string   `yaml:"approvals_file,omitempty" json:"approvals_file,omitempty"`
	AgentIdentities        []string `yaml:"agent_identities,omitempty" json:"agent_identities,omitempty"`
	BaseBranch             string   `yaml:"base_branch,omitempty" json:"base_branch,omitempty"`
	MaxTestDrop            int      `yaml:"max_test_drop,omitempty" json:"max_test_drop"`
	RequireSignedApprovals bool     `yaml:"require_signed_approvals,omitempty" json:"require_signed_approvals,omitempty"`
	ExtraSkipMarkers       []string `yaml:"extra_skip_markers,omitempty" json:"extra_skip_markers,omitempty"`
	ExtraLintDisables      []string `yaml:"extra_lint_disables,omitempty" json:"extra_lint_disables,omitempty"`
}

// Coverage is the threshold the builtin coverage job enforces.
type Coverage struct {
	Min    float64 `yaml:"min" json:"min"`
	Report string  `yaml:"report,omitempty" json:"report,omitempty"`
	Format string  `yaml:"format,omitempty" json:"format,omitempty"` // go | lcov | cobertura
}

// AI governs paid model and API calls during tests.
type AI struct {
	Mode       string      `yaml:"mode,omitempty" json:"mode,omitempty"`     // offline | local | live
	Egress     string      `yaml:"egress,omitempty" json:"egress,omitempty"` // fail | block | warn
	PaidHosts  []string    `yaml:"paid_hosts,omitempty" json:"paid_hosts,omitempty"`
	Recordings string      `yaml:"recordings,omitempty" json:"recordings,omitempty"`
	Record     bool        `yaml:"record,omitempty" json:"record,omitempty"`
	LocalModel *LocalModel `yaml:"local_model,omitempty" json:"local_model,omitempty"`
	Eval       *Eval       `yaml:"eval,omitempty" json:"eval,omitempty"`
	Goldens    *Goldens    `yaml:"goldens,omitempty" json:"goldens,omitempty"`
}

// LocalModel points OpenAI-compatible SDKs at a local server.
type LocalModel struct {
	Backend string `yaml:"backend" json:"backend"` // ollama | llamacpp
	URL     string `yaml:"url,omitempty" json:"url,omitempty"`
	Model   string `yaml:"model" json:"model"`
}

// Eval is the opt-in job against a real API. Only a human edit of this protected
// file can enable it; no flag or environment variable can.
type Eval struct {
	Enabled         bool     `yaml:"enabled" json:"enabled"`
	Run             string   `yaml:"run" json:"run"`
	MaxUSD          float64  `yaml:"max_usd" json:"max_usd"`
	MaxRequests     int      `yaml:"max_requests" json:"max_requests"`
	Timeout         string   `yaml:"timeout" json:"timeout"`
	PricePerMTokIn  float64  `yaml:"price_per_mtok_in,omitempty" json:"price_per_mtok_in,omitempty"`
	PricePerMTokOut float64  `yaml:"price_per_mtok_out,omitempty" json:"price_per_mtok_out,omitempty"`
	Secrets         []string `yaml:"secrets,omitempty" json:"secrets,omitempty"`
}

// Goldens are prompt/output regression checks.
type Goldens struct {
	Outputs string `yaml:"outputs" json:"outputs"`
	Expect  string `yaml:"expect" json:"expect"`
	Schema  string `yaml:"schema,omitempty" json:"schema,omitempty"`
	Rubric  string `yaml:"rubric,omitempty" json:"rubric,omitempty"`
}

// VM is a virtual machine runner target.
type VM struct {
	Provider string `yaml:"provider" json:"provider"` // parallels | vmware | vagrant
	Name     string `yaml:"name" json:"name"`         // VM name, .vmx path, or Vagrant machine
	Snapshot string `yaml:"snapshot" json:"snapshot"`
	OS       string `yaml:"os" json:"os"`                       // linux | windows | macos
	SSH      string `yaml:"ssh,omitempty" json:"ssh,omitempty"` // user@host for vmware/vagrant exec
	Workdir  string `yaml:"workdir,omitempty" json:"workdir,omitempty"`
	Dir      string `yaml:"dir,omitempty" json:"dir,omitempty"` // Vagrantfile directory
}

// MatrixEntry expands full-tier jobs across platforms.
type MatrixEntry struct {
	Name     string   `yaml:"name" json:"name"`
	Platform string   `yaml:"platform,omitempty" json:"platform,omitempty"`
	VM       string   `yaml:"vm,omitempty" json:"vm,omitempty"`
	Kinds    []string `yaml:"kinds,omitempty" json:"kinds,omitempty"`
}

// Remote tunes the trimmed GitHub workflow.
type Remote struct {
	StatusContext string `yaml:"status_context,omitempty" json:"status_context,omitempty"`
	QuickTest     string `yaml:"quick_test,omitempty" json:"quick_test,omitempty"`
}

// Load reads and validates path. A missing or invalid file is a ConfigError.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, exitcode.New(exitcode.ConfigError, "read %s: %v (run `probaci init`)", path, err)
	}
	return Parse(raw, path)
}

// Parse validates raw YAML against the JSON Schema, then decodes it strictly.
func Parse(raw []byte, name string) (*Config, error) {
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, exitcode.New(exitcode.ConfigError, "%s: %v", name, err)
	}
	rest := yaml.NewDecoder(bytes.NewReader(raw))
	for n := 0; ; n++ {
		var one yaml.Node
		if err := rest.Decode(&one); errors.Is(err, io.EOF) {
			break
		} else if n == 0 || err == nil && len(one.Content) == 1 && one.Content[0].Tag == "!!null" {
			continue // the configuration, or nothing
		}
		return nil, exitcode.New(exitcode.ConfigError, "%s: there is a second document after ---, which nothing would read; keep one", name)
	}
	if err := ValidateDoc(toJSONCompatible(doc)); err != nil {
		return nil, exitcode.New(exitcode.ConfigError, "%s: %v", name, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, exitcode.New(exitcode.ConfigError, "%s: %v", name, err)
	}
	if err := c.check(); err != nil {
		return nil, exitcode.New(exitcode.ConfigError, "%s: %v", name, err)
	}
	if m, ok := doc.(map[string]any); ok {
		_, c.aiDeclared = m["ai"]
		runner, _ := m["runner"].(map[string]any)
		c.given = map[string]bool{}
		for k := range runner {
			c.given[k] = true
		}
	}
	c.ApplyDefaults()
	return &c, nil
}

// DefaultApprovalsFile is where people record approvals unless the config says otherwise.
const DefaultApprovalsFile = ".probaci/approvals.yml"

// compiledSchema is built once: the MCP server loads configs in parallel.
var compiledSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	s, err := jsonschema.UnmarshalJSON(bytes.NewReader(SchemaJSON))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("probaci.schema.json", s); err != nil {
		return nil, err
	}
	return c.Compile("probaci.schema.json")
})

// ValidateDoc validates a decoded document against the embedded schema.
func ValidateDoc(doc any) error {
	compiled, err := compiledSchema()
	if err != nil {
		return err
	}
	if err := compiled.Validate(doc); err != nil {
		var ve *jsonschema.ValidationError
		if ok := asValidation(err, &ve); ok {
			return fmt.Errorf("schema: %s", flatten(ve))
		}
		return err
	}
	return nil
}

func asValidation(err error, out **jsonschema.ValidationError) bool {
	return errors.As(err, out)
}

// flatten turns a nested validation error into "path: message; ..." lines an agent can act on.
func flatten(ve *jsonschema.ValidationError) string {
	var parts []string
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			loc := "/" + strings.Join(e.InstanceLocation, "/")
			parts = append(parts, loc+": "+e.ErrorKind.LocalizedString(message.NewPrinter(language.English)))
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	sort.Strings(parts)
	if len(parts) > 10 {
		parts = append(parts[:10], fmt.Sprintf("... and %d more", len(parts)-10))
	}
	return strings.Join(parts, "; ")
}

func toJSONCompatible(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = toJSONCompatible(val)
		}
		return x
	case map[any]any:
		m := map[string]any{}
		for k, val := range x {
			m[fmt.Sprint(k)] = toJSONCompatible(val)
		}
		return m
	case []any:
		for i := range x {
			x[i] = toJSONCompatible(x[i])
		}
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case uint64:
		return float64(x)
	}
	return v
}

var durRe = regexp.MustCompile(`^[0-9]+(ms|s|m|h)([0-9]+(s|m))?$`)

func (c *Config) check() error {
	if c.Version != version.SchemaVersion {
		return fmt.Errorf("version %d is not supported by this binary (supports %d)", c.Version, version.SchemaVersion)
	}
	if c.Personal != nil {
		for _, r := range c.Personal.Regions {
			if !personal.Known(r) {
				return fmt.Errorf("personal_data: unknown region %q (one of %s)", r, strings.Join(personal.Regions(), ", "))
			}
		}
	}
	seen := map[string]bool{}
	for _, j := range c.Jobs {
		if seen[j.Name] {
			return fmt.Errorf("jobs: duplicate name %q", j.Name)
		}
		seen[j.Name] = true
		if (j.Run == "") == (j.Builtin == "") {
			return fmt.Errorf("job %q: exactly one of run or builtin is required", j.Name)
		}
		if j.Socket && !c.Runner.AllowSocket {
			return fmt.Errorf("job %q: socket gives a job control of this machine and needs runner.allow_socket_mount: true", j.Name)
		}
		if j.Retries > 1 {
			return fmt.Errorf("job %q: retries is at most 1 (a flaky test is retried once and always reported)", j.Name)
		}
		for _, s := range j.Services {
			if _, ok := c.Services[s]; !ok {
				if _, ok := ServiceImages[s]; !ok {
					return fmt.Errorf("job %q: unknown service %q", j.Name, s)
				}
			}
		}
		for _, s := range j.Secrets {
			if _, ok := c.Secrets[s]; !ok {
				return fmt.Errorf("job %q: secret %q is not declared under secrets", j.Name, s)
			}
		}
		if j.VM != "" {
			if _, ok := c.VMs[j.VM]; !ok {
				return fmt.Errorf("job %q: unknown vm %q", j.Name, j.VM)
			}
		}
		if j.Timeout != "" && !durRe.MatchString(j.Timeout) {
			return fmt.Errorf("job %q: timeout %q is not a duration like 90s or 10m", j.Name, j.Timeout)
		}
		if !insideProject(j.Dir) {
			return fmt.Errorf("job %q: dir %q must be a path inside the project, relative to its root", j.Name, j.Dir)
		}
		if strings.HasPrefix(j.Image, "-") {
			return fmt.Errorf("job %q: image %q is not an image reference", j.Name, j.Image)
		}
	}
	if err := c.checkNeeds(); err != nil {
		return err
	}
	if err := c.checkHooks(); err != nil {
		return err
	}
	if err := c.checkRunner(); err != nil {
		return err
	}
	if ev := c.AI.Eval; ev != nil && ev.Enabled && (ev.PricePerMTokIn <= 0 || ev.PricePerMTokOut <= 0) {
		return errors.New("ai.eval: max_usd needs price_per_mtok_in and price_per_mtok_out, both above 0; without them every call counts as free and nothing stops the spending")
	}
	if c.Runner.Unpinned == "refuse" {
		if err := c.CheckPinned(); err != nil {
			return err
		}
	}
	for k, v := range c.Images {
		if strings.HasPrefix(v, "-") {
			return fmt.Errorf("images: %s %q is not an image reference", k, v)
		}
	}
	for k, sv := range c.Services {
		if strings.HasPrefix(sv.Image, "-") {
			return fmt.Errorf("services: %s image %q is not an image reference", k, sv.Image)
		}
	}
	return nil
}

// checkHooks refuses a hook that says nothing, or two things.
func (c *Config) checkHooks() error {
	seen := map[string]bool{}
	for _, h := range c.Hooks {
		does := 0
		for _, v := range []string{h.Run, h.Webhook, h.Report} {
			if v != "" {
				does++
			}
		}
		switch {
		case seen[h.Name]:
			return fmt.Errorf("hooks: duplicate name %q", h.Name)
		case does != 1:
			return fmt.Errorf("hook %q: exactly one of run, webhook or report is required", h.Name)
		case h.At == "before" && h.When != "":
			return fmt.Errorf("hook %q: before a run there is no result, so when has nothing to look at", h.Name)
		case h.At == "before" && h.Run != "" && len(h.Secrets) > 0:
			return fmt.Errorf("hook %q: a command before the run gets no secrets, as every job sees what it writes", h.Name)
		case h.Report != "" && h.At == "job":
			return fmt.Errorf("hook %q: report is for a whole run, so at is before or after", h.Name)
		case h.At == "before" && (h.Report == "comment" || h.Report == "sange"):
			return fmt.Errorf("hook %q: %s reports a result, so at is after", h.Name, h.Report)
		case h.Run == "" && (h.Dir != "" || h.Image != "" || h.Network != "" || h.Timeout != "" || len(h.Secrets) > 0):
			return fmt.Errorf("hook %q: dir, image, network, timeout and secrets belong to run", h.Name)
		case h.Webhook == "" && (h.Format != "" || h.Sign != ""):
			return fmt.Errorf("hook %q: format and sign belong to webhook", h.Name)
		case !insideProject(h.Dir):
			return fmt.Errorf("hook %q: dir %q must be a path inside the project, relative to its root", h.Name, h.Dir)
		case strings.HasPrefix(h.Image, "-"):
			return fmt.Errorf("hook %q: image %q is not an image reference", h.Name, h.Image)
		}
		seen[h.Name] = true
		if h.Webhook != "" && !strings.HasPrefix(h.Webhook, "secret:") {
			if err := CheckWebhook(h.Webhook); err != nil {
				return fmt.Errorf("hook %q: %w", h.Name, err)
			}
		}
		for _, s := range h.SecretNames() {
			if _, ok := c.Secrets[s]; !ok {
				return fmt.Errorf("hook %q: secret %q is not declared under secrets", h.Name, s)
			}
		}
	}
	return nil
}

// CheckWebhook refuses an address that would send a result in the clear. It does not
// repeat the address, which may hold a password.
func CheckWebhook(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return errors.New("webhook is not a web address, or it holds a password; name a secret with secret:NAME")
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme == "https" || u.Scheme == "http" && ip != nil && ip.IsLoopback() {
		return nil
	}
	return errors.New("webhook must start with https://; http:// is only for 127.0.0.1")
}

// checkRunner refuses an isolation that a job would not get, and times that leave a
// job none at all.
func (c *Config) checkRunner() error {
	times := map[string]string{"runner.timeout": c.Runner.Timeout, "runner.max_timeout": c.Runner.MaxTimeout}
	for name, t := range c.Tiers {
		times["tiers."+name+".budget"] = t.Budget
	}
	for _, j := range c.Jobs {
		times[fmt.Sprintf("job %q: timeout", j.Name)] = j.Timeout
		if c.Runner.Isolation == "vm" && j.Run != "" && j.VM == "" {
			return fmt.Errorf("job %q: runner.isolation is vm, so the job needs vm: with the name of one under vms; it would run in a container", j.Name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(times)) {
		if d, err := time.ParseDuration(times[name]); err == nil && d <= 0 {
			return fmt.Errorf("%s is %s, which leaves no time at all", name, times[name])
		}
	}
	return nil
}

// checkNeeds refuses needs that no order of the jobs can satisfy.
func (c *Config) checkNeeds() error {
	jobs := map[string]Job{}
	for _, j := range c.Jobs {
		jobs[j.Name] = j
	}
	for _, j := range c.Jobs {
		if j.Builtin != "" && len(j.Needs) > 0 {
			return fmt.Errorf("job %q: a builtin has its fixed place in a run and takes no needs", j.Name)
		}
		for _, n := range j.Needs {
			if other, ok := jobs[n]; !ok {
				return fmt.Errorf("job %q: needs unknown job %q", j.Name, n)
			} else if other.Builtin != "" {
				return fmt.Errorf("job %q: needs %q, a builtin; only jobs with run: can be needed", j.Name, n)
			}
		}
	}
	const open, done = 1, 2
	state := map[string]int{}
	var visit func(name string) error
	visit = func(name string) error {
		switch state[name] {
		case open:
			return fmt.Errorf("job %q: its needs lead back to itself", name)
		case done:
			return nil
		}
		state[name] = open
		for _, n := range jobs[name].Needs {
			if err := visit(n); err != nil {
				return err
			}
		}
		state[name] = done
		return nil
	}
	for _, j := range c.Jobs {
		if err := visit(j.Name); err != nil {
			return err
		}
	}
	return nil
}

// insideProject reports whether dir, as a job's package directory, stays inside
// the snapshot: relative, and never climbing above the root once cleaned.
func insideProject(dir string) bool {
	if dir == "" {
		return true
	}
	if filepath.IsAbs(dir) || filepath.VolumeName(dir) != "" || strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, `\`) || (len(dir) > 1 && dir[1] == ':') {
		return false
	}
	// A backslash is a separator on Windows guests, so treat it as one here too.
	d := path.Clean(strings.ReplaceAll(dir, `\`, "/"))
	return d != ".." && !strings.HasPrefix(d, "../")
}

// ApplyDefaults fills in what the file left out.
func (c *Config) ApplyDefaults() {
	if c.Runner.Isolation == "" {
		c.Runner.Isolation = "container"
	}
	if c.Runner.Runtime == "" {
		c.Runner.Runtime = "auto"
	}
	if c.Runner.CPUs == "" {
		c.Runner.CPUs = "2"
	}
	if c.Runner.Memory == "" {
		c.Runner.Memory = "4g"
	}
	if c.Runner.PIDs == 0 {
		c.Runner.PIDs = 1024
	}
	if c.Runner.Timeout == "" {
		c.Runner.Timeout = "15m"
	}
	if c.Runner.Workspace == "" {
		c.Runner.Workspace = "isolated"
	}
	if c.Runner.Parallel == 0 {
		c.Runner.Parallel = 2
	}
	if c.Runner.Registry == nil { // an empty list means that installs reach nothing
		c.Runner.Registry = c.ownRegistries()
	}
	if c.Tiers == nil {
		c.Tiers = map[string]Tier{}
	}
	for name, b := range map[string]string{"pre-commit": "30s", "pre-push": "10m", "full": "2h"} {
		if t := c.Tiers[name]; t.Budget == "" {
			t.Budget = b
			c.Tiers[name] = t
		}
	}
	c.Guardrails = c.Guardrails.WithDefaults()
	if c.AI.Mode == "" {
		c.AI.Mode = "offline"
	}
	if c.AI.Egress == "" {
		c.AI.Egress = "fail"
	}
	if len(c.AI.PaidHosts) == 0 {
		c.AI.PaidHosts = DefaultPaidHosts
	}
	if c.AI.Recordings == "" {
		c.AI.Recordings = ".probaci/recordings"
	}
	if c.Remote.StatusContext == "" {
		c.Remote.StatusContext = "probaci/pre-push"
	}
}

// WithDefaults fills in what the file left out.
func (g Guardrails) WithDefaults() Guardrails {
	if g.ApprovalsFile == "" {
		g.ApprovalsFile = DefaultApprovalsFile
	}
	if g.BaseBranch == "" {
		g.BaseBranch = "main"
	}
	g.Protected = mergeUnique(DefaultProtected, g.Protected)
	return g
}

// DefaultProtected is always protected, whatever the file says, so removing an
// entry from the list cannot unprotect the list.
var DefaultProtected = []string{
	FileName,
	".probaci/approvals.yml",
	".probaci/recordings/**",
	"**/*_test.go", "**/*.test.*", "**/*.spec.*", "**/test_*.py", "**/*_test.py", "**/tests/**", "**/test/**", "**/spec/**", "**/__tests__/**",
	"**/__snapshots__/**", "**/*.snap", "**/testdata/**",
	".golangci.yml", ".golangci.yaml", ".eslintrc*", "eslint.config.*", ".prettierrc*", ".prettierignore", ".eslintignore", "biome.json",
	"phpstan.neon*", "phpunit.xml*", "pint.json", ".php-cs-fixer*", "ruff.toml", ".ruff.toml", "pyproject.toml", "setup.cfg", ".coveragerc", "tox.ini", "pytest.ini", "mypy.ini",
	"jest.config.*", "vitest.config.*", ".rubocop.yml", "clippy.toml", "rustfmt.toml", ".swiftlint.yml", "analysis_options.yaml", ".credo.exs", ".tflint.hcl", ".hadolint.yaml",
	".pre-commit-config.yaml", "deny.toml", ".config/nextest.toml", "infection.json*", "noxfile.py", "tox.toml", "**/checkstyle*.xml", "**/spotbugs*.xml", "**/detekt*.yml",
	".gitleaks.toml", ".gitleaksignore", ".yamllint*", ".semgrep*", ".semgrep/**", "semgrep.y*ml", ".commitlintrc*", "commitlint.config.*", ".github/actionlint.yaml", "codecov.yml", ".github/workflows/**", "lefthook.yml", ".claude/settings.json", ".cursor/hooks.json",
}

// DefaultPaidHosts are API hosts that bill per call. Calls to them in a normal run
// fail the run unless ai.mode is live inside the eval job.
var DefaultPaidHosts = []string{
	"api.openai.com", "api.anthropic.com", "generativelanguage.googleapis.com", "aiplatform.googleapis.com",
	"api.cohere.ai", "api.cohere.com", "api.mistral.ai", "api.groq.com", "api.together.xyz", "api.fireworks.ai",
	"api.deepseek.com", "api.x.ai", "openrouter.ai", "api.perplexity.ai", "api.replicate.com", "api-inference.huggingface.co",
	"*.openai.azure.com", "bedrock-runtime.*.amazonaws.com", "api.elevenlabs.io", "api.stripe.com", "api.twilio.com", "api.sendgrid.com",
}

// DefaultRegistries is the egress allowlist for dependency installs. Every project gets
// these, and toolRegistries adds what its own jobs need.
var DefaultRegistries = []string{
	"registry.npmjs.org", "registry.yarnpkg.com", "repo.packagist.org", "packagist.org", "api.github.com", "codeload.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com",
	"pypi.org", "files.pythonhosted.org", "proxy.golang.org", "sum.golang.org", "vuln.go.dev", "storage.googleapis.com", "crates.io", "index.crates.io", "static.crates.io",
	"repo.maven.apache.org", "repo1.maven.org", "plugins.gradle.org", "services.gradle.org", "api.nuget.org", "rubygems.org", "index.rubygems.org", "pub.dev", "hex.pm", "repo.hex.pm",
	"registry.terraform.io", "releases.hashicorp.com", "deb.debian.org", "security.debian.org", "dl-cdn.alpinelinux.org", "osv.dev", "api.osv.dev", "mirror.gcr.io",
}

// toolRegistries are the hosts that only some projects need, by the program that asks them.
// A job that names the program opens them, so no other project's jobs can reach them.
var toolRegistries = map[string][]string{
	"bazelisk":    {"releases.bazel.build", "bcr.bazel.build", "mirror.bazel.build"},
	"bicep":       {"mcr.microsoft.com", "*.data.mcr.microsoft.com"}, // for the public modules
	"buf":         {"buf.build"},
	"cabal":       {"hackage.haskell.org"},
	"cargo":       {"static.rust-lang.org"},
	"clojure":     {"repo.clojars.org"},
	"cpanm":       {"cpanmetadb.plackperl.org", "cpan.metacpan.org", "www.cpan.org"},
	"deno":        {"deno.land", "jsr.io", "npm.jsr.io"},
	"julia":       {"pkg.julialang.org", "storage.julialang.net", "us-east.pkg.julialang.org", "us-west.pkg.julialang.org", "eu-central.pkg.julialang.org"},
	"kubeconform": {"raw.githubusercontent.com"},
	"mix":         {"builds.hex.pm"},
	"forge":       {"binaries.soliditylang.org", "raw.githubusercontent.com", "api.soldeer.xyz", "soldeer-revisions.s3.amazonaws.com"},
	"hererocks":   {"www.lua.org", "luarocks.github.io"},
	"luarocks":    {"luarocks.org"},
	"meson":       {"wrapdb.mesonbuild.com"},
	"nimble":      {"nim-lang.org", "raw.githubusercontent.com"},
	"opam":        {"opam.ocaml.org"},
	"pre-commit":  {"nodejs.org"}, // for hooks written in JavaScript
	"pwsh":        {"www.powershellgallery.com", "cdn.powershellgallery.com"},
	"Rscript":     {"p3m.dev", "rspm-sync.rstudio.com", "cloud.r-project.org"},
	"sbt":         {"repo.scala-sbt.org"},
	"tofu":        {"registry.opentofu.org"},
}

// ownRegistries is the allowlist of a project that names none.
func (c *Config) ownRegistries() []string {
	hosts := slices.Clone(DefaultRegistries)
	for _, tool := range slices.Sorted(maps.Keys(toolRegistries)) {
		word := regexp.MustCompile(`(?:^|[\s;&|(/])` + tool + `(?:$|[\s;&|)])`)
		if slices.ContainsFunc(c.Jobs, func(j Job) bool { return word.MatchString(j.Install + "\n" + j.Run) }) {
			hosts = append(hosts, toolRegistries[tool]...)
		}
	}
	return hosts
}

// ToolRegistry reports whether a host is on the list only because a job uses its tool.
func ToolRegistry(host string) bool {
	for _, hosts := range toolRegistries {
		if slices.Contains(hosts, host) {
			return true
		}
	}
	return false
}

func mergeUnique(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, a...), b...) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Hash is the sha256 of the effective config's canonical JSON. It goes into every
// run record and commit status, so a reviewer can tell two runs used the same rules.
func (c *Config) Hash() string {
	if c.frozen != "" {
		return c.frozen
	}
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// JobTimeout resolves a job's timeout.
func (c *Config) JobTimeout(j Job) time.Duration {
	s := j.Timeout
	if s == "" {
		s = c.Runner.Timeout
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		d = 15 * time.Minute
	}
	if most, err := time.ParseDuration(c.Runner.MaxTimeout); err == nil && most < d {
		return most
	}
	return d
}

// Hosts is a list that says something when it is empty, and nothing when it is absent.
type Hosts []string

// IsZero keeps an empty list in the YAML that is written.
func (h Hosts) IsZero() bool { return h == nil }

// JobPlatform is the platform a job's container runs as, "" for this machine's own.
func (c *Config) JobPlatform(j Job) string {
	if j.Platform == "" && j.VM == "" && j.Builtin == "" && c.Image(j) != ToolsImage { // that one is built for this machine only
		return c.Runner.Platform
	}
	return j.Platform
}

// JobNetwork is the network a job gets: none | registry | open. The hardened profile
// closes it for every job unless allow_network is set.
func (c *Config) JobNetwork(j Job) string {
	switch {
	case c.Runner.Network != "":
		return c.Runner.Network
	case c.Runner.Profile == "hardened" && !c.Runner.AllowNetwork:
		return "none"
	}
	return j.Network
}

// TierBudget is the wall-clock budget of a tier.
func (c *Config) TierBudget(tier string) time.Duration {
	d, err := time.ParseDuration(c.Tiers[tier].Budget)
	if err != nil {
		return 2 * time.Hour
	}
	return d
}

// Image resolves an image key or reference. The legacy tools image reference
// resolves to the locally built ToolsImage, so an older config never pulls it.
func (c *Config) Image(j Job) string {
	ref := j.Image
	if ref == "" {
		ref = "base"
	}
	if v, ok := c.Images[ref]; ok && v != "" {
		ref = v
	} else if v, ok := DefaultImages[ref]; ok && v != "" {
		ref = v
	}
	if ref == LegacyToolsImage {
		return ToolsImage
	}
	return ref
}

// Find locates the config at or above dir and returns (path, project root).
func Find(dir string) (string, string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	old := ""
	for d := abs; ; d = filepath.Dir(d) {
		p := filepath.Join(d, FileName)
		if _, err := os.Stat(p); err == nil {
			return p, d, nil
		}
		if _, err := os.Stat(filepath.Join(d, OldFileName)); err == nil && old == "" {
			old = filepath.Join(d, OldFileName)
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if old != "" {
		return "", abs, exitcode.New(exitcode.ConfigError, "%s is from when probaci was called local-ci, and is not read. Rename it to %s, .local-ci/ beside it to .probaci/, and LOCAL_CI_ variables to PROBACI_", old, FileName)
	}
	return "", abs, exitcode.New(exitcode.ConfigError, "%w at or above %s (run `probaci setup`)", ErrNotFound, abs)
}

// ErrNotFound is a project without a configuration.
var ErrNotFound = errors.New("no " + FileName + " found")

// Marshal renders c as YAML with a schema comment for editors.
func Marshal(c *Config) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("# yaml-language-server: $schema=https://raw.githubusercontent.com/simtabi/probaci/main/docs/schema/probaci.schema.json\n")
	buf.WriteString("# Generated by `probaci init`. Edit freely; this file is protected, so changes that\n")
	buf.WriteString("# weaken checks need a human approval in .probaci/approvals.yml (docs/guardrails.md).\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
