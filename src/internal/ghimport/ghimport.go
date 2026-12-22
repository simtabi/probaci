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
	secrets := map[string]bool{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		base := filepath.Base(f)
		res.Workflows = append(res.Workflows, base)
		var wf workflow
		if err := yaml.Unmarshal(raw, &wf); err != nil {
			res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Reason: "unparseable YAML: " + err.Error()})
			continue
		}
		var top yaml.Node
		if yaml.Unmarshal(raw, &top) == nil && len(top.Content) > 0 {
			for _, k := range otherKeys(top.Content[0], workflowKeys) {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Reason: k + unused})
			}
		}
		wfName := strings.TrimSuffix(strings.TrimSuffix(base, ".yml"), ".yaml")
		jobIDs := make([]string, 0, len(wf.Jobs))
		for id := range wf.Jobs {
			jobIDs = append(jobIDs, id)
		}
		sort.Strings(jobIDs)
		for _, id := range jobIDs {
			node := wf.Jobs[id]
			matrix, computed := firstMatrix(&node)
			substitute(&node, matrix)
			var j workflowJob
			if err := node.Decode(&j); err != nil {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "cannot be read: " + err.Error()})
				continue
			}
			j.Defaults.Run.WorkingDirectory = cmp.Or(j.Defaults.Run.WorkingDirectory, wf.Defaults.Run.WorkingDirectory)
			j.Defaults.Run.Shell = cmp.Or(j.Defaults.Run.Shell, wf.Defaults.Run.Shell)
			for _, k := range ignoredInJob(&node) {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: k + unused})
			}
			var axes map[string]any
			_ = j.Strategy.Matrix.Decode(&axes) // a computed matrix is reported below
			for _, k := range computed {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: k + " is computed when the workflow runs; its values are empty here"})
			}
			for _, m := range secretRe.FindAllStringSubmatch(string(raw), -1) {
				secrets[m[1]] = true
			}
			if j.Uses != "" {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "reusable workflow call (" + j.Uses + "); import that workflow's file instead"})
				continue
			}
			if j.Container != nil {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "job container: set image: on the imported job by hand"})
			}
			if j.If != "" {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "job-level if: is not evaluated; the job always runs locally"})
			}
			runsOn := fmt.Sprint(j.RunsOn)
			if all, ok := axes["os"]; ok {
				runsOn += " " + fmt.Sprint(all)
			}
			job := config.Job{Name: "gha:" + wfName + ":" + id, Kind: "custom", Tiers: []string{"full"}, Network: "registry", Dir: j.Defaults.Run.WorkingDirectory, Env: map[string]string{}}
			lost := func(step, reason string) {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Step: step, Reason: reason})
			}
			env := maps.Clone(wf.Env)
			if env == nil {
				env = map[string]string{}
			}
			maps.Copy(env, j.Env)
			used := []string{}
			// A value that holds a secret is set in the script, where the shell has it.
			var exports []string
			for _, k := range sortedKeys(env) {
				if hasOtherExpr(env[k]) {
					lost("", "env "+k+replaced)
				}
				if secretRe.MatchString(env[k]) {
					exports = append(exports, "export "+k+"="+shellValue(env[k]))
					used = append(used, env[k])
				} else {
					job.Env[k] = exprRe.ReplaceAllString(env[k], "")
				}
			}
			if strings.Contains(runsOn, "macos") || strings.Contains(runsOn, "windows") {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "runs-on " + runsOn + ": needs a VM; add one under vms: and set vm: on this job"})
			}
			if len(axes) > 0 {
				for k := range axes {
					if k == "os" {
						res.Matrix = append(res.Matrix, config.MatrixEntry{Name: "gha-" + wfName + "-" + id})
					} else if k != "include" && k != "exclude" {
						res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "matrix key " + k + ": local-ci runs the first value only; add matrix: entries for the rest"})
					}
				}
			}
			for name, s := range j.Services {
				for _, k := range sortedKeys(s.Env) {
					if exprRe.MatchString(s.Env[k]) {
						lost("", "service "+name+": env "+k+" uses ${{ }} and is kept as text; set a value by hand")
					}
				}
				res.Services[name] = config.Service{Image: s.Image, Env: s.Env}
				job.Services = append(job.Services, name)
			}
			var cmds []string
			for i, s := range j.Steps {
				label := s.Name
				if label == "" {
					label = fmt.Sprintf("step %d", i+1)
				}
				if s.Uses != "" {
					action := strings.SplitN(s.Uses, "@", 2)[0]
					if cmd, ok := asCommand[action]; ok {
						cmds = append(cmds, cmd)
						img := "tools"
						if action == "golangci/golangci-lint-action" {
							img = "golang"
							lost(label, "golangci-lint is not in the golang image; set image: to one that has it")
						}
						if job.Image == "" {
							job.Image = img
						}
						continue
					}
					if action == "actions/checkout" {
						for _, k := range slices.Sorted(maps.Keys(s.With)) {
							if !slices.Contains(checkoutKeys, k) {
								lost(label, "checkout "+k+" is not used: the job gets the project as it is here")
							}
						}
					}
					if action == "actions/download-artifact" {
						lost(label, "files from another job are not there: each job works in its own copy of the project; build them again in this job, or set runner.workspace: shared")
					}
					if img, ok := known[action]; ok {
						if img != "" && job.Image == "" {
							job.Image = img
						}
						continue
					}
					if strings.HasPrefix(action, "./") {
						res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Step: label, Reason: "local composite action " + action + ": inline its run steps"})
						continue
					}
					res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Step: label, Reason: "third-party action " + s.Uses + " has no local equivalent"})
					continue
				}
				if s.Run == "" {
					continue
				}
				if s.Shell == "" {
					s.Shell = j.Defaults.Run.Shell
				}
				if s.Shell != "" && s.Shell != "bash" && s.Shell != "sh" {
					res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Step: label, Reason: "shell " + s.Shell + " is not supported in Linux containers"})
					continue
				}
				runs, note := condition(s.If)
				if note != "" {
					lost(label, note)
				}
				if !runs {
					continue
				}
				if s.TimeoutMinutes != "" {
					lost(label, "timeout-minutes on a step is not applied; the job's timeout is")
				}
				if exprRe.MatchString(s.ContinueOnError) {
					lost(label, "continue-on-error uses ${{ }}; a failure of this step fails the job")
				}
				cmds = append(cmds, stepScript(s, job.Dir, func(what string) { lost(label, what+replaced) }))
				used = append(used, s.Run)
				for _, v := range s.Env {
					used = append(used, v)
				}
			}
			if len(job.Env) == 0 {
				job.Env = nil
			}
			if len(cmds) == 0 {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "no translatable steps"})
				continue
			}
			if job.Image == "" {
				job.Image = "base"
			}
			if j.TimeoutMinutes > 0 {
				job.Timeout = fmt.Sprintf("%dm", j.TimeoutMinutes)
			}
			job.Run = jobScript(exports, cmds, job.Dir)
			for name, v := range map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_JOB": id, "GITHUB_WORKFLOW": cmp.Or(wf.Name, ".github/workflows/"+base)} {
				if strings.Contains(job.Run, name) {
					if job.Env == nil {
						job.Env = map[string]string{}
					}
					job.Env[name] = v
				}
			}
			for _, m := range secretRe.FindAllStringSubmatch(strings.Join(used, "\n"), -1) {
				if m[1] != "GITHUB_TOKEN" {
					job.Secrets = appendUnique(job.Secrets, m[1])
				}
			}
			sort.Strings(job.Secrets)
			res.Jobs = append(res.Jobs, job)
		}
	}
	for s := range secrets {
		if s != "GITHUB_TOKEN" {
			res.Secrets = append(res.Secrets, s)
		}
	}
	sort.Strings(res.Secrets)
	if len(res.Services) == 0 {
		res.Services = nil
	}
	return res, nil
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}
