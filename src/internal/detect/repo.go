package detect

import "github.com/simtabi/probaci/src/internal/commitlint"

// CIPlatform is a hosted CI system the project has files for.
type CIPlatform struct {
	Name  string   `json:"name"`
	Files []string `json:"files"`
	// Lint is how probaci checks those files: "actionlint" reads the workflow,
	// "syntax" only proves the YAML parses, "none" means they are only detected.
	Lint string `json:"lint"`
}

func ciPlatforms(t Tree) []CIPlatform {
	var out []CIPlatform
	add := func(name, lint string, globs ...[2]string) {
		var files []string
		for _, g := range globs {
			files = append(files, t.Glob(g[0], g[1])...)
		}
		if len(files) > 0 {
			out = append(out, CIPlatform{Name: name, Files: files, Lint: lint})
		}
	}
	add("github", "actionlint", [2]string{".github/workflows", "*.y*ml"})
	add("gitea", "actionlint", [2]string{".gitea/workflows", "*.y*ml"})
	add("forgejo", "actionlint", [2]string{".forgejo/workflows", "*.y*ml"})
	add("gitlab", "syntax", [2]string{".", ".gitlab-ci.yml"})
	add("circleci", "syntax", [2]string{".circleci", "config.yml"})
	add("drone", "syntax", [2]string{".", ".drone.y*ml"})
	add("woodpecker", "syntax", [2]string{".", ".woodpecker.y*ml"}, [2]string{".woodpecker", "*.y*ml"})
	add("travis", "syntax", [2]string{".", ".travis.yml"})
	add("azure", "syntax", [2]string{".", "azure-pipelines.y*ml"})
	add("bitbucket", "syntax", [2]string{".", "bitbucket-pipelines.yml"})
	add("buildkite", "syntax", [2]string{".buildkite", "pipeline.y*ml"})
	add("jenkins", "none", [2]string{".", "Jenkinsfile"})
	return out
}

// repoDetector suggests the checks that belong to the repository, not to one
// language: its CI files, its YAML and its commit messages.
type repoDetector struct{}

func (repoDetector) Name() string { return "repo" }

func (repoDetector) Detect(t Tree, dir string) (*Package, bool) {
	if dir != "." {
		return nil, false
	}
	p := &Package{Languages: []string{}, Image: "tools"}
	pinned := false
	for _, ci := range ciPlatforms(t) {
		c := Check{Name: "workflow-lint-" + ci.Name, Kind: KindLint, Tiers: pc, Paths: ci.Files}
		switch ci.Lint {
		case "actionlint":
			pinned = true
			folder := "." + ci.Name
			// A glob, so a workflow added later is checked too.
			c.Tool, c.Paths = "actionlint", []string{folder + "/**"}
			c.Run = "actionlint -oneline "
			if cfg := folder + "/actionlint.yaml"; t.Exists(cfg) {
				c.Run += "-config-file " + cfg + " "
			}
			c.Run += folder + "/workflows/*.y*ml"
		case "syntax":
			c.Tool = "yamllint"
			c.Run = "yamllint -f parsable -d '{rules: {}}'"
			for _, f := range ci.Files {
				c.Run += " " + shellArg(f)
			}
		default:
			continue
		}
		p.Checks = append(p.Checks, c)
	}
	if pinned {
		p.Checks = append(p.Checks, Check{Name: "versions", Kind: KindLint, Builtin: "versions", Tiers: pp})
	}
	for _, f := range []string{".yamllint", ".yamllint.yml", ".yamllint.yaml"} {
		if t.Exists(f) {
			p.Checks = append(p.Checks, Check{Name: "yaml-lint", Kind: KindLint, Run: "yamllint -f parsable .", Tool: "yamllint", Tiers: pc, Paths: []string{"**/*.yml", "**/*.yaml", ".yamllint*"}})
			break
		}
	}
	if t.Exists(".pre-commit-config.yaml") {
		p.Checks = append(p.Checks, Check{Name: "pre-commit", Kind: KindLint, Run: preCommit, Tool: "pre-commit", Image: "python-full", Tiers: pp, Network: "registry"})
	}
	if commitlint.Find(t.Root) != "" {
		p.Checks = append(p.Checks, Check{Name: "commitlint", Kind: KindLint, Builtin: "commitlint", Tiers: pp})
	}
	return p, len(p.Checks) > 0
}

// preCommit needs a git history, which a run leaves out. The branch has a name that no hook
// refuses commits on.
const preCommit = `if [ ! -e .git ]; then
  export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
  git init --quiet --initial-branch=probaci && git add --all
fi
pre-commit run --all-files --show-diff-on-failure --color never`

// semgrepDetector adds static security analysis where the project has its own
// Semgrep rules. probaci ships none: Semgrep's rules may not be redistributed.
// Git's list of files is not used: a run's snapshot is in a folder git ignores,
// where Semgrep would find nothing, and has no ignored files itself.
type semgrepDetector struct{}

func (semgrepDetector) Name() string { return "semgrep" }

func (semgrepDetector) Detect(t Tree, dir string) (*Package, bool) {
	if dir != "." {
		return nil, false
	}
	for _, rules := range []string{".semgrep.yml", ".semgrep.yaml", ".semgrep", "semgrep.yml", "semgrep.yaml"} {
		if t.Exists(rules) {
			return &Package{Languages: []string{}, Image: "semgrep", Checks: []Check{{
				Name: "sast", Kind: KindSAST, Tool: "semgrep", Tiers: []string{TierFull}, Network: "none",
				Run:   `semgrep scan --error --metrics off --disable-version-check --no-git-ignore --config ` + rules + ` --sarif --sarif-output "$PROBACI_OUT/semgrep.sarif" .`,
				SARIF: "$PROBACI_OUT/semgrep.sarif",
			}}}, true
		}
	}
	return nil, false
}
