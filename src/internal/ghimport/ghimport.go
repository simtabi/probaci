// Package ghimport translates GitHub Actions workflows into local-ci jobs.
//
// local-ci translates rather than calling act. act needs the host Docker socket,
// multi-gigabyte runner images to be faithful, and cannot run macOS or Windows
// runners; and a job run through act is opaque to local-ci, so its reports,
// guardrails and secret masking would not apply. Translation keeps every job
// inside local-ci's own isolation and reporting, and what cannot be translated is
// listed rather than silently dropped.
package ghimport

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/simtabi/local-ci/src/internal/config"
)

// Unmapped is a workflow element local-ci could not translate.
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
	Matrix    []config.MatrixEntry      `json:"matrix,omitempty"`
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
	jobKeys      = []string{"name", "runs-on", "uses", "with", "secrets", "if", "env", "strategy", "services", "container", "steps", "defaults", "timeout-minutes"}
	strategyKeys = []string{"matrix", "fail-fast"}
	serviceKeys  = []string{"image", "env"}
	stepKeys     = []string{"id", "name", "uses", "run", "with", "env", "if", "working-directory", "shell", "continue-on-error", "timeout-minutes"}
	// The snapshot is a full checkout of what is being tested, without credentials.
	checkoutKeys = []string{"fetch-depth", "fetch-tags", "persist-credentials", "clean", "show-progress", "set-safe-directory", "token", "ssh-key"}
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
	Env      map[string]string `yaml:"env"`
	Strategy struct {
		Matrix yaml.Node `yaml:"matrix"`
	} `yaml:"strategy"`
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
}

// Actions that local-ci replaces with its own behaviour, mapped to an image key
// (empty when the action just becomes a no-op).
var known = map[string]string{
	"actions/checkout":                       "", // the run snapshot is the checkout
	"actions/cache":                          "", // local-ci keeps its own locked caches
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
}

// Actions with a direct command equivalent.
var asCommand = map[string]string{
	"golangci/golangci-lint-action": "golangci-lint run",
	"gitleaks/gitleaks-action":      "gitleaks git --redact",
	"ludeeus/action-shellcheck":     "shellcheck $(git ls-files '*.sh')",
	"hadolint/hadolint-action":      "hadolint Dockerfile",
}

var secretRe = regexp.MustCompile(`\$\{\{\s*secrets\.([A-Za-z0-9_]+)\s*\}\}`)
var exprRe = regexp.MustCompile(`(?s)\$\{\{.*?\}\}`)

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

// condition says whether a step with this if: runs locally, and what to report.
// Locally a job stops at its first failure, so a step for failures never runs.
func condition(cond string) (runs bool, note string) {
	c := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(cond), "${{"), "}}"))
	c = strings.ReplaceAll(strings.ReplaceAll(c, "!cancelled()", "always()"), "!failure()", "success()")
	switch {
	case c == "" || c == "success()":
		return true, ""
	case (strings.Contains(c, "failure()") || strings.Contains(c, "cancelled()")) && !strings.Contains(c, "||"):
		return false, "left out: it runs only after a failure (if: " + cond + ")"
	case c == "always()":
		return true, "if: always(): locally the step is skipped when an earlier one fails"
	}
	return true, "if: " + cond + " is not evaluated; the step always runs locally"
}

// Import reads every workflow under root/.github/workflows.
func Import(root string) (*Result, error) {
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	sort.Strings(files)
	res := &Result{Services: map[string]config.Service{}}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		res.Workflows = append(res.Workflows, filepath.Base(f))
		res.importWorkflow(filepath.Base(f), raw)
	}
	sort.Strings(res.Secrets)
	if len(res.Services) == 0 {
		res.Services = nil
	}
	return res, nil
}

func (res *Result) importWorkflow(base string, raw []byte) {
	var wf workflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Reason: "unparseable YAML: " + err.Error()})
		return
	}
	var top yaml.Node
	if yaml.Unmarshal(raw, &top) == nil && len(top.Content) > 0 {
		for _, k := range otherKeys(top.Content[0], workflowKeys) {
			res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Reason: k + unused})
		}
	}
	decoded := false
	for _, id := range slices.Sorted(maps.Keys(wf.Jobs)) {
		node := wf.Jobs[id]
		j := &jobImport{res: res, workflow: base, id: id, name: strings.TrimSuffix(strings.TrimSuffix(base, ".yml"), ".yaml") + ":" + id}
		decoded = j.read(&wf, &node) || decoded
	}
	if decoded {
		for _, m := range secretRe.FindAllStringSubmatch(string(raw), -1) {
			if m[1] != "GITHUB_TOKEN" {
				res.Secrets = appendUnique(res.Secrets, m[1])
			}
		}
	}
}

// jobImport is one workflow job on its way to a local-ci job.
type jobImport struct {
	res      *Result
	workflow string // file name
	id       string
	name     string // workflow:id
	from     workflowJob
	job      config.Job
	axes     map[string]any // of its matrix
	exports  []string       // variables that hold a secret, set in the script where the shell has it
	cmds     []string
	used     []string // text whose secrets the job needs
}

func (j *jobImport) lost(step, reason string) {
	j.res.Unmapped = append(j.res.Unmapped, Unmapped{Workflow: j.workflow, Job: j.id, Step: step, Reason: reason})
}

// read translates the job in node. It reports whether the job could be decoded.
func (j *jobImport) read(wf *workflow, node *yaml.Node) bool {
	matrix, computed := firstMatrix(node)
	substitute(node, matrix)
	if err := node.Decode(&j.from); err != nil {
		j.lost("", "cannot be read: "+err.Error())
		return false
	}
	run := &j.from.Defaults.Run
	run.WorkingDirectory = cmp.Or(run.WorkingDirectory, wf.Defaults.Run.WorkingDirectory)
	run.Shell = cmp.Or(run.Shell, wf.Defaults.Run.Shell)
	for _, k := range ignoredInJob(node) {
		j.lost("", k+unused)
	}
	_ = j.from.Strategy.Matrix.Decode(&j.axes) // a computed matrix is reported below
	for _, k := range computed {
		j.lost("", k+" is computed when the workflow runs; its values are empty here")
	}
	if j.from.Uses != "" {
		j.lost("", "reusable workflow call ("+j.from.Uses+"); import that workflow's file instead")
		return true
	}
	if j.from.Container != nil {
		j.lost("", "job container: set image: on the imported job by hand")
	}
	if j.from.If != "" {
		j.lost("", "job-level if: is not evaluated; the job always runs locally")
	}
	j.job = config.Job{Name: "gha:" + j.name, Kind: "custom", Tiers: []string{"full"}, Network: "registry", Dir: run.WorkingDirectory, Env: map[string]string{}}
	j.env(wf.Env)
	j.platforms()
	j.services()
	for i, s := range j.from.Steps {
		label := s.Name
		if label == "" {
			label = fmt.Sprintf("step %d", i+1)
		}
		if s.Uses != "" {
			j.action(label, s)
		} else if s.Run != "" {
			j.command(label, s)
		}
	}
	j.finish(wf)
	return true
}

// env sets the variables of the workflow and the job.
func (j *jobImport) env(outer map[string]string) {
	env := maps.Clone(outer)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, j.from.Env)
	for _, k := range sortedKeys(env) {
		if hasOtherExpr(env[k]) {
			j.lost("", "env "+k+replaced)
		}
		if secretRe.MatchString(env[k]) {
			j.exports = append(j.exports, "export "+k+"="+shellValue(env[k]))
			j.used = append(j.used, env[k])
		} else {
			j.job.Env[k] = exprRe.ReplaceAllString(env[k], "")
		}
	}
}

// platforms reports what the job's runner and matrix need that a local run lacks.
func (j *jobImport) platforms() {
	runsOn := fmt.Sprint(j.from.RunsOn)
	if all, ok := j.axes["os"]; ok {
		runsOn += " " + fmt.Sprint(all)
	}
	if strings.Contains(runsOn, "macos") || strings.Contains(runsOn, "windows") {
		j.lost("", "runs-on "+runsOn+": needs a VM; add one under vms: and set vm: on this job")
	}
	for _, k := range slices.Sorted(maps.Keys(j.axes)) {
		if k == "os" {
			j.res.Matrix = append(j.res.Matrix, config.MatrixEntry{Name: "gha-" + strings.ReplaceAll(j.name, ":", "-")})
		} else if k != "include" && k != "exclude" {
			j.lost("", "matrix key "+k+": local-ci runs the first value only; add matrix: entries for the rest")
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
		j.res.Services[name] = config.Service{Image: s.Image, Env: s.Env}
		j.job.Services = append(j.job.Services, name)
	}
}

// action replaces a step that uses an action.
func (j *jobImport) action(label string, s step) {
	action := strings.SplitN(s.Uses, "@", 2)[0]
	if cmd, ok := asCommand[action]; ok {
		j.cmds = append(j.cmds, cmd)
		img := "tools"
		if action == "golangci/golangci-lint-action" {
			img = "golang"
			j.lost(label, "golangci-lint is not in the golang image; set image: to one that has it")
		}
		j.job.Image = cmp.Or(j.job.Image, img)
		return
	}
	switch action {
	case "actions/checkout":
		for _, k := range slices.Sorted(maps.Keys(s.With)) {
			if !slices.Contains(checkoutKeys, k) {
				j.lost(label, "checkout "+k+" is not used: the job gets the project as it is here")
			}
		}
	case "actions/download-artifact":
		j.lost(label, "files from another job are not there: each job works in its own copy of the project; build them again in this job, or set runner.workspace: shared")
	}
	img, ok := known[action]
	switch {
	case ok:
		j.job.Image = cmp.Or(j.job.Image, img)
	case strings.HasPrefix(action, "./"):
		j.lost(label, "local composite action "+action+": inline its run steps")
	default:
		j.lost(label, "third-party action "+s.Uses+" has no local equivalent")
	}
}

// command adds a step that runs commands.
func (j *jobImport) command(label string, s step) {
	s.Shell = cmp.Or(s.Shell, j.from.Defaults.Run.Shell)
	if s.Shell != "" && s.Shell != "bash" && s.Shell != "sh" {
		j.lost(label, "shell "+s.Shell+" is not supported in Linux containers")
		return
	}
	runs, note := condition(s.If)
	if note != "" {
		j.lost(label, note)
	}
	if !runs {
		return
	}
	if s.TimeoutMinutes != "" {
		j.lost(label, "timeout-minutes on a step is not applied; the job's timeout is")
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

// finish writes the script and adds the job to the result.
func (j *jobImport) finish(wf *workflow) {
	job := &j.job
	if len(j.cmds) == 0 {
		j.lost("", "no translatable steps")
		return
	}
	job.Image = cmp.Or(job.Image, "base")
	if j.from.TimeoutMinutes > 0 {
		job.Timeout = fmt.Sprintf("%dm", j.from.TimeoutMinutes)
	}
	job.Run = jobScript(j.exports, j.cmds, job.Dir)
	for name, v := range map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_JOB": j.id, "GITHUB_WORKFLOW": cmp.Or(wf.Name, ".github/workflows/"+j.workflow)} {
		if strings.Contains(job.Run, name) {
			job.Env[name] = v
		}
	}
	if len(job.Env) == 0 {
		job.Env = nil
	}
	for _, m := range secretRe.FindAllStringSubmatch(strings.Join(j.used, "\n"), -1) {
		if m[1] != "GITHUB_TOKEN" {
			job.Secrets = appendUnique(job.Secrets, m[1])
		}
	}
	sort.Strings(job.Secrets)
	j.res.Jobs = append(j.res.Jobs, *job)
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}
