// Package detect inspects a project on disk and reports its stack. Each ecosystem is
// a Detector registered in registry.go; adding one is a new file and one line there.
package detect

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/simtabi/probaci/src/internal/vcs"
)

// Tier names. They are fixed: tier membership is configured, the names are not.
const (
	TierPreCommit = "pre-commit"
	TierPrePush   = "pre-push"
	TierFull      = "full"
)

// Check kinds. explain.go documents each one.
const (
	KindFormat    = "format"
	KindLint      = "lint"
	KindTypecheck = "typecheck"
	KindSecrets   = "secrets"
	KindTest      = "test"
	KindIntegr    = "integration"
	KindBuild     = "build"
	KindAudit     = "audit"
	KindLicense   = "license"
	KindImageScan = "image-scan"
	KindSBOM      = "sbom"
	KindCoverage  = "coverage"
	KindGuardrail = "guardrail"
	KindE2E       = "e2e"
	KindPerf      = "perf"
	KindMigration = "migration"
	KindEval      = "eval"
	KindGolden    = "golden"
	KindInstall   = "install"
	KindSAST      = "sast"
)

// Check is a suggested job. init turns these into .probaci.yml jobs.
type Check struct {
	Name    string   `json:"name" yaml:"name"`
	Kind    string   `json:"kind" yaml:"kind"`
	Run     string   `json:"run,omitempty" yaml:"run,omitempty"`
	TIA     string   `json:"tia,omitempty" yaml:"tia,omitempty"` // runs only the tests a change can break
	Builtin string   `json:"builtin,omitempty" yaml:"builtin,omitempty"`
	Tiers   []string `json:"tiers" yaml:"tiers"`
	Parser  string   `json:"parser,omitempty" yaml:"parser,omitempty"`
	JUnit   string   `json:"junit,omitempty" yaml:"junit,omitempty"`
	SARIF   string   `json:"sarif,omitempty" yaml:"sarif,omitempty"`
	Tool    string   `json:"tool,omitempty" yaml:"tool,omitempty"`
	Paths   []string `json:"paths,omitempty" yaml:"paths,omitempty"`
	Network string   `json:"network,omitempty" yaml:"network,omitempty"`
	Image   string   `json:"image,omitempty" yaml:"image,omitempty"` // when the tool is not in the package's image
}

// Package is one detected unit: a directory with one ecosystem.
type Package struct {
	Dir             string            `json:"dir"`
	Ecosystem       string            `json:"ecosystem"`
	Name            string            `json:"name,omitempty"`
	Languages       []string          `json:"languages"`
	PackageManagers []string          `json:"package_managers,omitempty"`
	Lockfiles       []string          `json:"lockfiles,omitempty"`
	VersionFiles    map[string]string `json:"version_files,omitempty"`
	Frameworks      []string          `json:"frameworks,omitempty"`
	TestFrameworks  []string          `json:"test_frameworks,omitempty"`
	Linters         []string          `json:"linters,omitempty"`
	Formatters      []string          `json:"formatters,omitempty"`
	BuildCommands   []string          `json:"build_commands,omitempty"`
	Services        []string          `json:"services,omitempty"`
	Platforms       []string          `json:"platforms,omitempty"`
	AIProviders     []string          `json:"ai_providers,omitempty"`
	Image           string            `json:"image,omitempty"`
	Install         string            `json:"install,omitempty"`
	Checks          []Check           `json:"checks"`
	CoveredBy       string            `json:"covered_by,omitempty"` // the folder whose checks include this one's
	DependsOn       []string          `json:"depends_on,omitempty"`
	SharedFiles     []string          `json:"shared_files,omitempty"` // outside its folder, such as a workspace's lock file; patterns too
	Warnings        []string          `json:"warnings,omitempty"`
}

// MissingLinter names the linter most projects of this ecosystem use, when this one
// has neither it nor a common replacement.
func (p Package) MissingLinter() string {
	usual := map[string][]string{
		"go": {"golangci-lint"}, "node": {"eslint", "@biomejs/biome", "oxlint", "xo", "standard"},
		"php": {"phpstan"}, "python": {"ruff", "flake8"}, "ruby": {"rubocop"},
	}[p.Ecosystem]
	if len(usual) == 0 || slices.ContainsFunc(usual, func(l string) bool { return slices.Contains(p.Linters, l) }) {
		return ""
	}
	if p.Ecosystem == "node" && slices.ContainsFunc(p.Checks, func(c Check) bool { return c.Kind == KindLint }) {
		return "" // its own lint script, whatever that runs
	}
	return usual[0]
}

// Workspace is a monorepo tool spanning several packages.
type Workspace struct {
	Tool    string   `json:"tool"`
	Dir     string   `json:"dir"`
	Members []string `json:"members,omitempty"`
}

// Result is the detect command's JSON output.
type Result struct {
	Root        string        `json:"root"`
	Packages    []Package     `json:"packages"`
	Workspaces  []Workspace   `json:"workspaces,omitempty"`
	Monorepo    bool          `json:"monorepo"`
	Ecosystems  []string      `json:"ecosystems"`
	AIProviders []string      `json:"ai_providers,omitempty"`
	HasGitHubCI bool          `json:"has_github_workflows"`
	VCS         *vcs.Checkout `json:"vcs,omitempty"`
	CIPlatforms []CIPlatform  `json:"ci_platforms,omitempty"`
	Scanned     int           `json:"dirs_scanned"`
}

// Tree is read access to the project, rooted at Root. Paths are slash-separated and relative.
type Tree struct {
	Root string
}

func (t Tree) abs(rel string) string { return filepath.Join(t.Root, filepath.FromSlash(rel)) }

// Exists reports whether rel exists.
func (t Tree) Exists(rel string) bool {
	_, err := os.Stat(t.abs(rel))
	return err == nil
}

// Read returns the file content or "" when missing. Files over 2 MiB are not read.
func (t Tree) Read(rel string) string {
	p := t.abs(rel)
	if fi, err := os.Stat(p); err != nil || fi.Size() > 2<<20 || fi.IsDir() {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

// Glob matches one directory level: Glob("pkg", "*.csproj").
func (t Tree) Glob(dir, pattern string) []string {
	m, _ := filepath.Glob(filepath.Join(t.abs(dir), pattern))
	out := make([]string, 0, len(m))
	for _, p := range m {
		r, _ := filepath.Rel(t.Root, p)
		out = append(out, filepath.ToSlash(r))
	}
	sort.Strings(out)
	return out
}

// below lists the files under dir, at any depth, whose name matches pattern. Folders that
// hold no source of the project are passed over.
func (t Tree) below(dir, pattern string) []string {
	var out []string
	_ = filepath.WalkDir(t.abs(dir), func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case d.IsDir():
			if defaultSkip[d.Name()] && p != t.abs(dir) {
				return fs.SkipDir
			}
		default:
			if ok, _ := path.Match(pattern, d.Name()); ok {
				rel, _ := filepath.Rel(t.Root, p)
				out = append(out, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return out
}

// Detector recognises one ecosystem in one directory.
type Detector interface {
	Name() string
	Detect(t Tree, dir string) (*Package, bool)
}

// WorkspaceDetector finds monorepo tooling at a directory.
type WorkspaceDetector interface {
	DetectWorkspace(t Tree, dir string) []Workspace
}

// Options tunes the walk.
type Options struct {
	MaxDepth int      // default 6
	Skip     []string // extra directory names to skip
}

var defaultSkip = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, "target": true,
	".venv": true, "venv": true, "__pycache__": true, ".terraform": true, "Pods": true, ".gradle": true,
	".dart_tool": true, "_build": true, "deps": true, ".next": true, ".nuxt": true, "coverage": true,
	"testdata": true, "fixtures": true, ".probaci": true, ".idea": true, ".vscode": true, "bin": true, "obj": true,
}

// Run walks root and applies every registered detector to every directory.
func Run(root string, opt Options) (*Result, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return nil, &os.PathError{Op: "detect", Path: abs, Err: fs.ErrNotExist}
	}
	if opt.MaxDepth == 0 {
		opt.MaxDepth = 6
	}
	skip := map[string]bool{}
	for k, v := range defaultSkip {
		skip[k] = v
	}
	for _, s := range opt.Skip {
		skip[s] = true
	}
	t := Tree{Root: abs}
	res := &Result{Root: abs}
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(abs, p)
		rel = filepath.ToSlash(rel)
		if rel != "." && (skip[d.Name()] || strings.HasPrefix(d.Name(), ".") && d.Name() != ".github") {
			return filepath.SkipDir
		}
		if strings.Count(rel, "/") >= opt.MaxDepth {
			return filepath.SkipDir
		}
		res.Scanned++
		for _, det := range Registry {
			if pkg, ok := det.Detect(t, rel); ok {
				pkg.Dir = rel
				pkg.Ecosystem = det.Name()
				finish(pkg)
				res.Packages = append(res.Packages, *pkg)
			}
			if wd, ok := det.(WorkspaceDetector); ok {
				res.Workspaces = append(res.Workspaces, wd.DetectWorkspace(t, rel)...)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	coverMembers(res.Packages)
	ownNames(res.Packages)
	res.HasGitHubCI = len(t.Glob(".github/workflows", "*.y*ml")) > 0
	res.CIPlatforms = ciPlatforms(t)
	res.VCS = vcs.Detect(abs)
	eco := map[string]bool{}
	ai := map[string]bool{}
	dirs := map[string]bool{}
	for _, p := range res.Packages {
		eco[p.Ecosystem] = true
		dirs[p.Dir] = true
		for _, a := range p.AIProviders {
			ai[a] = true
		}
	}
	res.Ecosystems = keys(eco)
	res.AIProviders = keys(ai)
	res.Monorepo = len(res.Workspaces) > 0 || len(dirs) > 1
	linkDependencies(res, jsGraph(t, res))
	return res, nil
}

// coverMembers gives the package at the top of a workspace what its members need, as
// its checks are theirs too.
func coverMembers(packages []Package) {
	for i := range packages {
		m := &packages[i]
		for root := m.CoveredBy; root != ""; {
			next := ""
			for k := range packages {
				if r := &packages[k]; r.Dir == root && r.Ecosystem == m.Ecosystem {
					r.Services = uniq(slices.Sorted(slices.Values(append(r.Services, m.Services...))))
					r.AIProviders = uniq(append(r.AIProviders, m.AIProviders...))
					next = r.CoveredBy
				}
			}
			root = next
		}
	}
}

// notInName is what a job's name may not hold.
var notInName = regexp.MustCompile(`[^A-Za-z0-9._:/@-]+`)

// prefix begins the names of the checks in dir.
func prefix(dir string) string {
	if dir == "." {
		return ""
	}
	return notInName.ReplaceAllString(dir, "-") + ":"
}

// ownNames puts the ecosystem before the names that two packages of one folder share,
// as each job's name must be its own.
func ownNames(packages []Package) {
	users := map[string]int{}
	for _, p := range packages {
		for _, c := range p.Checks {
			users[c.Name]++
		}
	}
	for _, p := range packages {
		for i := range p.Checks {
			c := &p.Checks[i]
			if users[c.Name] < 2 {
				continue
			}
			c.Name = prefix(p.Dir) + p.Ecosystem + "-" + strings.TrimPrefix(c.Name, prefix(p.Dir))
		}
	}
	// "my app" and "my-app" are still one name.
	taken := map[string]bool{}
	for _, p := range packages {
		for i := range p.Checks {
			c := &p.Checks[i]
			for n, name := 2, c.Name; taken[c.Name]; n++ {
				c.Name = name + "-" + strconv.Itoa(n)
			}
			taken[c.Name] = true
		}
	}
}

func finish(p *Package) {
	for i := range p.Checks {
		c := &p.Checks[i]
		if c.Parser == "" {
			c.Parser = "generic"
		}
		c.Name = prefix(p.Dir) + notInName.ReplaceAllString(c.Name, "-")
	}
	sort.Strings(p.Frameworks) // some detectors read them from a map
	sort.Strings(p.Services)
	p.Services = uniq(p.Services)
	p.AIProviders = uniq(p.AIProviders)
}

// linkDependencies records workspace-internal dependencies, direct ones and theirs in turn,
// so --changed-only can rebuild dependents of a changed package. graph is what the packages
// of a JavaScript workspace use besides.
func linkDependencies(res *Result, graph map[string]*jsProject) {
	byName := map[string]string{}
	for _, p := range res.Packages {
		if p.Name != "" {
			byName[p.Ecosystem+"/"+p.Name] = p.Dir
		}
	}
	uses := map[string][]string{} // by ecosystem and folder, as two can share one
	for _, p := range graph {
		uses["node/"+p.dir] = slices.Clone(p.uses)
	}
	for i := range res.Packages {
		p := &res.Packages[i]
		at := p.Ecosystem + "/" + p.Dir
		for _, d := range p.DependsOn {
			if dir, ok := byName[p.Ecosystem+"/"+d]; ok && dir != p.Dir {
				uses[at] = append(uses[at], dir)
			} else if strings.HasPrefix(d, ".") {
				// A path dependency (composer path repo, go replace => ../x).
				if rel := path.Clean(path.Join(p.Dir, d)); !strings.HasPrefix(rel, "..") && rel != p.Dir {
					uses[at] = append(uses[at], rel)
				}
			}
		}
	}
	for i := range res.Packages {
		p := &res.Packages[i]
		all := []string{p.Dir}
		for k := 0; k < len(all); k++ {
			for _, d := range uses[p.Ecosystem+"/"+all[k]] {
				if !contains(all, d) {
					all = append(all, d)
				}
			}
			if g := graph[all[k]]; g != nil && p.Ecosystem == "node" {
				p.SharedFiles = append(p.SharedFiles, g.files...)
			}
		}
		p.DependsOn = all[1:]
		sort.Strings(p.DependsOn)
		sort.Strings(p.SharedFiles)
		p.SharedFiles = uniq(p.SharedFiles)
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	out := in[:0:0]
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// join is path.Join that keeps "." clean.
func join(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return dir + "/" + name
}

// below is the path of name, which is in dir, from there.
func below(dir, name string) string { return strings.TrimPrefix(name, join(dir, "")) }

// has reports whether any of subs occurs in s.
func has(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

var aiMarkers = map[string][]string{
	"openai":    {`"openai"`, "openai==", "openai>=", "openai =", "openai-php/", "github.com/openai/", "openai-python", "\nopenai\n", "\"openai\":"},
	"anthropic": {"@anthropic-ai/sdk", "anthropic==", "anthropic>=", "anthropic =", "github.com/anthropics/", "\nanthropic\n", "anthropic-ai/"},
	"google":    {"@google/generative-ai", "@google/genai", "google-generativeai", "google-genai", "google.golang.org/genai"},
	"cohere":    {"cohere-ai", "\"cohere\"", "cohere=="},
	"mistral":   {"@mistralai/", "mistralai"},
	"langchain": {"langchain"},
	"bedrock":   {"client-bedrock-runtime", "boto3"},
}

// aiProviders finds LLM SDKs in dependency manifests.
func aiProviders(manifests ...string) []string {
	var out []string
	all := "\n" + strings.Join(manifests, "\n") + "\n"
	for name, marks := range aiMarkers {
		if has(all, marks...) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// knownServices are the words in a project's files that tell of a service it uses. One
// is left out where the service in not was found. Laravel lists memcached and Mailpit in
// every .env.example, so only a client or an image counts for those.
var knownServices = []struct {
	name, not string
	marks     []string
}{
	{"pgvector", "", []string{"pgvector"}},
	{"postgres", "pgvector", []string{"postgres", "pgsql", "psycopg", "\"pg\"", "github.com/jackc/pgx", "github.com/lib/pq", "npgsql"}},
	{"mariadb", "", []string{"mariadb"}},
	{"mysql", "mariadb", []string{"mysql", "pymysql", "mysql2"}},
	{"valkey", "", []string{"valkey"}},
	{"redis", "valkey", []string{"redis", "predis", "ioredis"}},
	{"mongo", "", []string{"mongodb", "mongoose", "pymongo"}},
	{"rabbitmq", "", []string{"rabbitmq", "amqplib", "pika"}},
	{"kafka", "", []string{"kafka"}},
	{"nats", "", []string{"nats-io/nats.go", "nats-py", "\"nats\"", "async-nats", "nats.net", "image: nats"}},
	{"elasticsearch", "", []string{"elasticsearch"}},
	{"opensearch", "", []string{"opensearch"}},
	{"meilisearch", "", []string{"meilisearch"}},
	{"qdrant", "", []string{"qdrant"}},
	{"clickhouse", "", []string{"clickhouse"}},
	{"cassandra", "", []string{"cassandra", "gocql"}},
	{"neo4j", "", []string{"neo4j"}},
	{"memcached", "", []string{"pymemcache", "pylibmc", "gomemcache", "ext-memcached", "\"memcached\"", "image: memcached"}},
	{"mailpit", "", []string{"image: axllent/mailpit", "image: mailhog/"}},
	{"moto", "", []string{"image: motoserver/moto"}},
	{"mssql", "", []string{"mcr.microsoft.com/mssql/server"}},
	{"dynamodb", "", []string{"image: amazon/dynamodb-local"}},
	{"elasticmq", "", []string{"image: softwaremill/elasticmq"}},
	{"azurite", "", []string{"azure-storage/azurite"}},
	{"mosquitto", "", []string{"image: eclipse-mosquitto"}},
	{"typesense", "", []string{"typesense"}},
	{"chroma", "", []string{"chromadb"}},
	{"keycloak", "", []string{"keycloak/keycloak:"}},
	{"openbao", "", []string{"image: openbao/openbao"}},
}

// servicesIn scans manifests, compose files and env examples for backing services.
func servicesIn(t Tree, dir string, manifests ...string) []string {
	text := strings.ToLower(strings.Join(manifests, "\n") + t.Read(join(dir, ".env.example")) +
		t.Read(join(dir, "docker-compose.yml")) + t.Read(join(dir, "compose.yaml")) + t.Read(join(dir, "compose.yml")) + t.Read(join(dir, "docker-compose.yaml")))
	var out []string
	for _, k := range knownServices {
		// The more exact name comes first: a client for the general one speaks to both.
		if has(text, k.marks...) && !slices.Contains(out, k.not) {
			out = append(out, k.name)
		}
	}
	slices.Sort(out)
	return out
}
