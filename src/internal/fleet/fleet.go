// Package fleet keeps this person's own CI runners: the places that hand out jobs, and
// the pools of runners for them. The code calls it fleet because package runner is
// probaci's job engine; people see the word runners.
//
// It is kept per person and never read from a project: cloning a repository must not
// be able to start a runner.
package fleet

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/status"
	"github.com/simtabi/probaci/src/internal/store"
)

// Connection is one place that hands out jobs.
type Connection struct {
	Name     string `yaml:"name" json:"name"`
	Platform string `yaml:"platform" json:"platform"`
	Repo     string `yaml:"repo,omitempty" json:"repo,omitempty"`                      // OWNER/NAME, or GitLab's GROUP/PROJECT
	Org      string `yaml:"org,omitempty" json:"org,omitempty"`                        // or GitLab's group, or ORGANISATION/CLUSTER and the like
	API      string `yaml:"api,omitempty" json:"api,omitempty"`                        // of a server of one's own; only GitHub and GitLab have another
	Agent    string `yaml:"agent,omitempty" json:"agent,omitempty"`                    // HOST:PORT where Woodpecker's agents ask for work
	Token    string `yaml:"token" json:"token_from"`                                   // where the token is, never the token
	Runner   string `yaml:"runner_token,omitempty" json:"runner_token_from,omitempty"` // where the one is that CircleCI's runners start with
}

// Place is the repository or organisation, or the project or group.
func (c Connection) Place() string { return c.Repo + c.Org }

// where is the place and its server, as a runner started for it remembers them.
func (c Connection) where() string {
	if c.Platform == "gitlab" {
		return sameWhere(c.server() + " " + c.Place()) // always with its server: no server means GitHub
	}
	return sameWhere(c.API + " " + c.Place())
}

// sameWhere writes a server and a place in the one way they are compared in.
func sameWhere(text string) string {
	api, place, ok := strings.Cut(strings.ToLower(text), " ")
	if !ok {
		return api
	}
	if api = strings.TrimSuffix(api, "/"); api == "https://api.github.com" {
		api = "" // the address that is used when none is set
	}
	return strings.TrimSpace(api + " " + place)
}

// Pool is a number of equal runners for one connection.
type Pool struct {
	Name    string   `yaml:"name" json:"name"`
	On      string   `yaml:"on" json:"on"`
	Backend string   `yaml:"backend" json:"backend"` // vm | container | server | host
	Labels  []string `yaml:"labels" json:"labels"`
	Min     int      `yaml:"min" json:"min"`
	Max     int      `yaml:"max" json:"max"`
	CPUs    int      `yaml:"cpus" json:"cpus"` // of each runner
	Memory  string   `yaml:"memory" json:"memory"`
	Timeout string   `yaml:"timeout" json:"timeout"` // the longest a job may take
	Image   string   `yaml:"image,omitempty" json:"image,omitempty"`
	VM      string   `yaml:"vm,omitempty" json:"vm,omitempty"` // the one cloned for each job; "" is BaseVM
	Server  *Server  `yaml:"server,omitempty" json:"server,omitempty"`
	Hooks   *Hooks   `yaml:"hooks,omitempty" json:"hooks,omitempty"`
	Limit   int      `yaml:"limit,omitempty" json:"limit,omitempty"` // the most the browser may set; 0 is Max
	Paused  bool     `yaml:"paused,omitempty" json:"paused"`
	Changed string   `yaml:"changed,omitempty" json:"changed,omitempty"` // when it was edited; runners from before are replaced
}

// Setup is the file.
type Setup struct {
	Connections []Connection `yaml:"connections,omitempty" json:"connections"`
	Pools       []Pool       `yaml:"pools,omitempty" json:"pools"`
}

var (
	nameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
	repoRe  = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	orgRe   = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	groupRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`) // GitLab's, which can be in each other
	// An organisation, and in it a cluster of Buildkite or a pool of Azure, which can have spaces.
	partRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}/[A-Za-z0-9][A-Za-z0-9 ._()-]{0,99}$`)
	azureRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(=.*)?$`) // it goes through a variable of the environment
	labelRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}(=[A-Za-z0-9._/-]{1,64})?$`)
	agentRe  = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}:[1-9][0-9]{0,4}$`)
	memoryRe = regexp.MustCompile(`^[1-9][0-9]{0,3}g$`)
	vmRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,62}$`)
	imageRe  = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9._:/-]{0,200}@sha256:[0-9a-f]{64}$`)
	// A name after env: is upper case, so a token pasted there does not fit.
	envRe = regexp.MustCompile(`^env:[A-Z_][A-Z0-9_]{0,99}$`)
	refRe = regexp.MustCompile(`^(keychain:[A-Za-z0-9._ -]{1,100}|op://[^\s]{1,300})$`)
)

// File is where the setup is kept.
func File() (string, error) {
	dir := report.KeyDir()
	if dir == "" {
		return "", exitcode.New(exitcode.Environment, "this user has no configuration folder; set PROBACI_CONFIG_DIR")
	}
	return filepath.Join(dir, "runners.yml"), nil
}

// Load reads the setup. No file is an empty one.
func Load() (*Setup, error) {
	file, err := File()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return &Setup{}, nil
	}
	if err != nil {
		return nil, exitcode.New(exitcode.ConfigError, "%v", err)
	}
	var s Setup
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
		return nil, exitcode.New(exitcode.ConfigError, "%s: %v", file, err)
	}
	if err := s.check(); err != nil {
		return nil, exitcode.New(exitcode.ConfigError, "%s: %v", file, err)
	}
	return &s, nil
}

// Update changes the setup while no other probaci can, and keeps it only if change
// succeeds and the result is right.
func Update(ctx context.Context, change func(*Setup) error) error {
	file, err := File()
	if err != nil {
		return err
	}
	lock, err := store.AcquireFile(ctx, file+".lock", 10*time.Second)
	if err != nil {
		return exitcode.New(exitcode.Environment, "%v", err)
	}
	defer lock.Release()
	s, err := Load()
	if err != nil {
		return err
	}
	if err := s.apply(change); err != nil {
		return err
	}
	raw, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	// The temporary file it renames is made with mode 0600.
	return store.WriteFileAtomic(file, append([]byte("# Written by probaci runners. It says where tokens are, and holds none.\n"), raw...))
}

// Try makes a change as Update does, and keeps nothing.
func Try(change func(*Setup) error) (*Setup, error) {
	s, err := Load()
	if err != nil {
		return nil, err
	}
	return s, s.apply(change)
}

func (s *Setup) apply(change func(*Setup) error) error {
	before := slices.Clone(s.Pools)
	err := change(s)
	if err == nil {
		err = s.check()
	}
	for _, p := range s.Pools {
		var was Pool // as it is, or none
		if i := slices.IndexFunc(before, func(b Pool) bool { return b.Name == p.Name && b.Backend == p.Backend }); i >= 0 {
			was = before[i]
		}
		if err == nil {
			err = p.fits(memory(), was)
		}
	}
	if err == nil {
		err = s.FitGuests(before)
	}
	if err != nil {
		return exitcode.New(exitcode.Usage, "%v", err)
	}
	return nil
}

// fits says why this computer cannot hold a pool, given its memory in gigabytes, or 0
// where that is not known. A pool that already asked for as much goes on working, so
// that it can still be paused or made smaller.
func (p Pool) fits(gigabytes int, was Pool) error {
	if all := p.memory(); p.Backend != "server" && gigabytes > 0 && all > gigabytes && all > was.memory() {
		return fmt.Errorf("%s: %d runners with %s each do not fit in the %dg of this computer", p.Name, p.Max, p.Memory, gigabytes)
	}
	before, _ := time.ParseDuration(was.Timeout)
	if d, _ := time.ParseDuration(p.Timeout); p.Backend == "vm" && d > longestVM && d > before {
		return fmt.Errorf("%s: a job in a VM can take %s at most, not %s", p.Name, longestVM, p.Timeout)
	}
	return nil
}

// macOSVMs is how many VMs with macOS a Mac runs at once; Apple allows no more.
const macOSVMs = 2

// FitGuests refuses what VMPal cannot run: more macOS VMs than a Mac may, and VMs that are
// too small for their system. Pools that were so before can still be changed. An image can
// come after its pool, so doctor asks too, with none before.
func (s *Setup) FitGuests(before []Pool) error {
	images, err := Images()
	if err != nil {
		return nil // doctor says which note cannot be read; that must not keep a pool from being paused
	}
	guest := func(p Pool) string {
		i := slices.IndexFunc(images, func(i VMImage) bool { return p.Backend == "vm" && i.Name == p.Base() })
		if i < 0 {
			return ""
		}
		return images[i].Runs()
	}
	macs := func(pools []Pool) (n int) {
		for _, p := range pools {
			if guest(p) == "macos" {
				n += p.Max
			}
		}
		return n
	}
	if n := macs(s.Pools); n > macOSVMs && n > macs(before) {
		return fmt.Errorf("a Mac runs %d VMs with macOS at once, and the pools would want %d", macOSVMs, n)
	}
	for _, p := range s.Pools {
		if g := guest(p); (g == "macos" || g == "windows") && p.memory()/max(p.Max, 1) < 4 && !slices.ContainsFunc(before, func(b Pool) bool { return b.Name == p.Name && b.Memory == p.Memory && b.VM == p.VM }) {
			return fmt.Errorf("%s: a VM with %s needs 4g of memory or more", p.Name, g)
		}
	}
	return nil
}

// memory is what all its runners take together, in gigabytes.
func (p Pool) memory() int {
	each, _ := strconv.Atoi(strings.TrimSuffix(p.Memory, "g")) // checked before
	return each * p.Max
}

// longestVM leaves a new clone an hour to wait for its job.
const longestVM = 22 * time.Hour

func (s *Setup) check() error {
	seen := map[string]bool{}
	for _, c := range s.Connections {
		if err := c.check(); err != nil {
			return err
		}
		if seen[c.Name] {
			return fmt.Errorf("two connections are called %s", c.Name)
		}
		seen[c.Name] = true
	}
	pools := map[string]bool{}
	for _, p := range s.Pools {
		if err := p.check(); err != nil {
			return err
		}
		c, ok := s.Connection(p.On)
		if !ok {
			return fmt.Errorf("pool %s is on %q, which is not a connection", p.Name, p.On)
		}
		if err := p.suits(c); err != nil {
			return err
		}
		if pools[p.Name] {
			return fmt.Errorf("two pools are called %s", p.Name)
		}
		pools[p.Name] = true
	}
	return nil
}

func (c Connection) check() error {
	switch {
	case !nameRe.MatchString(c.Name):
		return fmt.Errorf("%q cannot be a name: small letters, digits and dashes, 31 at most", c.Name)
	case c.Platform == "gitlab":
		return c.checkGitLab()
	case c.Platform == "gitea" || c.Platform == "forgejo":
		return c.checkForge()
	case c.Platform == "woodpecker":
		return c.checkWoodpecker()
	case c.Platform == "buildkite" || c.Platform == "azure" || c.Platform == "circleci":
		return c.checkService()
	case c.Platform != "github":
		return fmt.Errorf("%s: platform %q is not one probaci can use yet; github, gitlab, gitea, forgejo, woodpecker, buildkite, azure and circleci are", c.Name, c.Platform)
	case (c.Repo == "") == (c.Org == ""):
		return fmt.Errorf("%s needs either a repository or an organisation", c.Name)
	case c.Repo != "" && (!repoRe.MatchString(c.Repo) || strings.HasSuffix(c.Repo, "/.") || strings.HasSuffix(c.Repo, "/..")):
		return fmt.Errorf("%q is not a repository (OWNER/NAME)", c.Repo)
	case c.Org != "" && !orgRe.MatchString(c.Org):
		return fmt.Errorf("%q is not the name of an organisation", c.Org)
	case c.Token != "gh" && !envRe.MatchString(c.Token) && !refRe.MatchString(c.Token):
		// It may be the token itself, so it is not repeated.
		return fmt.Errorf("%s: that does not say where the token is; use gh, env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD", c.Name)
	}
	if c.API != "" {
		if u, err := url.Parse(c.API); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return fmt.Errorf("%s: the API address must be like https://HOST/api/v3", c.Name)
		}
	}
	return nil
}

func (c Connection) checkGitLab() error {
	switch {
	case (c.Repo == "") == (c.Org == ""):
		return fmt.Errorf("%s needs either a project or a group", c.Name)
	case c.Repo != "" && (!groupRe.MatchString(c.Repo) || !strings.Contains(c.Repo, "/")):
		return fmt.Errorf("%q is not a project (GROUP/PROJECT)", c.Repo)
	case c.Org != "" && !groupRe.MatchString(c.Org):
		return fmt.Errorf("%q is not the path of a group", c.Org)
	case !envRe.MatchString(c.Token) && !refRe.MatchString(c.Token):
		return fmt.Errorf("%s: that does not say where the token is; use env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD", c.Name)
	}
	if u, err := url.Parse(c.server()); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || !strings.HasSuffix(u.Path, "/api/v4") {
		return fmt.Errorf("%s: the API address must be like https://HOST/api/v4", c.Name)
	}
	return nil
}

func (c Connection) checkForge() error {
	switch {
	case (c.Repo == "") == (c.Org == ""):
		return fmt.Errorf("%s needs either a repository or an organisation", c.Name)
	case c.Repo != "" && (!groupRe.MatchString(c.Repo) || strings.Count(c.Repo, "/") != 1):
		return fmt.Errorf("%q is not a repository (OWNER/NAME)", c.Repo)
	case c.Org != "" && (!groupRe.MatchString(c.Org) || strings.Contains(c.Org, "/")):
		return fmt.Errorf("%q is not the name of an organisation", c.Org)
	case !envRe.MatchString(c.Token) && !refRe.MatchString(c.Token):
		return fmt.Errorf("%s: that does not say where the token is; use env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD", c.Name)
	}
	if u, err := url.Parse(strings.TrimRight(c.API, "/")); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || !strings.HasSuffix(u.Path, "/api/v1") {
		return fmt.Errorf("%s: the API address of the server must be like https://HOST/api/v1", c.Name)
	}
	return nil
}

func (c Connection) checkWoodpecker() error {
	switch {
	case (c.Repo == "") == (c.Org == ""):
		return fmt.Errorf("%s needs either a repository or an organisation", c.Name)
	case c.Repo != "" && (!groupRe.MatchString(c.Repo) || !strings.Contains(c.Repo, "/")):
		return fmt.Errorf("%q is not a repository (OWNER/NAME)", c.Repo)
	case c.Org != "" && !groupRe.MatchString(c.Org):
		return fmt.Errorf("%q is not the name of an organisation", c.Org)
	case !envRe.MatchString(c.Token) && !refRe.MatchString(c.Token):
		return fmt.Errorf("%s: that does not say where the token is; use env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD", c.Name)
	case !agentRe.MatchString(c.Agent):
		return fmt.Errorf("%s: the address where the server's agents ask for work must be like HOST:PORT", c.Name)
	}
	if u, err := url.Parse(strings.TrimRight(c.API, "/")); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || !strings.HasSuffix(u.Path, "/api") {
		return fmt.Errorf("%s: the API address of the server must be like https://HOST/api", c.Name)
	}
	return nil
}

// checkService is for those whose agents register themselves.
func (c Connection) checkService() error {
	place := map[string]string{"buildkite": "a cluster (ORGANISATION/CLUSTER)", "azure": "an agent pool (ORGANISATION/POOL)", "circleci": "a resource class (NAMESPACE/CLASS)"}[c.Platform]
	switch {
	case c.Repo != "" || !partRe.MatchString(c.Org):
		return fmt.Errorf("%q is not %s", c.Repo+c.Org, place)
	case !envRe.MatchString(c.Token) && !refRe.MatchString(c.Token):
		return fmt.Errorf("%s: that does not say where the token is; use env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD", c.Name)
	case c.Platform == "circleci" && !envRe.MatchString(c.Runner) && !refRe.MatchString(c.Runner):
		return fmt.Errorf("%s: that does not say where the token of the resource class is; use env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD", c.Name)
	}
	if u, err := url.Parse(c.API); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" {
		return fmt.Errorf("%s: the API address must be like https://HOST/PATH", c.Name)
	}
	return nil
}

// suits says why a pool cannot serve the place it is on.
func (p Pool) suits(c Connection) error {
	pairs := []string{"woodpecker", "buildkite", "azure"}
	for _, l := range p.Labels {
		key, _, pair := strings.Cut(l, "=")
		switch {
		case c.Platform == "circleci":
			return fmt.Errorf("%s: a pool on CircleCI has no labels; a job names the resource class", p.Name)
		case c.Platform == "azure" && !azureRe.MatchString(l):
			return fmt.Errorf("%s: %q cannot be a capability here: letters, digits and underscores, or NAME=VALUE", p.Name, l)
		case pair && !slices.Contains(pairs, c.Platform):
			return fmt.Errorf("%s: %q cannot be a label of %s; only those of Woodpecker, Buildkite and Azure Pipelines have an equals sign", p.Name, l, c.Site())
		case !pair && c.Platform == "woodpecker":
			return fmt.Errorf("%s: %q is not a label of Woodpecker's, which are like KEY=VALUE", p.Name, l)
		case pair && slices.Contains(ownLabels, key):
			return fmt.Errorf("%s: the runner itself says its %s, so that cannot be a label", p.Name, key)
		}
	}
	if c.Platform == "buildkite" && queueOf(p.Labels) == "" {
		return fmt.Errorf("%s: a pool on Buildkite needs the queue it serves; use --labels queue=NAME", p.Name)
	}
	if c.Platform != "github" {
		if p.Backend != "vm" {
			return fmt.Errorf("%s: jobs of %s run in VMs only; use --backend vm", p.Name, c.Site())
		}
		if (c.Platform == "gitea" || c.Platform == "forgejo") && len(p.Labels) == 0 {
			return fmt.Errorf("%s: a job of %s always asks for a label, so the pool needs one; use --labels", p.Name, c.Site())
		}
		return nil
	}
	for _, l := range p.Labels {
		if hostedRe.MatchString(l) {
			return fmt.Errorf("%s: %q is a label of GitHub's own runners, so jobs meant for those would come here", p.Name, l)
		}
	}
	return nil
}

func (p Pool) check() error {
	switch {
	case !nameRe.MatchString(p.Name):
		return fmt.Errorf("%q cannot be a name: small letters, digits and dashes, 31 at most", p.Name)
	case !slices.Contains([]string{"vm", "container", "server", "host"}, p.Backend):
		return fmt.Errorf("%s: jobs can run in vm, container, server or host, not %q", p.Name, p.Backend)
	case p.Max < 1 || p.Min < 0 || p.Min > p.Max:
		return fmt.Errorf("%s: from %d to %d runners is not possible; the most is at least 1 and the least is not above it", p.Name, p.Min, p.Max)
	case p.Limit != 0 && p.Max > p.Limit:
		return fmt.Errorf("%s: %d runners are more than the limit of %d set in the terminal", p.Name, p.Max, p.Limit)
	case p.CPUs < 1 || p.Backend != "server" && p.Max > runtime.NumCPU()/p.CPUs:
		return fmt.Errorf("%s: %d runners of %d processors do not fit in the %d of this computer", p.Name, p.Max, p.CPUs, runtime.NumCPU())
	case !memoryRe.MatchString(p.Memory):
		return fmt.Errorf("%s: memory %q is not a size like 8g", p.Name, p.Memory)
	}
	if (p.Server != nil) != (p.Backend == "server") {
		return fmt.Errorf("%s: --backend server needs --server-type and --server-token-from, and only it takes them", p.Name)
	}
	if p.Server != nil {
		if err := p.Server.check(); err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
	}
	if p.Image != "" && (p.Backend != "container" || !imageRe.MatchString(p.Image)) {
		return fmt.Errorf("%s: an image is for --backend container, and is named with its checksum: NAME@sha256:…", p.Name)
	}
	if p.VM != "" && (p.Backend != "vm" || !vmRe.MatchString(p.VM)) {
		return fmt.Errorf("%s: the VM to clone is for --backend vm, and its name has letters, digits, spaces, dots and dashes", p.Name)
	}
	if err := p.checkHooks(); err != nil {
		return err
	}
	if _, err := time.Parse(time.RFC3339, p.Changed); p.Changed != "" && err != nil {
		return fmt.Errorf("%s: changed %q is not a time", p.Name, p.Changed)
	}
	if d, err := time.ParseDuration(p.Timeout); err != nil || d < time.Minute {
		return fmt.Errorf("%s: %q is not a time like 30m or 3h, a minute at least", p.Name, p.Timeout)
	}
	for _, l := range p.Labels {
		if !labelRe.MatchString(l) {
			return fmt.Errorf("%s: %q cannot be a label: letters, digits, dots, dashes and underscores", p.Name, l)
		}
	}
	return nil
}

// Connection finds one by name.
func (s *Setup) Connection(name string) (Connection, bool) {
	i := slices.IndexFunc(s.Connections, func(c Connection) bool { return c.Name == name })
	if i < 0 {
		return Connection{}, false
	}
	return s.Connections[i], true
}

// Connect adds a connection.
func (s *Setup) Connect(c Connection) error {
	for _, have := range s.Connections {
		if have.where() == c.where() { // each would clear up after the other
			return fmt.Errorf("%s is already the connection %s", c.Place(), have.Name)
		}
	}
	s.Connections = append(s.Connections, c)
	return s.check()
}

// Disconnect removes a connection that has no pool.
func (s *Setup) Disconnect(name string) error {
	if _, ok := s.Connection(name); !ok {
		return fmt.Errorf("there is no connection %q", name)
	}
	for _, p := range s.Pools {
		if p.On == name {
			return fmt.Errorf("pool %s uses %s; remove the pool first", p.Name, name)
		}
	}
	s.Connections = slices.DeleteFunc(s.Connections, func(c Connection) bool { return c.Name == name })
	return nil
}

// AddPool adds a pool. One for GitHub has GitHub's own label for a runner that is not theirs.
func (s *Setup) AddPool(p Pool) error {
	p.Labels = s.withOwn(p)
	if p.Memory == "" {
		p.Memory = "8g"
	}
	if p.Timeout == "" {
		p.Timeout = "3h"
	}
	s.Pools = append(s.Pools, p)
	return s.check()
}

func (s *Setup) withOwn(p Pool) []string {
	if c, _ := s.Connection(p.On); c.Platform != "github" || slices.Contains(p.Labels, "self-hosted") {
		return p.Labels
	}
	return append([]string{"self-hosted"}, p.Labels...)
}

// EditPool changes what a pool is. Its idle runners are replaced, and running jobs go on.
func (s *Setup) EditPool(name string, now time.Time, edit func(*Pool)) error {
	return s.change(name, func(p *Pool) {
		before := *p
		edit(p)
		p.Name = name
		p.Labels = s.withOwn(*p)
		if !reflect.DeepEqual(before, *p) {
			p.Changed = now.UTC().Format(time.RFC3339)
		}
	})
}

// changed is when the pool was edited; long ago if never.
func (p Pool) changed() time.Time {
	at, _ := time.Parse(time.RFC3339, p.Changed)
	return at
}

// RemovePool removes a pool.
func (s *Setup) RemovePool(name string) error {
	n := len(s.Pools)
	if s.Pools = slices.DeleteFunc(s.Pools, func(p Pool) bool { return p.Name == name }); len(s.Pools) == n {
		return fmt.Errorf("there is no pool %q", name)
	}
	return nil
}

// Pool finds one by name.
func (s *Setup) Pool(name string) (Pool, bool) {
	i := slices.IndexFunc(s.Pools, func(p Pool) bool { return p.Name == name })
	if i < 0 {
		return Pool{}, false
	}
	return s.Pools[i], true
}

func (s *Setup) change(name string, f func(*Pool)) error {
	i := slices.IndexFunc(s.Pools, func(p Pool) bool { return p.Name == name })
	if i < 0 {
		return fmt.Errorf("there is no pool %q", name)
	}
	f(&s.Pools[i])
	return s.check()
}

// Pause stops a pool from taking jobs, or lets it take them again. A running job goes on.
func (s *Setup) Pause(name string, paused bool) error {
	return s.change(name, func(p *Pool) { p.Paused = paused })
}

// Scale sets how many runners a pool has, and in the terminal also how many the browser
// may set.
func (s *Setup) Scale(name string, least, most int) error {
	return s.change(name, func(p *Pool) { p.Min, p.Max, p.Limit = least, most, 0 })
}

// ScaleWithin sets the numbers without going over what the terminal allowed.
func (s *Setup) ScaleWithin(name string, least, most int) error {
	return s.change(name, func(p *Pool) { p.Limit, p.Min, p.Max = p.Most(), least, most })
}

// Most is how many runners the terminal allowed.
func (p Pool) Most() int { return cmp.Or(p.Limit, p.Max) }

// OnlyVMs reports that every pool runs its jobs in VMs or on rented servers, so no container runtime is needed.
func (s *Setup) OnlyVMs() bool {
	return len(s.Pools) > 0 && !slices.ContainsFunc(s.Pools, func(p Pool) bool { return p.Backend != "vm" && p.Backend != "server" })
}

// Obstacle says why probaci runners up cannot serve a pool, or "".
func (s *Setup) Obstacle(p Pool) string {
	if p.Backend == "host" {
		return "it runs jobs directly on this computer, which probaci cannot start yet; use a pool with --backend vm, container or server"
	}
	return ""
}

// Secret reads the connection's token from where it is kept.
func (c Connection) Secret() (string, error) { return c.secretAt(c.Token) }

func (c Connection) secretAt(from string) (string, error) {
	var token string
	var err error
	if from == "gh" {
		token, err = status.Token(c.API)
	} else {
		def := config.Secret{From: "1password", Ref: from}
		if name, ok := strings.CutPrefix(from, "env:"); ok {
			def = config.Secret{From: "env", Ref: name}
		} else if name, ok := strings.CutPrefix(from, "keychain:"); ok {
			def = config.Secret{From: "keychain", Ref: name}
		}
		var got map[string]string
		got, err = (&secrets.Resolver{Defs: map[string]config.Secret{c.Name: def}}).Resolve([]string{c.Name})
		token = got[c.Name]
	}
	if err == nil && token == "" {
		err = fmt.Errorf("the token of %s is empty", c.Name)
	}
	if err != nil {
		return "", exitcode.New(exitcode.Environment, "%v", err)
	}
	return token, nil
}
