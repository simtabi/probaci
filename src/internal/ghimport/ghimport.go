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
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	Name string                 `yaml:"name"`
	Env  map[string]string      `yaml:"env"`
	Jobs map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	Name     string            `yaml:"name"`
	RunsOn   any               `yaml:"runs-on"`
	Uses     string            `yaml:"uses"`
	If       string            `yaml:"if"`
	Env      map[string]string `yaml:"env"`
	Strategy struct {
		Matrix map[string]any `yaml:"matrix"`
	} `yaml:"strategy"`
	Services map[string]struct {
		Image string            `yaml:"image"`
		Env   map[string]string `yaml:"env"`
	} `yaml:"services"`
	Container any    `yaml:"container"`
	Steps     []step `yaml:"steps"`
	Defaults  struct {
		Run struct {
			WorkingDirectory string `yaml:"working-directory"`
		} `yaml:"run"`
	} `yaml:"defaults"`
	TimeoutMinutes int `yaml:"timeout-minutes"`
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
	"golangci/golangci-lint-action":          "golang",
}

// Actions with a direct command equivalent.
var asCommand = map[string]string{
	"golangci/golangci-lint-action": "golangci-lint run",
	"gitleaks/gitleaks-action":      "gitleaks git --redact",
	"ludeeus/action-shellcheck":     "shellcheck $(git ls-files '*.sh')",
	"hadolint/hadolint-action":      "hadolint Dockerfile",
}

var secretRe = regexp.MustCompile(`\$\{\{\s*secrets\.([A-Za-z0-9_]+)\s*\}\}`)
var exprRe = regexp.MustCompile(`\$\{\{[^}]*\}\}`)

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
		wfName := strings.TrimSuffix(strings.TrimSuffix(base, ".yml"), ".yaml")
		jobIDs := make([]string, 0, len(wf.Jobs))
		for id := range wf.Jobs {
			jobIDs = append(jobIDs, id)
		}
		sort.Strings(jobIDs)
		for _, id := range jobIDs {
			j := wf.Jobs[id]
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
			if strings.Contains(runsOn, "matrix.") {
				runsOn += " " + fmt.Sprint(j.Strategy.Matrix["os"])
			}
			job := config.Job{Name: "gha:" + wfName + ":" + id, Kind: "custom", Tiers: []string{"full"}, Network: "registry", Dir: j.Defaults.Run.WorkingDirectory, Env: map[string]string{}}
			for k, v := range wf.Env {
				job.Env[k] = v
			}
			for k, v := range j.Env {
				job.Env[k] = v
			}
			if strings.Contains(runsOn, "macos") || strings.Contains(runsOn, "windows") {
				res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "runs-on " + runsOn + ": needs a VM; add one under vms: and set vm: on this job"})
			}
			if len(j.Strategy.Matrix) > 0 {
				for k := range j.Strategy.Matrix {
					if k == "os" {
						res.Matrix = append(res.Matrix, config.MatrixEntry{Name: "gha-" + wfName + "-" + id})
					} else if k != "include" && k != "exclude" {
						res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Reason: "matrix key " + k + ": local-ci runs the first value only; add matrix: entries for the rest"})
					}
				}
			}
			for name, s := range j.Services {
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
						continue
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
				if s.Shell != "" && s.Shell != "bash" && s.Shell != "sh" {
					res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Step: label, Reason: "shell " + s.Shell + " is not supported in Linux containers"})
					continue
				}
				run := secretRe.ReplaceAllString(s.Run, "$$$1")
				if exprRe.MatchString(run) {
					res.Unmapped = append(res.Unmapped, Unmapped{Workflow: base, Job: id, Step: label, Reason: "uses ${{ }} expressions; they were replaced with empty strings"})
					run = exprRe.ReplaceAllString(run, "")
				}
				if s.WorkingDirectory != "" {
					run = "(cd " + s.WorkingDirectory + " && " + strings.TrimSpace(run) + ")"
				}
				for k, v := range s.Env {
					job.Env[k] = exprRe.ReplaceAllString(v, "")
				}
				cmds = append(cmds, strings.TrimSpace(run))
			}
			for k, v := range job.Env {
				if strings.Contains(v, "${{") {
					job.Env[k] = exprRe.ReplaceAllString(v, "")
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
			job.Run = "set -e\n" + strings.Join(cmds, "\n")
			res.Jobs = append(res.Jobs, job)
		}
	}
	for s := range secrets {
		if s != "GITHUB_TOKEN" {
			res.Secrets = append(res.Secrets, s)
		}
	}
	sort.Strings(res.Secrets)
	for i := range res.Jobs {
		for _, m := range regexp.MustCompile(`\$([A-Z][A-Z0-9_]+)`).FindAllStringSubmatch(res.Jobs[i].Run, -1) {
			for _, s := range res.Secrets {
				if m[1] == s {
					res.Jobs[i].Secrets = appendUnique(res.Jobs[i].Secrets, s)
				}
			}
		}
	}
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
