package fleet

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
)

// Finding is one thing about a job that uses a runner of one's own.
type Finding struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Job     string `json:"job"`
	Kind    string `json:"kind"` // fork | labels | timeout | called
	Problem bool   `json:"problem"`
	Text    string `json:"text"`
}

// Report is what CheckWorkflows saw.
type Report struct {
	Files    int       `json:"files"`
	Jobs     int       `json:"jobs"` // that can reach a runner of one's own
	Findings []Finding `json:"findings"`
}

// GitLabFork is true for a merge request from a fork. GitLab runs those in the fork, but
// a member can start one in the project itself.
const GitLabFork = `$CI_PIPELINE_SOURCE == "merge_request_event" && $CI_MERGE_REQUEST_SOURCE_PROJECT_ID != $CI_PROJECT_ID`

// Guard keeps a job that others could start with a fork's pull request off the runner.
const Guard = "github.event_name != 'pull_request' || " + sameRepo

const (
	sameRepo = "github.event.pull_request.head.repo.full_name == github.repository"
	notFork  = "github.event.pull_request.head.repo.fork == false"
	notPull  = "github.event_name != 'pull_request'"
)

type workflow struct {
	On   yaml.Node            `yaml:"on"`
	Jobs map[string]yaml.Node `yaml:"jobs"`
}

type job struct {
	If       string    `yaml:"if"`
	RunsOn   yaml.Node `yaml:"runs-on"`
	Timeout  any       `yaml:"timeout-minutes"`
	Uses     string    `yaml:"uses"`
	Strategy yaml.Node `yaml:"strategy"`
}

// ErrNoWorkflows says that a project has nothing to check.
var ErrNoWorkflows = errors.New("no workflows")

// CheckWorkflows reads the workflows of the project at root and reports the jobs that a
// fork could send to a runner of one's own, that no pool would take, or that have no
// time limit.
func CheckWorkflows(root string, pools []Pool) (*Report, error) {
	out := &Report{Findings: []Finding{}}
	for _, pattern := range []string{".github/workflows/*.yml", ".github/workflows/*.yaml", ".gitea/workflows/*.yml", ".gitea/workflows/*.yaml", ".forgejo/workflows/*.yml", ".forgejo/workflows/*.yaml"} {
		files, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				return nil, exitcode.New(exitcode.Environment, "%v", err)
			}
			var w workflow
			if err := yaml.Unmarshal(raw, &w); err != nil {
				return nil, exitcode.New(exitcode.ConfigError, "%s: %v", file, err)
			}
			out.Files++
			name := path.Join(path.Dir(pattern), filepath.Base(file))
			if err := out.read(name, w, pools); err != nil {
				return nil, exitcode.New(exitcode.ConfigError, "%s: %v", file, err)
			}
		}
	}
	if out.Files == 0 {
		return nil, exitcode.New(exitcode.Usage, "%s has %w in .github/workflows, .gitea/workflows or .forgejo/workflows", root, ErrNoWorkflows)
	}
	return out, nil
}

func (r *Report) read(file string, w workflow, pools []Pool) error {
	events := words(&w.On)
	ids := make([]string, 0, len(w.Jobs))
	for id := range w.Jobs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		node := w.Jobs[id]
		var j job
		if err := node.Decode(&j); err != nil {
			return fmt.Errorf("job %s: %w", id, err)
		}
		if j.Uses != "" && !strings.HasPrefix(j.Uses, "./") {
			r.Findings = append(r.Findings, Finding{File: file, Line: node.Line, Job: id, Kind: "called",
				Text: "it calls " + report.Plain(j.Uses) + ", which is not in this project; check there that it does not use a runner of your own"})
		}
		labels, own := ownRunner(j)
		atGitHub := strings.HasPrefix(file, ".github/")
		if !own && atGitHub { // Gitea and Forgejo have no runners but one's own
			continue
		}
		r.Jobs++
		add := func(kind string, problem bool, text string) {
			r.Findings = append(r.Findings, Finding{File: file, Line: node.Line, Job: id, Kind: kind, Problem: problem, Text: text})
		}
		if !guarded(j.If, events) {
			add("fork", true, "a pull request from a fork could run its code on this runner; add the condition that `probaci runners snippet` prints")
		}
		if len(labels) > 0 && len(pools) > 0 && !slices.ContainsFunc(pools, func(p Pool) bool { return p.takes(labels) }) {
			add("labels", true, "no pool has all of its labels ("+strings.Join(labels, ", ")+"), so it would wait")
		}
		if j.Timeout == nil {
			text := "it has no timeout-minutes, so it can hold a runner for 6 hours"
			if !atGitHub {
				text = "it has no timeout-minutes, so it can hold a runner for as long as the pool allows"
			}
			add("timeout", false, text)
		}
	}
	return nil
}

func (p Pool) takes(labels []string) bool {
	for _, l := range labels {
		if !slices.ContainsFunc(p.Labels, func(have string) bool { return strings.EqualFold(have, l) }) {
			return false
		}
	}
	return true
}

// hostedRe is how the labels of GitHub's own runners begin.
var hostedRe = regexp.MustCompile(`(?i)^(ubuntu|windows|macos)-`)

// matrixRe is a label that is one value of the matrix and nothing else.
var matrixRe = regexp.MustCompile(`^\s*\$\{\{\s*matrix\.([A-Za-z0-9_-]+)\s*\}\}\s*$`)

// ownRunner says whether a job can reach a runner of one's own, and the labels it asks
// for where the file states them all. A runner that the file does not name is taken for
// one, and so is a label that is not one of GitHub's.
func ownRunner(j job) (labels []string, own bool) {
	if j.RunsOn.Kind == yaml.MappingNode {
		return nil, true // a runner group
	}
	stated := true
	for _, a := range words(&j.RunsOn) {
		if !strings.Contains(a, "${{") {
			labels = append(labels, a)
			own = own || !hostedRe.MatchString(a)
			continue
		}
		stated = false
		key := matrixRe.FindStringSubmatch(a)
		if key == nil {
			own = true
			continue
		}
		values := under(&j.Strategy, key[1])
		own = own || len(values) == 0 || slices.ContainsFunc(values, func(v string) bool { return !hostedRe.MatchString(v) })
	}
	if !stated {
		labels = nil
	}
	return labels, own
}

// under is every scalar that n has below the key, at any depth.
func under(n *yaml.Node, key string) []string {
	var out []string
	if n.Kind == yaml.AliasNode {
		return under(n.Alias, key)
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 1 && n.Content[i-1].Value == key {
			out = append(out, words(c)...)
			continue
		}
		out = append(out, under(c, key)...)
	}
	return out
}

// words is every scalar and key in n.
func words(n *yaml.Node) []string {
	if n.Kind == yaml.ScalarNode {
		return []string{n.Value}
	}
	if n.Kind == yaml.AliasNode {
		return words(n.Alias)
	}
	var out []string
	for _, c := range n.Content {
		out = append(out, words(c)...)
	}
	return out
}

// guarded says whether cond surely keeps a fork's pull request away. It knows a few
// forms, and calls anything else unguarded. A workflow that others call is taken for one
// that a pull request starts.
func guarded(cond string, events []string) bool {
	pull, other := false, false
	for _, e := range events {
		pull = pull || e == "pull_request" || e == "workflow_call"
		other = other || strings.HasPrefix(e, "pull_request_")
	}
	if !pull && !other {
		return true
	}
	known := []string{sameRepo, notFork}
	if !other {
		// pull_request_target and pull_request_review have names of their own, so this
		// would let them in.
		for _, g := range []string{sameRepo, notFork} {
			known = append(known, notPull+" || "+g, g+" || "+notPull)
		}
	}
	cond = strings.TrimSpace(cond)
	if inner, ok := strings.CutPrefix(cond, "${{"); ok {
		cond = strings.TrimSuffix(inner, "}}")
	}
	if strings.Contains(cond, "${{") || strings.Contains(cond, "}}") {
		return false // text around an expression, which GitHub always takes for true
	}
	cond = bare(strings.Join(strings.Fields(cond), " "))
	if slices.Contains(known, cond) {
		return true
	}
	if len(split(cond, "||")) > 1 {
		return false
	}
	return slices.ContainsFunc(split(cond, "&&"), func(part string) bool { return slices.Contains(known, bare(part)) })
}

// split cuts at op outside brackets and quotes.
func split(s, op string) []string {
	var out []string
	depth, quoted, from := 0, false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\'':
			quoted = !quoted
		case quoted:
		case s[i] == '(':
			depth++
		case s[i] == ')':
			depth--
		case depth == 0 && strings.HasPrefix(s[i:], op):
			out = append(out, strings.TrimSpace(s[from:i]))
			i += len(op) - 1
			from = i + 1
		}
	}
	return append(out, strings.TrimSpace(s[from:]))
}

// bare takes away brackets around the whole of s.
func bare(s string) string {
	for s = strings.TrimSpace(s); strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")"); s = strings.TrimSpace(s[1 : len(s)-1]) {
		depth := 0
		for i := 0; i < len(s)-1; i++ {
			switch s[i] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				return s // the first bracket closes before the end
			}
		}
	}
	return s
}

// Snippet is a job that uses the pool.
func Snippet(p Pool, c Connection) string {
	limit, _ := time.ParseDuration(p.Timeout) // checked when the pool was read
	if c.Platform == "gitlab" {
		tags := ""
		if len(p.Labels) > 0 {
			tags = fmt.Sprintf("  tags: [%s]\n", strings.Join(p.Labels, ", "))
		}
		return fmt.Sprintf(`test:
%s  timeout: %d minutes
  rules:
    - if: %s
      when: never
    - if: $CI_PIPELINE_SOURCE == "merge_request_event" || $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:
    - make test
`, tags, int(limit.Minutes()), GitLabFork)
	}
	if c.Platform == "woodpecker" {
		labels, image := "", "docker.io/library/debian:stable"
		for i, l := range p.Labels {
			if i == 0 {
				labels = "labels:\n"
			}
			key, value, _ := strings.Cut(l, "=")
			labels += fmt.Sprintf("  %s: %q\n", key, value)
		}
		if base, _, _ := FindImage(p.Base()); base.Runs() == "macos" {
			image = "bash" // steps run in the VM itself, and this names the shell
		}
		return labels + fmt.Sprintf(`when:
  - event: pull_request
  - event: push
    branch: ${CI_REPO_DEFAULT_BRANCH}
steps:
  - name: test
    image: %s
    commands:
      - make test
`, image)
	}
	switch c.Platform {
	case "buildkite":
		out := "steps:\n  - label: test\n    command: make test\n    timeout_in_minutes: " + strconv.Itoa(int(limit.Minutes())) + "\n    agents:\n"
		for _, l := range p.Labels {
			key, value, _ := strings.Cut(l, "=")
			out += fmt.Sprintf("      %s: %q\n", key, cmp.Or(value, "true"))
		}
		return out
	case "azure":
		_, pool := c.parts()
		demands := ""
		for i, l := range p.Labels {
			if i == 0 {
				demands = "  demands:\n"
			}
			demands += "    - " + strings.Replace(l, "=", " -equals ", 1) + "\n"
		}
		return fmt.Sprintf(`pool:
  name: %s
%sjobs:
  - job: test
    timeoutInMinutes: %d
    steps:
      - checkout: self
        persistCredentials: false
      - script: make test
`, pool, demands, int(limit.Minutes()))
	case "circleci":
		return fmt.Sprintf(`version: 2.1
jobs:
  test:
    machine: true
    resource_class: %s
    steps:
      - checkout
      - run: make test
workflows:
  test:
    jobs: [test]
`, c.Org)
	}
	checkout := "actions/checkout@v7"
	if c.Platform != "github" {
		checkout = "https://github.com/" + checkout // else the server says where that is
	}
	return fmt.Sprintf(`jobs:
  test:
    if: %s
    runs-on: [%s]
    timeout-minutes: %d
    steps:
      - uses: %s
        with:
          persist-credentials: false
`, Guard, strings.Join(p.Labels, ", "), int(limit.Minutes()), checkout)
}
