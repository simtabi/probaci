// Package ghimport translates GitHub Actions workflows into probaci jobs.
//
// probaci translates rather than calling act. act needs the host Docker socket,
// multi-gigabyte runner images to be faithful, and cannot run macOS or Windows
// runners; and a job run through act is opaque to probaci, so its reports,
// guardrails and secret masking would not apply. Translation keeps every job
// inside probaci's own isolation and reporting, and what cannot be translated is
// listed rather than silently dropped.
package ghimport

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/config"
)

// Unmapped is a workflow element probaci could not translate.
type Unmapped struct {
	Workflow string `json:"workflow"`
	Job      string `json:"job"`
	Step     string `json:"step,omitempty"`
	Reason   string `json:"reason"`
}

// Result is the import outcome.
type Result struct {
	Workflows []string                  `json:"workflows"`
	Jobs      []config.Job              `json:"jobs"`
	Services  map[string]config.Service `json:"services,omitempty"`
	Secrets   []string                  `json:"secrets,omitempty"`
	Unmapped  []Unmapped                `json:"unmapped"`
	// Deprecated: always empty since each combination of a matrix became a job. It can
	// go in v1.0.0.
	Matrix []config.MatrixEntry `json:"matrix,omitempty"`
}

// folders are where each platform with GitHub's workflow syntax keeps its files, and
// what the names of the jobs from there begin with.
var folders = []struct{ path, prefix string }{
	{".github/workflows", "gha:"}, {".gitea/workflows", "gitea:"}, {".forgejo/workflows", "forgejo:"},
}

// Imported reports whether a job has the name of one that Import made.
func Imported(name string) bool {
	return slices.ContainsFunc(folders, func(f struct{ path, prefix string }) bool { return strings.HasPrefix(name, f.prefix) })
}

// Changed names what differs between the imported jobs of a configuration and what an
// import makes of the workflows now: jobs that are new, gone, or have other steps or
// settings. A configuration without imported jobs left them out on purpose, so it gets
// nothing. Lines before the steps are a person's own.
func (r *Result) Changed(jobs []config.Job) []string {
	now, had := map[string]config.Job{}, map[string]bool{}
	for _, j := range r.Jobs {
		now[j.Name] = j
	}
	var out []string
	for _, j := range jobs {
		if !Imported(j.Name) {
			continue
		}
		had[j.Name] = true
		if to, ok := now[j.Name]; !ok {
			out = append(out, j.Name+" (gone)")
		} else if !strings.HasSuffix(strings.TrimSpace(j.Run), strings.TrimSpace(to.Run)) {
			out = append(out, j.Name+" (other steps)")
		} else if !sameSettings(j, to) {
			out = append(out, j.Name+" (other settings)")
		}
	}
	for _, j := range r.Jobs {
		if len(had) > 0 && !had[j.Name] {
			out = append(out, j.Name+" (new)")
		}
	}
	return out
}

// sameSettings compares what a workflow decides besides the steps. The tiers, the
// network and the retries are probaci's own. So may a shorter timeout be, which config
// migrate sets, and an image where the workflow names none that an import can use.
func sameSettings(a, b config.Job) bool {
	return a.Dir == b.Dir && (a.Image == b.Image || b.Image == "base") && a.Platform == b.Platform && !longer(a.Timeout, b.Timeout) && maps.Equal(a.Env, b.Env) &&
		slices.Equal(a.Needs, b.Needs) && slices.Equal(a.Services, b.Services) && slices.Equal(a.Secrets, b.Secrets)
}

// longer reports whether a job may take longer than the workflow lets it. Without a
// timeout there it lets a job take as long as it likes.
func longer(job, workflow string) bool {
	most, err := time.ParseDuration(workflow)
	if err != nil {
		return false
	}
	d, err := time.ParseDuration(job)
	return err != nil || d > most
}

type workflow struct {
	Name     string               `yaml:"name"`
	Env      map[string]string    `yaml:"env"`
	Defaults defaults             `yaml:"defaults"`
	Jobs     map[string]yaml.Node `yaml:"jobs"` // decoded one by one: a job that does not fit costs only itself
}

type defaults struct {
	Run struct {
		WorkingDirectory string `yaml:"working-directory"`
		Shell            string `yaml:"shell"`
	} `yaml:"run"`
}

// Keys that are used, or that change nothing in a local run: a tier replaces the
// triggers, and every job runs to its end whatever fail-fast says.
var (
	workflowKeys = []string{"name", "run-name", "on", "env", "defaults", "jobs"}
	jobKeys      = []string{"name", "runs-on", "uses", "with", "secrets", "if", "needs", "env", "strategy", "services", "container", "steps", "defaults", "timeout-minutes"}
	strategyKeys = []string{"matrix", "fail-fast"}
	serviceKeys  = []string{"image", "env"}
	stepKeys     = []string{"id", "name", "uses", "run", "with", "env", "if", "working-directory", "shell", "continue-on-error", "timeout-minutes"}
	// The snapshot is a full checkout of what is being tested, without credentials.
	checkoutKeys = []string{"fetch-depth", "fetch-tags", "persist-credentials", "clean", "show-progress", "set-safe-directory", "token", "ssh-key"}
	// What a setup action is told about downloading, which the image has done already.
	setupKeys = []string{"check-latest", "token", "github-token", "architecture", "registry-url", "scope", "always-auth"}
	// Each of these is the commit under test, which is what the job gets.
	testedRef = regexp.MustCompile(`^\$\{\{\s*github\.(sha|ref|ref_name|head_ref|event\.pull_request\.head\.(sha|ref))\s*\}\}$`)
)

// otherKeys returns the keys of the mapping n that are not in known, in file order.
func otherKeys(n *yaml.Node, known []string) []string {
	var out []string
	if n != nil && n.Kind == yaml.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			if k := n.Content[i].Value; !slices.Contains(known, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// child returns the value of key in the mapping n, or nil.
func child(n *yaml.Node, key string) *yaml.Node {
	if n != nil && n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
	}
	return nil
}

type workflowJob struct {
	Name     string            `yaml:"name"`
	RunsOn   any               `yaml:"runs-on"`
	Uses     string            `yaml:"uses"`
	If       string            `yaml:"if"`
	Needs    any               `yaml:"needs"` // one name, or a list
	Env      map[string]string `yaml:"env"`
	Services map[string]struct {
		Image string            `yaml:"image"`
		Env   map[string]string `yaml:"env"`
	} `yaml:"services"`
	Container      any      `yaml:"container"`
	Steps          []step   `yaml:"steps"`
	Defaults       defaults `yaml:"defaults"`
	TimeoutMinutes int      `yaml:"timeout-minutes"`
}

type step struct {
	ID               string            `yaml:"id"`
	Name             string            `yaml:"name"`
	Uses             string            `yaml:"uses"`
	Run              string            `yaml:"run"`
	With             map[string]any    `yaml:"with"`
	Env              map[string]string `yaml:"env"`
	If               string            `yaml:"if"`
	WorkingDirectory string            `yaml:"working-directory"`
	Shell            string            `yaml:"shell"`
	ContinueOnError  string            `yaml:"continue-on-error"`
	TimeoutMinutes   string            `yaml:"timeout-minutes"`

	action string // the folder of the local action it belongs to, "" for a step of the job
}

// Actions that probaci replaces with its own behaviour, mapped to an image key
// (empty when the action just becomes a no-op).
var known = map[string]string{
	"actions/checkout":                       "", // the run snapshot is the checkout
	"actions/cache":                          "", // probaci keeps its own locked caches
	"actions/upload-artifact":                "", // artifacts stay in the run directory
	"actions/download-artifact":              "",
	"actions/setup-node":                     "node",
	"actions/setup-go":                       "golang",
	"actions/setup-python":                   "python",
	"actions/setup-java":                     "temurin",
	"actions/setup-dotnet":                   "dotnet",
	"shivammathur/setup-php":                 "php",
	"ruby/setup-ruby":                        "ruby",
	"dtolnay/rust-toolchain":                 "rust",
	"actions-rust-lang/setup-rust-toolchain": "rust",
	"pnpm/action-setup":                      "node",
	"oven-sh/setup-bun":                      "bun",
	"astral-sh/setup-uv":                     "python",
	"hashicorp/setup-terraform":              "terraform",
	"subosito/flutter-action":                "flutter",
	"erlef/setup-beam":                       "elixir",
	"dart-lang/setup-dart":                   "dart",
	"denoland/setup-deno":                    "deno",
	"opentofu/setup-opentofu":                "opentofu",
	"bufbuild/buf-setup-action":              "buf",
	"haskell-actions/setup":                  "haskell",
	"julia-actions/setup-julia":              "julia",
	"r-lib/actions/setup-r":                  "r",
	"shogo82148/actions-setup-perl":          "perl",
	"crystal-lang/install-crystal":           "crystal",
	"DeLaGuardo/setup-clojure":               "clojure",
	"sbt/setup-sbt":                          "scala",
	"gradle/actions/setup-gradle":            "temurin",
}

// versioned names the input of a setup action that says which version to install, and
// the image that has it.
var versioned = map[string]struct{ input, image string }{
	"actions/setup-node":     {"node-version", "node:%s-slim"},
	"actions/setup-go":       {"go-version", "golang:%s"},
	"actions/setup-python":   {"python-version", "python:%s-slim"},
	"actions/setup-java":     {"java-version", "eclipse-temurin:%s-jdk"},
	"actions/setup-dotnet":   {"dotnet-version", "mcr.microsoft.com/dotnet/sdk:%s"},
	"shivammathur/setup-php": {"php-version", "php:%s-cli"},
	"ruby/setup-ruby":        {"ruby-version", "ruby:%s-slim"},
}

var (
	plainVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)
	notInName    = regexp.MustCompile(`[^A-Za-z0-9._:/@-]+`) // what the config does not allow in a job's name
)

// Actions with a direct command equivalent.
var asCommand = map[string]string{
	"golangci/golangci-lint-action": "golangci-lint run",
	"gitleaks/gitleaks-action":      "gitleaks git --redact",
	"ludeeus/action-shellcheck":     "shellcheck $(git ls-files '*.sh')",
	"hadolint/hadolint-action":      "hadolint Dockerfile",
}

var secretRe = regexp.MustCompile(`\$\{\{\s*secrets\.([A-Za-z0-9_]+)\s*\}\}`)

// exprRe finds an expression. Braces inside its quotes, as in '{{x}}', do not end it.
var exprRe = regexp.MustCompile(`(?s)\$\{\{(?:(?:'[^']*'|[^'])*?\}\}|.*?\}\})`)

const unused = " is not used in a local run"

// ignoredInJob names the keys of a job, its strategy, services and steps that have
// no effect here.
func ignoredInJob(job *yaml.Node) []string {
	out := otherKeys(job, jobKeys)
	for _, k := range otherKeys(child(job, "strategy"), strategyKeys) {
		out = append(out, "strategy."+k)
	}
	if s := child(job, "services"); s != nil && s.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(s.Content); i += 2 {
			for _, k := range otherKeys(s.Content[i+1], serviceKeys) {
				out = append(out, "service "+s.Content[i].Value+": "+k)
			}
		}
	}
	if s := child(job, "steps"); s != nil {
		for i, st := range s.Content {
			for _, k := range otherKeys(st, stepKeys) {
				out = append(out, fmt.Sprintf("step %d: %s", i+1, k))
			}
		}
	}
	return out
}

const replaced = " uses ${{ }} expressions; they were replaced with empty strings"

// namedPrefix begins the names of the jobs of a file someone named. Nothing compares
// those with the file again: only the usual folders are looked at.
const namedPrefix = "file:"

// Import reads every workflow of GitHub, Gitea and Forgejo under root, and the files
// named besides, which may be anywhere.
func Import(root string, named ...string) (*Result, error) {
	res := &Result{Services: map[string]config.Service{}}
	shared := &calls{called: map[string]bool{}}
	var files []*workflowImport
	open := func(raw []byte, prefix, path, label string) {
		w := newWorkflow(res, root, prefix, path, label)
		w.calls, w.chain = shared, []string{path}
		w.base = prefix + strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".yml"), ".yaml")
		res.Workflows = append(res.Workflows, label)
		if w.open(raw) {
			w.title = cmp.Or(w.from.Name, path)
			w.picture.names = w.localInputs()
			files = append(files, w)
		}
	}
	for _, folder := range folders {
		found, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(folder.path), "*.y*ml"))
		sort.Strings(found)
		for _, f := range found {
			raw, err := os.ReadFile(f)
			if err != nil {
				return nil, err
			}
			label := folder.path + "/" + filepath.Base(f)
			open(raw, folder.prefix, label, labelled(label))
		}
	}
	for _, f := range named {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		open(raw, namedPrefix, filepath.Base(f), filepath.Base(f))
	}
	// A workflow that only others call has its jobs where it is called. Without a call from
	// here it stands for itself.
	for _, w := range files {
		if !w.onlyCalled() {
			w.jobs()
		}
	}
	for _, w := range files {
		switch {
		case !w.onlyCalled():
		case w.prefix != namedPrefix && shared.called[w.path]:
			w.lost("", "", "only other workflows call it; its jobs are imported with theirs")
		default:
			w.jobs()
		}
	}
	sort.Strings(res.Secrets)
	if len(res.Services) == 0 {
		res.Services = nil
	}
	return res, nil
}

// workflowImport is one workflow file on its way to probaci jobs.
type workflowImport struct {
	res     *Result
	root    string // of the project
	path    string // from the root of the project
	label   string // what notes call it
	prefix  string // of its jobs' names
	base    string // what the names of its jobs begin with
	title   string // GITHUB_WORKFLOW
	calls   *calls
	chain   []string // the files that led here, this one last
	outer   []string // jobs that the call of this workflow waits for
	top     *yaml.Node
	picture picture
	from    workflow
	made    map[string][]string // names of the imported jobs, by workflow job
	leftOut map[string]bool     // jobs whose condition is false here
	decoded bool                // one job at least could be read
}

func (w *workflowImport) lost(job, step, reason string) {
	u := Unmapped{Workflow: w.label, Job: job, Step: step, Reason: reason}
	if !slices.Contains(w.res.Unmapped, u) { // the combinations of a matrix repeat it
		w.res.Unmapped = append(w.res.Unmapped, u)
	}
}

func newWorkflow(res *Result, root, prefix, path, label string) *workflowImport {
	return &workflowImport{res: res, root: root, prefix: prefix, path: path, label: label, made: map[string][]string{}, leftOut: map[string]bool{}}
}

// labelled is what notes call a file: only its name in GitHub's own folder.
func labelled(file string) string {
	if path.Dir(file) == folders[0].path {
		return path.Base(file)
	}
	return file
}

// open reads the file. It reports false for one that is no workflow.
func (w *workflowImport) open(raw []byte) bool {
	var file yaml.Node
	err := yaml.Unmarshal(raw, &file)
	top := &file
	if err == nil {
		top, err = resolved(&file)
	}
	if err == nil && len(top.Content) > 0 {
		w.top = top.Content[0]
		err = w.top.Decode(&w.from)
	}
	if err != nil {
		w.lost("", "", "unparseable YAML: "+err.Error())
		return false
	}
	for _, k := range otherKeys(w.top, workflowKeys) {
		w.lost("", "", k+unused)
	}
	w.picture.event = localEvent(child(w.top, "on"))
	return true
}

// jobs imports the jobs of the file.
func (w *workflowImport) jobs() {
	visited := map[string]bool{}
	var visit func(id string)
	visit = func(id string) { // needed jobs first
		node, ok := w.from.Jobs[id]
		if !ok || visited[id] {
			return
		}
		visited[id] = true
		var needs []string
		for _, n := range texts(child(&node, "needs")) {
			visit(n)
			needs = appendUnique(needs, n)
		}
		w.job(id, &node, needs)
	}
	for _, id := range slices.Sorted(maps.Keys(w.from.Jobs)) {
		visit(id)
	}
	if w.decoded {
		eachText(w.top, func(n *yaml.Node) {
			for _, m := range secretRe.FindAllStringSubmatch(n.Value, -1) {
				if m[1] != "GITHUB_TOKEN" {
					w.res.Secrets = appendUnique(w.res.Secrets, m[1])
				}
			}
		})
	}
}

// localEvent is the event a local run stands for: a pull request where the workflow
// runs for them, else the push or the only event it has. A workflow that others call
// sees the event of its caller, which locally is a pull request as well.
func localEvent(on *yaml.Node) string {
	events := eventsOf(on)
	if slices.Contains(events, "workflow_call") {
		return "pull_request"
	}
	for _, e := range []string{"pull_request", "pull_request_target", "push"} {
		if slices.Contains(events, e) {
			return e
		}
	}
	if len(events) == 1 {
		return events[0]
	}
	return ""
}

func eventsOf(on *yaml.Node) []string {
	events := texts(on)
	if on != nil && on.Kind == yaml.MappingNode {
		for i := 0; i < len(on.Content); i += 2 {
			events = append(events, on.Content[i].Value)
		}
	}
	return events
}

// eachText calls do for every scalar below n.
func eachText(n *yaml.Node, do func(*yaml.Node)) {
	if n == nil {
		return
	}
	if n.Kind == yaml.ScalarNode {
		do(n)
	}
	for _, c := range n.Content {
		eachText(c, do)
	}
}

// texts returns a scalar, or the scalars of a list.
func texts(n *yaml.Node) []string {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.ScalarNode {
		return []string{n.Value}
	}
	var out []string
	if n.Kind == yaml.SequenceNode {
		for _, c := range n.Content {
			out = append(out, texts(c)...)
		}
	}
	return out
}

// job imports each combination of one workflow job.
func (w *workflowImport) job(id string, node *yaml.Node, needs []string) {
	w.picture.needs = map[string]string{}
	for _, n := range needs {
		if w.leftOut[n] {
			w.picture.needs[strings.ToLower(n)] = "skipped"
		} else if len(w.made[n]) > 0 {
			w.picture.needs[strings.ToLower(n)] = "success" // or this one would not run
		}
	}
	cond := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value(node, "if")), "${{"), "}}"))
	holds := w.picture.truth(cond)
	switch {
	case holds == no:
		w.leftOut[id] = true
		_, note := w.picture.condition(cond)
		w.lost(id, "", note)
		return
	case holds == maybe:
		w.lost(id, "", "job-level if: "+shown(cond)+" is not evaluated; the job always runs locally")
	case asksForOutcome(cond) && len(needs) > 0:
		w.lost(id, "", "if: "+shown(cond)+": it runs whatever its needs do, so locally it does not wait for them")
	}
	names := slices.Clone(w.outer)
	for _, n := range needs {
		switch {
		case asksForOutcome(cond):
		case w.leftOut[n]:
			w.leftOut[id] = true
			w.lost(id, "", "left out: it needs "+n+", which is left out")
			return
		case len(w.made[n]) == 0:
			w.lost(id, "", "needs "+n+", which was not imported")
		default:
			names = append(names, w.made[n]...)
		}
	}
	node = w.picture.fillStrategy(node)
	m := combinations(node)
	if m.refused != "" {
		w.lost(id, "", m.refused)
		return
	}
	for _, k := range m.computed {
		w.lost(id, "", k+" is computed when the workflow runs; its values are empty here")
	}
	all := m.all
	if len(m.computed) == 0 {
		for _, k := range missingKeys(node, all) {
			w.lost(id, "", "matrix."+k+": no combination has it; it is empty, as on GitHub")
		}
	}
	if len(all) > maxCombinations {
		w.lost(id, "", fmt.Sprintf("the matrix has %d combinations; the first %d are imported", len(all), maxCombinations))
		all = all[:maxCombinations]
	}
	if uses := value(node, "uses"); strings.HasPrefix(uses, "./") {
		for _, c := range all {
			p := w.picture
			p.matrix, p.computed = orNone(c.values), len(m.computed) > 0
			w.call(id, uses, p.fill(node), c.label, names)
		}
		return
	}
	var made []*jobImport
	for _, c := range all {
		j := &jobImport{workflowImport: w, id: id, combination: c, computed: len(m.computed) > 0, scope: scope{steps: map[string]bool{}}, unknown: map[string]bool{}}
		j.job.Needs = names
		if j.read(j.at().fill(node)) {
			made = append(made, j)
		}
	}
	linux := slices.ContainsFunc(made, func(j *jobImport) bool { return !j.needsVM() })
	for _, j := range made {
		if j.needsVM() {
			j.lost("", j.about()+"runs-on "+fmt.Sprint(j.from.RunsOn)+": needs a VM; add one under vms: and set vm: on this job")
			if linux {
				continue // the other combinations check the same on Linux
			}
		}
		if same := w.sameJob(j); same != "" {
			j.lost("", j.about()+"here it is the same as "+same+", so it is not repeated")
			continue
		}
		j.job.Name = w.name(id, j.combination.label)
		w.res.Jobs = append(w.res.Jobs, j.job)
		w.made[id] = append(w.made[id], j.job.Name)
	}
}

// name is one that no job has yet: the values ^11.0 and ~11.0 look the same without
// the characters a name cannot have.
func (w *workflowImport) name(id, label string) string {
	name := notInName.ReplaceAllString(w.base+":"+id, "-")
	if label != "" {
		label = strings.ReplaceAll(notInName.ReplaceAllString(label, "-"), ":", "-")
		name += ":" + cmp.Or(strings.Trim(label, "-"), "other")
	}
	taken := func(n string) bool {
		return slices.ContainsFunc(w.res.Jobs, func(j config.Job) bool { return j.Name == n })
	}
	free := name
	for i := 2; taken(free); i++ {
		free = fmt.Sprintf("%s-%d", name, i)
	}
	return free
}

// value returns the scalar at key, or "".
func value(n *yaml.Node, key string) string {
	if v := child(n, key); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

// sameJob names a job already made from the same workflow job that does the same.
func (w *workflowImport) sameJob(j *jobImport) string {
	for _, other := range w.res.Jobs {
		if slices.Contains(w.made[j.id], other.Name) {
			mine := j.job
			mine.Name = other.Name
			if reflect.DeepEqual(mine, other) {
				return other.Name
			}
		}
	}
	return ""
}

// jobImport is one combination of a workflow job on its way to a probaci job.
type jobImport struct {
	*workflowImport
	id          string
	combination combination
	computed    bool // the matrix is not all known
	from        workflowJob
	job         config.Job
	scope       scope
	actions     []string        // the local actions that led here
	envMoved    bool            // a step so far may have set variables for the later ones
	unknown     map[string]bool // variables with a part that only GitHub knows
	imageKey    string          // which of probaci's images the job runs in
	exports     []string        // variables that hold a secret, set in the script where the shell has it
	late        []string        // those that hold a folder, which the script finds first
	cmds        []string
	used        []string // text whose secrets the job needs
}

// scope is what the steps of a job, or of an action it uses, know of each other.
type scope struct {
	label  string // of the step that uses the action, "" in the job itself
	action string // the folder of the action
	inputs map[string]any
	env    map[string]string // of the steps that led here
	steps  map[string]bool   // ids of the steps so far that must have passed
}

// orNone is vs, or no values.
func orNone(vs values) values {
	if vs == nil {
		return values{}
	}
	return vs
}

// at is the picture for what stands in the job here.
func (j *jobImport) at() picture {
	p := j.picture
	p.matrix, p.computed = orNone(j.combination.values), j.computed
	p.names = map[string]any{"github.job": j.id, "github.workflow": j.title}
	inputs := j.picture.names
	if j.scope.inputs != nil {
		inputs = j.scope.inputs
	}
	maps.Copy(p.names, inputs)
	return p
}

// atStep is at for a step: it knows the variables and the steps before it too.
func (j *jobImport) atStep() picture {
	p := j.at()
	p.steps, p.os = j.scope.steps, j.os()
	if j.envMoved {
		return p
	}
	p.env = map[string]string{}
	for k, v := range j.job.Env {
		if !j.unknown[k] {
			p.env[k] = v
		}
	}
	return withEnv(p, j.scope.env)
}

// withEnv adds variables. One that holds an expression is not known.
func withEnv(p picture, env map[string]string) picture {
	if p.env == nil {
		return p
	}
	p.env = maps.Clone(p.env)
	for k, v := range env {
		if p.env[k] = v; exprRe.MatchString(v) {
			delete(p.env, k)
		}
	}
	return p
}

func (j *jobImport) lost(step, reason string) { j.workflowImport.lost(j.id, step, reason) }

// about begins a note on one combination.
func (j *jobImport) about() string {
	if j.combination.label == "" {
		return ""
	}
	return "matrix " + j.combination.label + ": "
}

func (j *jobImport) needsVM() bool { return j.os() == "macOS" || j.os() == "Windows" }

// os is what runner.os gives, "" when only GitHub knows.
func (j *jobImport) os() string {
	on := strings.ToLower(fmt.Sprint(j.from.RunsOn))
	switch {
	case strings.Contains(on, "macos"):
		return "macOS"
	case strings.Contains(on, "windows"):
		return "Windows"
	case exprRe.MatchString(on):
		return ""
	}
	return "Linux"
}

// read translates the job in node. It reports whether there is a job to import.
func (j *jobImport) read(node *yaml.Node) bool {
	if err := node.Decode(&j.from); err != nil {
		j.lost("", "cannot be read: "+err.Error())
		return false
	}
	j.decoded = true
	run, outer := &j.from.Defaults.Run, j.workflowImport.from.Defaults.Run
	run.WorkingDirectory = cmp.Or(run.WorkingDirectory, outer.WorkingDirectory)
	run.Shell = cmp.Or(run.Shell, outer.Shell)
	for _, k := range ignoredInJob(node) {
		j.lost("", k+unused)
	}
	if j.from.Uses != "" {
		j.lost("", "reusable workflow call ("+j.from.Uses+"); import that workflow's file instead")
		return false
	}
	if j.from.Container != nil {
		j.lost("", "job container: set image: on the imported job by hand")
		if keys := otherKeys(child(node, "container"), []string{"image"}); len(keys) > 0 {
			j.lost("", "job container "+strings.Join(keys, ", ")+" are not used")
		}
	}
	j.job.Kind, j.job.Tiers, j.job.Network = "custom", []string{"full"}, "registry"
	j.job.Env = map[string]string{}
	j.env(j.workflowImport.from.Env)
	if !j.folder(run.WorkingDirectory) {
		return false
	}
	j.services()
	j.run(j.from.Steps)
	return j.finish()
}

// run translates steps, those of the job or of an action.
func (j *jobImport) run(steps []step) {
	for i, s := range steps {
		label := s.Name
		if label == "" {
			label = fmt.Sprintf("step %d", i+1)
		}
		if j.scope.label != "" {
			label = j.scope.label + " / " + label
		}
		p := j.atStep()
		runs, note := p.condition(s.If)
		if note != "" {
			j.lost(label, note)
		}
		if !runs {
			continue
		}
		s = j.filled(s, p)
		if s.Uses != "" {
			j.action(label, s)
		} else if s.Run != "" {
			j.command(label, s)
			j.envMoved = j.envMoved || strings.Contains(s.Run, "GITHUB_ENV")
		}
		j.scope.steps[strings.ToLower(s.ID)] = s.ID != "" && (s.ContinueOnError == "" || s.ContinueOnError == "false")
	}
}

// filled is a step with what p knows written into it, and with the variables of the steps
// that led to it.
func (j *jobImport) filled(s step, p picture) step {
	text := func(p picture, v string) string {
		if j.scope.action != "" { // elsewhere there is no such folder
			v = actionPathRe.ReplaceAllLiteralString(v, path.Join("${{ github.workspace }}", j.scope.action))
		}
		return p.text(v)
	}
	env := maps.Clone(j.scope.env)
	if env == nil {
		env = map[string]string{}
	}
	for k, v := range s.Env {
		env[k] = text(p, v)
	}
	s.Env, s.action = env, j.scope.action
	p = withEnv(p, env)
	s.Run, s.WorkingDirectory, s.Shell = text(p, s.Run), text(p, s.WorkingDirectory), text(p, s.Shell)
	s.ContinueOnError, s.TimeoutMinutes = text(p, s.ContinueOnError), text(p, s.TimeoutMinutes)
	with := map[string]any{}
	for k, v := range s.With {
		if t, ok := v.(string); ok {
			v = text(p, t)
		}
		with[k] = v
	}
	s.With = with
	if s.action != "" && s.WorkingDirectory == "" && toRoot(j.job.Dir) != "." {
		s.WorkingDirectory = "." // an action does not go by the job's defaults
	}
	return s
}

var actionPathRe = regexp.MustCompile(`\$\{\{\s*github\.action_path\s*\}\}`)

// folder sets where the job's commands run. A job that runs elsewhere than its workflow
// says would check something else, so one whose folder cannot be known is left out.
func (j *jobImport) folder(dir string) bool {
	known := j.fill(dir)
	if at := inWorkspace(known); at != known {
		known = path.Clean(at)
	}
	switch {
	case exprRe.MatchString(known):
		j.lost("", "working-directory "+dir+" is known only on GitHub, so the job is left out")
		return false
	case path.IsAbs(known) || known != "" && !filepath.IsLocal(filepath.FromSlash(known)):
		j.lost("", "working-directory "+known+" is outside the project, so the job is left out")
		return false
	}
	j.job.Dir = known
	return true
}

// fill writes what is known into s, with the variables of the workflow and the job. Any
// other expression stays.
func (j *jobImport) fill(s string) string { return j.atStep().text(s) }

// env sets the variables of the workflow and the job.
func (j *jobImport) env(outer map[string]string) {
	env := maps.Clone(outer)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, j.from.Env)
	for _, k := range sortedKeys(env) {
		env[k] = j.at().text(env[k])
		if hasOtherExpr(env[k]) {
			j.lost("", "env "+k+replaced)
			j.unknown[k] = true
		}
		if set := "export " + k + "=" + shellValue(env[k]); shellRe.MatchString(env[k]) {
			if secretRe.ReplaceAllString(env[k], "") == shellRe.ReplaceAllString(env[k], "") {
				j.exports = append(j.exports, set)
			} else {
				j.late = append(j.late, set)
			}
			j.used = append(j.used, env[k])
			j.unknown[k] = true
		} else {
			j.job.Env[k] = exprRe.ReplaceAllString(env[k], "")
		}
	}
}

func (j *jobImport) services() {
	for _, name := range slices.Sorted(maps.Keys(j.from.Services)) {
		s := j.from.Services[name]
		for _, k := range sortedKeys(s.Env) {
			if exprRe.MatchString(s.Env[k]) {
				j.lost("", "service "+name+": env "+k+" uses ${{ }} and is kept as text; set a value by hand")
			}
		}
		image := j.fill(s.Image)
		if exprRe.MatchString(image) {
			j.lost("", "service "+name+": image "+s.Image+" is known only on GitHub and is kept as text; set one by hand")
		}
		made := config.Service{Image: image, Env: s.Env}
		if had, ok := j.res.Services[name]; ok && !reflect.DeepEqual(had, made) {
			j.lost("", "service "+name+": another job has one of this name with other settings, and that one is used")
		} else {
			j.res.Services[name] = made
		}
		j.job.Services = append(j.job.Services, name)
	}
}

// action replaces a step that uses an action.
func (j *jobImport) action(label string, s step) {
	if strings.HasPrefix(s.Uses, "./") {
		j.composite(label, s)
		return
	}
	action := strings.SplitN(s.Uses, "@", 2)[0]
	if _, ok := asCommand[action]; ok {
		j.cmds = append(j.cmds, j.lint(label, action, s))
		img := "tools"
		if action == "golangci/golangci-lint-action" {
			img = "golang"
			j.lost(label, "golangci-lint is not in the golang image; set image: to one that has it")
		}
		j.image(label, action, img, "")
		return
	}
	switch action {
	case "actions/checkout":
		j.checkout(label, s)
	case "actions/download-artifact":
		j.lost(label, "files from another job are not there: each job works in its own copy of the project; build them again in this job, or set runner.workspace: shared")
	}
	img, ok := known[action]
	if img != "" {
		var unread []string
		for _, k := range slices.Sorted(maps.Keys(s.With)) {
			if k != versioned[action].input && !strings.Contains(k, "cache") && !slices.Contains(setupKeys, k) {
				unread = append(unread, k)
			}
		}
		if len(unread) > 0 {
			j.lost(label, action+": "+strings.Join(unread, ", ")+unused)
		}
	}
	switch {
	case ok:
		if img != "" {
			j.image(label, action, img, j.version(label, action, s))
		}
		if img == "flutter" {
			j.lost(label, "there is no usual image for Flutter; set images.flutter, or image: on the job")
		}
	default:
		j.lost(label, "third-party action "+s.Uses+" has no local equivalent")
	}
}

// image sets what the job runs in: the image of its first setup action. key is one of
// probaci's images, and versioned the same with the version a step names, or "".
func (j *jobImport) image(label, action, key, versioned string) {
	switch {
	case j.job.Image == "":
		j.job.Image, j.imageKey = cmp.Or(versioned, key), key
	case j.imageKey == key:
		if versioned != "" && j.job.Image == key {
			j.job.Image = versioned // another action of the same language came first and named none
		} else if versioned != "" && j.job.Image != versioned {
			j.lost(label, action+": the job runs in the image "+j.job.Image+", which an earlier step chose; on GitHub the version of this step comes first from here on; make two jobs")
		}
	default:
		j.lost(label, action+": the job runs in the image "+j.job.Image+", which an earlier step chose and which may lack this; set image: to one that has both, or make two jobs")
	}
}

// lint is the command for an action that runs one linter, with the options that have a
// counterpart. It reports the others.
func (j *jobImport) lint(label, action string, s step) string {
	cmd := asCommand[action]
	option := func(k string) (string, bool) {
		v, ok := s.With[k]
		if !ok {
			return "", false
		}
		text := j.fill(fmt.Sprint(v))
		return text, !exprRe.MatchString(text)
	}
	var used []string
	in := "." // GitHub runs an action in the root, whatever folder the job's own commands have
	switch action {
	case "golangci/golangci-lint-action":
		if args, ok := option("args"); ok {
			cmd, used = cmd+" "+strings.Join(strings.Fields(args), " "), append(used, "args")
		}
		if dir, ok := option("working-directory"); ok && !path.IsAbs(dir) {
			in, used = path.Clean(dir), append(used, "working-directory")
		}
	case "hadolint/hadolint-action":
		if file, ok := option("dockerfile"); ok {
			cmd, used = "hadolint "+shellValue(file), append(used, "dockerfile")
		}
	}
	var unread []string
	for _, k := range slices.Sorted(maps.Keys(s.With)) {
		if !slices.Contains(used, k) && k != "github-token" && k != "token" {
			unread = append(unread, k)
		}
	}
	if len(unread) > 0 {
		j.lost(label, action+": "+strings.Join(unread, ", ")+unused+", so this may check other files or rules")
	}
	if to := path.Join(toRoot(j.job.Dir), in); to != "." {
		cmd = "(cd " + shellValue(to) + " && " + cmd + ")"
	}
	return cmd
}

// checkout reports the options of actions/checkout that a copy of the project cannot
// honour, and puts it in the folder the step names as well.
func (j *jobImport) checkout(label string, s step) {
	for _, k := range slices.Sorted(maps.Keys(s.With)) {
		v := fmt.Sprint(s.With[k])
		switch {
		case slices.Contains(checkoutKeys, k), k == "path", k == "ref" && testedRef.MatchString(v):
		default:
			j.lost(label, "checkout "+k+" "+v+" is not used: the job gets the project as it is here")
		}
	}
	dir, ok := s.With["path"].(string)
	if _, other := s.With["repository"]; !ok || other {
		return
	}
	dir = path.Clean(dir)
	if dir == "." || path.IsAbs(dir) || dir == ".." || strings.HasPrefix(dir, "../") || exprRe.MatchString(dir) {
		if dir != "." {
			j.lost(label, "checkout path "+dir+" is not used: it is not a folder in the project")
		}
		return
	}
	if _, err := os.Stat(filepath.Join(j.root, filepath.FromSlash(dir))); err == nil {
		j.lost(label, "checkout path "+dir+" is not used: the project has one of its own, and here the project stays at the root as well")
		return
	}
	to := quote("./" + dir)
	j.cmds = append(j.cmds, "(cd "+shellValue(toRoot(j.job.Dir))+" && mkdir -p "+to+" && tar -cf - --exclude="+to+" . | tar -xf - -C "+to+")")
}

// version is the image with the version a setup action names, or "" for the default.
func (j *jobImport) version(label, action string, s step) string {
	setup, ok := versioned[action]
	if !ok || s.With[setup.input] == nil {
		return ""
	}
	v := strings.TrimSpace(fmt.Sprint(s.With[setup.input]))
	v = strings.TrimSuffix(strings.TrimSuffix(v, ".x"), ".x")
	if !plainVersion.MatchString(v) {
		j.lost(label, setup.input+" "+strings.Join(strings.Fields(v), " ")+" is not one plain version; the default image is used")
		return ""
	}
	repo, _, _ := strings.Cut(setup.image, "%s")
	for _, end := range []string{"-", "@"} {
		if strings.HasPrefix(config.DefaultImages[known[action]], repo+v+end) {
			return "" // the default has it, and is pinned
		}
	}
	return fmt.Sprintf(setup.image, v)
}

// command adds a step that runs commands.
func (j *jobImport) command(label string, s step) {
	s.Shell = cmp.Or(s.Shell, j.from.Defaults.Run.Shell)
	if s.Shell != "" && s.Shell != "bash" && s.Shell != "sh" {
		j.lost(label, "shell "+s.Shell+" is not supported in Linux containers")
		return
	}
	if exprRe.MatchString(s.TimeoutMinutes) {
		j.lost(label, "timeout-minutes uses ${{ }}; only the job's timeout is applied")
	}
	if exprRe.MatchString(s.ContinueOnError) {
		j.lost(label, "continue-on-error uses ${{ }}; a failure of this step fails the job")
	}
	j.cmds = append(j.cmds, stepScript(s, j.job.Dir, func(what string) { j.lost(label, what+replaced) }))
	j.used = append(j.used, s.Run)
	for _, v := range s.Env {
		j.used = append(j.used, v)
	}
}

// finish writes the script. It reports false for a job with nothing to run.
func (j *jobImport) finish() bool {
	job := &j.job
	if len(j.cmds) == 0 {
		j.lost("", "no translatable steps")
		return false
	}
	job.Image = cmp.Or(job.Image, "base")
	if j.from.TimeoutMinutes > 0 {
		job.Timeout = fmt.Sprintf("%dm", j.from.TimeoutMinutes)
	}
	job.Run = jobScript(j.exports, j.late, j.cmds, job.Dir, cmp.Or(j.os(), "Linux"))
	for name, v := range map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_JOB": j.id, "GITHUB_WORKFLOW": j.title} {
		job.Env[name] = v
	}
	for _, m := range secretRe.FindAllStringSubmatch(strings.Join(j.used, "\n"), -1) {
		if m[1] != "GITHUB_TOKEN" {
			job.Secrets = appendUnique(job.Secrets, m[1])
		}
	}
	sort.Strings(job.Secrets)
	return true
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}
