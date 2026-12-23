// Package settings reads what belongs to this machine or this person and not to a
// project: which container runtime to use, how much of the machine a job gets, how
// the terminal looks. A project's .local-ci.yml still decides what is checked.
//
// Later wins: the system's file, the person's file, the project's .local-ci.yml, the
// LOCAL_CI_* lines of the project's .env, the environment, then a flag. A setting that
// changes how strictly something is checked can only come from the last three, and a run
// that uses one is partial: it says so and can never be posted.
package settings

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/secrets"
)

// File is the name of the settings file in the system's and in the person's folder.
const File = "config.yml"

// Settings is one settings file, or several laid over each other.
type Settings struct {
	Runtime    string `yaml:"runtime,omitempty" json:"runtime,omitempty"`         // auto | docker | podman | nerdctl
	OCIRuntime string `yaml:"oci_runtime,omitempty" json:"oci_runtime,omitempty"` // runsc | kata-runtime | ...
	Pull       string `yaml:"pull,omitempty" json:"pull,omitempty"`               // missing | always | never
	CPUs       string `yaml:"cpus,omitempty" json:"cpus,omitempty"`
	Memory     string `yaml:"memory,omitempty" json:"memory,omitempty"`
	Parallel   int    `yaml:"parallel,omitempty" json:"parallel,omitempty"`
	StateDir   string `yaml:"state_dir,omitempty" json:"state_dir,omitempty"` // where runs are kept instead of .local-ci/
	VCS        string `yaml:"vcs,omitempty" json:"vcs,omitempty"`             // the one version-control system to look for
	Banner     *bool  `yaml:"banner,omitempty" json:"banner,omitempty"`
	TUI        TUI    `yaml:"tui,omitempty" json:"tui"`
}

// TUI is how the full-screen view looks.
type TUI struct {
	Theme     string `yaml:"theme,omitempty" json:"theme,omitempty"`           // auto | mono | ascii
	RefreshHz int    `yaml:"refresh_hz,omitempty" json:"refresh_hz,omitempty"` // redraws a second, 1 to 60
}

// Overrides change what the reviewed configuration says, for one run.
type Overrides struct {
	NoContainer  bool   // every job on this machine
	Profile      string // standard | hardened
	Network      string // none | registry | open, for every job
	AllowNetwork bool   // keep each job's network under the hardened profile
	Timeout      string // for jobs without their own
	VerifyImages string // on | off
	OCIRuntime   string
	Pull         string
}

// UserFile is the person's own settings file.
func UserFile() (string, error) {
	dir := report.KeyDir()
	if dir == "" {
		return "", exitcode.New(exitcode.Environment, "this user has no configuration folder; set LOCAL_CI_CONFIG_DIR")
	}
	return filepath.Join(dir, File), nil
}

// systemDir is the folder of the settings for every user of the machine; replaced in tests.
var systemDir = func() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/local-ci"
	case "windows":
		return filepath.Join(cmp.Or(os.Getenv("ProgramData"), `C:\ProgramData`), "local-ci")
	}
	return "/etc/local-ci"
}

// Load reads the system's file, then the person's over it. A missing file is no error.
func Load() (*Settings, error) {
	s := &Settings{}
	files := []string{filepath.Join(systemDir(), File)}
	if f, err := UserFile(); err == nil {
		files = append(files, f)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, exitcode.New(exitcode.ConfigError, "%v", err)
		}
		if err := s.read(raw); err != nil {
			return nil, exitcode.New(exitcode.ConfigError, "%s: %v", f, err)
		}
	}
	return s, nil
}

// Check says what is wrong with the text of a settings file.
func Check(raw []byte) error { return (&Settings{}).read(raw) }

func (s *Settings) read(raw []byte) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(s); err != nil && !errors.Is(err, io.EOF) { // only comments
		return err
	}
	return s.check()
}

var (
	number  = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	size    = regexp.MustCompile(`^[0-9]+[kmg]$`)
	program = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func one(name, v string, of ...string) error {
	if v == "" || slices.Contains(of, v) {
		return nil
	}
	return fmt.Errorf("%s is %q; it can be %s", name, v, strings.Join(of, ", "))
}

func (s *Settings) check() error {
	if err := errors.Join(
		one("runtime", s.Runtime, "auto", "docker", "podman", "nerdctl"),
		one("pull", s.Pull, "missing", "always", "never"),
		one("vcs", s.VCS, "git", "hg", "svn", "fossil", "bzr", "sl", "p4", "cvs"),
		one("tui.theme", s.TUI.Theme, "auto", "mono", "ascii"),
	); err != nil {
		return err
	}
	switch {
	case s.OCIRuntime != "" && !program.MatchString(s.OCIRuntime):
		return fmt.Errorf("oci_runtime %q is not the name of a runtime", s.OCIRuntime)
	case s.CPUs != "" && !number.MatchString(s.CPUs):
		return fmt.Errorf("cpus %q is not a number", s.CPUs)
	case s.Memory != "" && !size.MatchString(s.Memory):
		return fmt.Errorf("memory %q is not a size like 4g", s.Memory)
	case s.Parallel < 0 || s.Parallel > 64:
		return fmt.Errorf("parallel is %d; it can be 1 to 64", s.Parallel)
	case s.TUI.RefreshHz < 0 || s.TUI.RefreshHz > 60:
		return fmt.Errorf("tui.refresh_hz is %d; it can be 1 to 60", s.TUI.RefreshHz)
	case s.StateDir != "" && !filepath.IsAbs(expand(s.StateDir)):
		return fmt.Errorf("state_dir %q must be a full path; a project's own runs are in its .local-ci folder", s.StateDir)
	}
	return nil
}

func (o Overrides) check() error {
	if err := errors.Join(
		one("LOCAL_CI_PROFILE", o.Profile, "standard", "hardened"),
		one("LOCAL_CI_NETWORK", o.Network, "none", "registry", "open"),
		one("LOCAL_CI_VERIFY_IMAGES", o.VerifyImages, "on", "off"),
		one("LOCAL_CI_PULL", o.Pull, "missing", "always", "never"),
	); err != nil {
		return err
	}
	if o.OCIRuntime != "" && !program.MatchString(o.OCIRuntime) {
		return fmt.Errorf("%q is not the name of a runtime", o.OCIRuntime)
	}
	if o.Timeout != "" {
		if d, err := time.ParseDuration(o.Timeout); err != nil || d <= 0 {
			return fmt.Errorf("LOCAL_CI_TIMEOUT %q is not a duration like 90s or 10m", o.Timeout)
		}
	}
	return nil
}

func expand(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return p
}

// lookup reads one variable, from the environment or else from the project's .env.
type lookup func(name string) string

// environment is the lookup for the project at root. Of its .env only the LOCAL_CI_*
// lines are read; the rest belongs to the application.
func environment(root string) (lookup, error) {
	file := map[string]string{}
	if root != "" {
		err := secrets.EachDotenv(filepath.Join(root, ".env"), func(k, v string) bool {
			if strings.HasPrefix(k, "LOCAL_CI_") {
				file[k] = strings.Trim(v, `"'`)
			}
			return true
		})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, exitcode.New(exitcode.ConfigError, "%s: %v", filepath.Join(root, ".env"), err)
		}
	}
	return func(name string) string {
		if v, ok := os.LookupEnv(name); ok {
			return v
		}
		return file[name]
	}, nil
}

// StateDir is where runs are kept instead of in the project, or "". The project's own
// .env has no say in it: a cloned repository does not choose where files are written.
func StateDir(s *Settings) string { return expand(cmp.Or(os.Getenv("LOCAL_CI_STATE_DIR"), s.StateDir)) }

// fromEnvironment reads the variables. The first result is this machine's settings,
// the second what changes the reviewed configuration.
func fromEnvironment(get lookup) (Settings, Overrides, error) {
	s := Settings{Runtime: get("LOCAL_CI_RUNTIME"), CPUs: get("LOCAL_CI_CPUS"), Memory: get("LOCAL_CI_MEMORY")}
	o := Overrides{
		Profile: get("LOCAL_CI_PROFILE"), Network: get("LOCAL_CI_NETWORK"), Timeout: get("LOCAL_CI_TIMEOUT"),
		VerifyImages: get("LOCAL_CI_VERIFY_IMAGES"), OCIRuntime: get("LOCAL_CI_OCI_RUNTIME"), Pull: get("LOCAL_CI_PULL"),
	}
	var err error
	if v := get("LOCAL_CI_PARALLEL"); v != "" {
		if s.Parallel, err = strconv.Atoi(v); err != nil || s.Parallel < 1 {
			return s, o, fmt.Errorf("LOCAL_CI_PARALLEL %q is not a number from 1 to 64", v)
		}
	}
	for _, b := range []struct {
		name string
		to   *bool
	}{{"LOCAL_CI_NO_CONTAINER", &o.NoContainer}, {"LOCAL_CI_ALLOW_NETWORK", &o.AllowNetwork}} {
		if v := get(b.name); v != "" {
			if *b.to, err = strconv.ParseBool(v); err != nil {
				return s, o, fmt.Errorf("%s %q is neither true nor false", b.name, v)
			}
		}
	}
	return s, o, s.check()
}

// Apply lays the settings, the environment and the flags over a project's configuration.
// It returns what this changed of the reviewed rules; the run is partial if anything.
// The configuration keeps the hash of the reviewed file.
func Apply(c *config.Config, root string, flags Overrides) (relaxed []string, err error) {
	mine, err := Load()
	if err != nil {
		return nil, err
	}
	get, err := environment(root)
	if err != nil {
		return nil, err
	}
	env, over, err := fromEnvironment(get)
	if err == nil {
		over = Overrides{
			NoContainer: flags.NoContainer || over.NoContainer, AllowNetwork: flags.AllowNetwork || over.AllowNetwork,
			Profile: cmp.Or(flags.Profile, over.Profile), Network: cmp.Or(flags.Network, over.Network), Timeout: cmp.Or(flags.Timeout, over.Timeout),
			VerifyImages: cmp.Or(flags.VerifyImages, over.VerifyImages), OCIRuntime: cmp.Or(flags.OCIRuntime, over.OCIRuntime), Pull: cmp.Or(flags.Pull, over.Pull),
		}
		err = over.check()
	}
	if err != nil {
		return nil, exitcode.New(exitcode.Usage, "%v", err)
	}
	c.Freeze()
	r := &c.Runner

	// How fast a run is, and with which programs. The project's own value wins over a
	// file of this machine, and the environment over both.
	r.Runtime = cmp.Or(env.Runtime, given(c, "runtime", r.Runtime), mine.Runtime, r.Runtime)
	r.CPUs = cmp.Or(env.CPUs, given(c, "cpus", r.CPUs), mine.CPUs, r.CPUs)
	r.Memory = cmp.Or(env.Memory, given(c, "memory", r.Memory), mine.Memory, r.Memory)
	if over.Pull != "" && r.Pull != "" && over.Pull != r.Pull {
		relaxed = append(relaxed, "pull "+over.Pull+" instead of "+r.Pull)
	}
	r.Pull = cmp.Or(over.Pull, r.Pull, mine.Pull)
	if env.Parallel > 0 {
		r.Parallel = env.Parallel
	} else if mine.Parallel > 0 && !c.RunnerGives("parallel") {
		r.Parallel = mine.Parallel
	}
	if r.OCIRuntime == "" {
		r.OCIRuntime = cmp.Or(over.OCIRuntime, mine.OCIRuntime)
	} else if over.OCIRuntime != "" && over.OCIRuntime != r.OCIRuntime {
		relaxed = append(relaxed, "oci_runtime "+over.OCIRuntime+" instead of "+r.OCIRuntime)
		r.OCIRuntime = over.OCIRuntime
	}

	if over.NoContainer && r.Isolation != "host" {
		r.Isolation = "host"
		relaxed = append(relaxed, "jobs run without a container")
	}
	if over.AllowNetwork && !r.AllowNetwork {
		r.AllowNetwork = true
		relaxed = append(relaxed, "allow_network")
	}
	if over.Profile != "" && over.Profile != cmp.Or(r.Profile, "standard") {
		r.Profile = over.Profile
		relaxed = append(relaxed, "profile "+over.Profile)
	}
	if over.Network != "" {
		r.Network = over.Network
		relaxed = append(relaxed, "network "+over.Network+" for every job")
	}
	if over.Timeout != "" && over.Timeout != r.Timeout {
		r.Timeout = over.Timeout
		relaxed = append(relaxed, "timeout "+over.Timeout)
	}
	switch {
	case over.VerifyImages == "off" && (r.Signer != nil || r.Unpinned == "refuse"):
		r.Signer, r.Unpinned = nil, "warn"
		relaxed = append(relaxed, "images are not verified")
	case over.VerifyImages == "on" && r.Signer == nil:
		return nil, exitcode.New(exitcode.ConfigError, "LOCAL_CI_VERIFY_IMAGES is on, but %s does not say who signs the images; set runner.image_signer", config.FileName)
	case over.VerifyImages == "on" && r.Signer.Advice:
		signer := *r.Signer
		signer.Advice = false
		r.Signer = &signer
	}
	return relaxed, nil
}

// given is v when the project's file sets it, and "" when v is only a default.
func given(c *config.Config, key, v string) string {
	if c.RunnerGives(key) {
		return v
	}
	return ""
}
