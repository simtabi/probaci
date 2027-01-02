package detect

import (
	"cmp"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Commands write machine-readable reports under $PROBACI_OUT, which the runner
// creates per job, so two jobs never share a report path.

var (
	pc   = []string{TierPreCommit, TierPrePush, TierFull}
	pp   = []string{TierPrePush, TierFull}
	full = []string{TierFull}
)

// ---------- Node ----------

type nodeDetector struct{}

func (nodeDetector) Name() string { return "node" }

// nodeAlias is a version that names another package, or a folder.
var nodeAlias = regexp.MustCompile(`^(?:(?:workspace|npm):(@?[^@*^~]+)@.*|(?:file|link|portal):(\.[^#]*))$`)

type packageJSON struct {
	Name            string            `json:"name"`
	PackageManager  string            `json:"packageManager"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	Peers           map[string]string `json:"peerDependencies"`
	Optional        map[string]string `json:"optionalDependencies"`
	Workspaces      json.RawMessage   `json:"workspaces"`
	Engines         map[string]string `json:"engines"`
}

func (nodeDetector) Detect(t Tree, dir string) (*Package, bool) {
	raw := t.Read(join(dir, "package.json"))
	if raw == "" {
		return nil, false
	}
	var pj packageJSON
	if err := json.Unmarshal([]byte(raw), &pj); err != nil {
		return &Package{Languages: []string{"javascript"}, Warnings: []string{"package.json is not valid JSON: " + err.Error()}}, true
	}
	p := &Package{Name: pj.Name, Languages: []string{"javascript"}, VersionFiles: map[string]string{}, Image: "node"}
	deps := map[string]string{}
	for k, v := range pj.Dependencies {
		deps[k] = v
	}
	for k, v := range pj.DevDependencies {
		deps[k] = v
	}
	// A workspace links a package of its own whatever version is asked for, so every name
	// counts; those of no package here are dropped later.
	for _, group := range []map[string]string{deps, pj.Peers, pj.Optional} {
		for k, v := range group {
			p.DependsOn = append(p.DependsOn, k)
			if m := nodeAlias.FindStringSubmatch(v); m != nil {
				p.DependsOn = append(p.DependsOn, m[1]+m[2])
			}
		}
	}
	if _, ok := deps["typescript"]; ok || t.Exists(join(dir, "tsconfig.json")) {
		p.Languages = append(p.Languages, "typescript")
	}
	pm, locks, named := nodeManager(t, dir)
	p.Lockfiles = locks
	yarnDir, toRoot := dir, ""
	if len(locks) == 0 && named == "" {
		// A member of a workspace is installed by the workspace's manager from its lock file.
		if root, ok := workspaceRoot(t, dir); ok {
			pm, locks, named = nodeManager(t, root)
			yarnDir = root
			toRoot = "cd " + strings.TrimSuffix(strings.Repeat("../", strings.Count(below(root, dir), "/")+1), "/") + " && "
			for _, l := range locks {
				p.SharedFiles = append(p.SharedFiles, join(root, l))
			}
		}
	}
	if pm == "bun" {
		p.Image = "bun"
	}
	p.PackageManagers = []string{pm}
	for _, f := range []string{".nvmrc", ".node-version", ".tool-versions"} {
		if v := strings.TrimSpace(t.Read(join(dir, f))); v != "" {
			p.VersionFiles[f] = firstLine(v)
		}
	}
	if v := pj.Engines["node"]; v != "" {
		p.VersionFiles["package.json#engines.node"] = v
	}
	run := func(script string) string {
		switch pm {
		case "npm":
			return "npm run " + script
		case "bun":
			return "bun run " + script
		default:
			return pm + " run " + script
		}
	}
	// Yarn 1 has other options than its successors, and marks its lockfile.
	yarn1 := pm == "yarn" && (strings.HasPrefix(named, "yarn@1.") || strings.Contains(t.Read(join(yarnDir, "yarn.lock")), "# yarn lockfile v1"))
	exec := map[string]string{"npm": "npx --no-install", "pnpm": "pnpm exec", "yarn": "yarn", "bun": "bunx"}[pm]
	p.Install = map[string]string{
		"npm":  "npm ci",
		"pnpm": "pnpm install --frozen-lockfile",
		"yarn": "yarn install " + map[bool]string{true: "--frozen-lockfile", false: "--immutable"}[yarn1],
		"bun":  "bun install --frozen-lockfile",
	}[pm]
	if len(locks) == 0 {
		p.Install = pm + " install"
		p.Warnings = append(p.Warnings, "no lockfile: installs are not reproducible and the dependency audit has nothing to verify")
	}
	if pm == "npm" {
		// The members share the root's node_modules, and npm ci in a member's own folder
		// leaves only that member's packages there.
		p.Install = toRoot + p.Install
	}
	for _, tf := range []string{"vitest", "jest", "mocha", "ava", "@playwright/test", "cypress"} {
		if _, ok := deps[tf]; ok {
			p.TestFrameworks = append(p.TestFrameworks, strings.TrimPrefix(tf, "@playwright/"))
		}
	}
	for name, script := range map[string]*regexp.Regexp{"bun:test": bunTest, "node:test": nodeTest} {
		if script.MatchString(pj.Scripts["test"]) {
			p.TestFrameworks = append(p.TestFrameworks, name)
		}
	}
	for _, l := range []string{"eslint", "@biomejs/biome", "oxlint", "xo", "standard"} {
		if _, ok := deps[l]; ok {
			p.Linters = append(p.Linters, l)
		}
	}
	for _, f := range []string{"prettier", "@biomejs/biome", "dprint"} {
		if _, ok := deps[f]; ok {
			p.Formatters = append(p.Formatters, f)
		}
	}
	for fw, dep := range map[string]string{"next": "next", "nuxt": "nuxt", "react": "react", "vue": "vue", "svelte": "svelte", "angular": "@angular/core", "express": "express", "nestjs": "@nestjs/core", "electron": "electron", "react-native": "react-native", "expo": "expo"} {
		if _, ok := deps[dep]; ok {
			p.Frameworks = append(p.Frameworks, fw)
		}
	}
	paths := []string{"**/*.js", "**/*.jsx", "**/*.ts", "**/*.tsx", "**/*.mjs", "**/*.cjs", "**/*.vue", "**/*.svelte", "package.json", strings.Join(p.Lockfiles, "")}
	if s := pj.Scripts["format:check"]; s != "" {
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: run("format:check"), Tiers: pc, Paths: paths})
	} else if contains(p.Formatters, "prettier") {
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: exec + " prettier --check .", Tiers: pc, Tool: firstWord(exec), Paths: paths})
	} else if contains(p.Formatters, "@biomejs/biome") {
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: exec + " biome format .", Tiers: pc, Tool: firstWord(exec), Paths: paths})
	}
	if pj.Scripts["lint"] != "" {
		p.Checks = append(p.Checks, Check{Name: "lint", Kind: KindLint, Run: run("lint"), Tiers: pc, Paths: paths})
	} else if contains(p.Linters, "eslint") {
		p.Checks = append(p.Checks, Check{Name: "lint", Kind: KindLint, Run: `out=$(` + exec + ` eslint --format stylish --no-color .); code=$?; printf '%s\n' "$out" | ` + eslintLines + `; exit $code`, Tiers: pc, Tool: firstWord(exec), Paths: paths})
	}
	if pj.Scripts["lint"] == "" && !contains(p.Linters, "eslint") && contains(p.Linters, "@biomejs/biome") {
		p.Checks = append(p.Checks, Check{Name: "lint", Kind: KindLint, Run: exec + " biome lint .", Tiers: pc, Tool: firstWord(exec), Paths: paths})
	}
	if pj.Scripts["lint"] == "" && !contains(p.Linters, "eslint") && !contains(p.Linters, "@biomejs/biome") {
		for _, l := range []string{"oxlint", "xo", "standard"} {
			if contains(p.Linters, l) {
				cmd := map[string]string{"oxlint": "oxlint --format=unix --ignore-pattern node_modules .", "xo": "xo", "standard": "standard"}[l]
				p.Checks = append(p.Checks, Check{Name: "lint", Kind: KindLint, Run: exec + " " + cmd, Tiers: pc, Tool: firstWord(exec), Paths: paths})
				break
			}
		}
	}
	if pj.Scripts["typecheck"] != "" {
		p.Checks = append(p.Checks, Check{Name: "typecheck", Kind: KindTypecheck, Run: run("typecheck"), Tiers: pc, Paths: paths})
	} else if contains(p.Languages, "typescript") && t.Exists(join(dir, "tsconfig.json")) {
		p.Checks = append(p.Checks, Check{Name: "typecheck", Kind: KindTypecheck, Run: exec + " tsc --noEmit --pretty false", Tiers: pc, Tool: firstWord(exec), Paths: paths})
	}
	if _, ok := deps["stylelint"]; ok && pj.Scripts["lint"] == "" {
		p.Linters = append(p.Linters, "stylelint")
		p.Checks = append(p.Checks, Check{Name: "stylelint", Kind: KindLint, Run: exec + ` stylelint --formatter unix --allow-empty-input "**/*.{css,scss}"`, Tiers: pc, Paths: []string{"**/*.css", "**/*.scss"}})
	}
	if _, ok := deps["knip"]; ok {
		p.Linters = append(p.Linters, "knip")
		p.Checks = append(p.Checks, Check{Name: "knip", Kind: KindLint, Run: exec + " knip --no-progress", Tiers: pp, Paths: paths})
	}
	if pj.Scripts["test"] != "" && !strings.Contains(pj.Scripts["test"], "no test specified") {
		c := Check{Name: "test", Kind: KindTest, Run: run("test"), Tiers: pp, Paths: paths}
		c.Run, c.JUnit = reported(pm, pj.Scripts, "test", c.Run)
		script := strings.TrimSpace(pj.Scripts["test"])
		if c.JUnit != "" && bunTest.MatchString(script) {
			c.TIA = bunAffected(c.Run)
		} else if c.JUnit != "" && playwrightTest.MatchString(script) {
			c.TIA = playwrightAffected(c.Run)
		}
		if contains(p.TestFrameworks, "vitest") {
			c.Run = exec + " vitest run --reporter=default --reporter=junit --outputFile=\"$PROBACI_OUT/junit.xml\""
			c.TIA = "xargs -0 " + exec + " vitest related --run --passWithNoTests --reporter=default --reporter=junit --outputFile=\"$PROBACI_OUT/junit.xml\" < \"$PROBACI_OUT/changed.txt\""
			c.JUnit = "$PROBACI_OUT/junit.xml"
		} else if contains(p.TestFrameworks, "jest") && c.JUnit == "" {
			report := ""
			if _, ok := deps["jest-junit"]; ok && strings.HasPrefix(pj.Scripts["test"], "jest") {
				report = "JEST_JUNIT_OUTPUT_FILE=" + junitOut + " "
				c.Run, c.JUnit = report+exec+" "+pj.Scripts["test"]+" --reporters=default --reporters=jest-junit", "$PROBACI_OUT/junit.xml"
			}
			c.TIA = report + "xargs -0 " + exec + " jest --passWithNoTests" + map[bool]string{true: " --reporters=default --reporters=jest-junit"}[report != ""] + " --findRelatedTests < \"$PROBACI_OUT/changed.txt\""
		}
		p.Checks = append(p.Checks, c)
	}
	if pj.Scripts["build"] != "" {
		p.BuildCommands = append(p.BuildCommands, run("build"))
		p.Checks = append(p.Checks, Check{Name: "build", Kind: KindBuild, Run: run("build"), Tiers: pp, Paths: paths})
	}
	if contains(p.TestFrameworks, "test") || contains(p.TestFrameworks, "cypress") {
		if s := pj.Scripts["test:e2e"]; s != "" {
			c := Check{Name: "e2e", Kind: KindE2E, Tiers: full}
			c.Run, c.JUnit = reported(pm, pj.Scripts, "test:e2e", run("test:e2e"))
			if c.JUnit != "" && playwrightTest.MatchString(strings.TrimSpace(s)) {
				c.TIA = playwrightAffected(c.Run)
			}
			p.Checks = append(p.Checks, c)
		}
	}
	if len(p.Lockfiles) > 0 {
		audit := map[string]string{"npm": "npm audit --audit-level=high", "pnpm": "pnpm audit --audit-level high", "yarn": "yarn npm audit --severity high", "bun": "bun audit"}[pm]
		c := Check{Name: "audit", Kind: KindAudit, Run: audit, Tiers: pp, Network: "registry", Paths: []string{"package.json", p.Lockfiles[0]}}
		if yarn1 {
			// `yarn audit` exits 1 both for a finding of no weight and when it cannot reach its server.
			c = trivyAudit("yarn.lock")
		}
		p.Checks = append(p.Checks, c)
	}
	if contains(p.Frameworks, "react-native") || contains(p.Frameworks, "expo") {
		p.Platforms = append(p.Platforms, "ios", "android")
	}
	if contains(p.Frameworks, "electron") {
		p.Platforms = append(p.Platforms, "linux", "macos", "windows")
	}
	p.Services = servicesIn(t, dir, raw)
	p.AIProviders = aiProviders(raw)
	return p, true
}

// Scripts that are one call of a test runner, which can then be asked for a report.
var (
	bunTest        = regexp.MustCompile("^bun test(?: [^&|;<>$`]*)?$")
	nodeTest       = regexp.MustCompile("^node (?:[^&|;<>$`]* )?--test(?: [^&|;<>$`]*)?$")
	playwrightTest = regexp.MustCompile("^(?:npx )?playwright test(?: [^&|;<>$`]*)?$")
)

// reported is run, the command that runs a script, made to write a JUnit report as well
// when the script is one of those above and does not choose its own.
func reported(pm string, scripts map[string]string, name, run string) (cmd, junit string) {
	const out = `"$PROBACI_OUT/junit.xml"`
	script := strings.TrimSpace(scripts[name])
	if strings.Contains(script, "--reporter") || strings.Contains(script, "--test-reporter") {
		return run, ""
	}
	pass := run + " "
	if pm == "npm" {
		pass += "-- "
	}
	switch {
	case bunTest.MatchString(script) && pm == "bun":
		return pass + "--reporter=junit --reporter-outfile=" + out, "$PROBACI_OUT/junit.xml"
	case playwrightTest.MatchString(script):
		return "PLAYWRIGHT_JUNIT_OUTPUT_FILE=" + out + " " + pass + "--reporter=list,junit", "$PROBACI_OUT/junit.xml"
	case nodeTest.MatchString(script) && pm != "bun" && scripts["pre"+name]+scripts["post"+name] == "":
		// Node takes options only before the files, so they cannot be added at the end.
		return strings.Replace(script+" ", " --test ", " --test --test-reporter=spec --test-reporter-destination=stdout --test-reporter=junit --test-reporter-destination="+out+" ", 1), "$PROBACI_OUT/junit.xml"
	}
	return run, ""
}

// nodeManager reads which package manager a folder names or locks with, npm where
// it says nothing.
func nodeManager(t Tree, dir string) (pm string, locks []string, named string) {
	pm = "npm"
	for _, l := range []struct{ file, pm string }{{"pnpm-lock.yaml", "pnpm"}, {"bun.lockb", "bun"}, {"bun.lock", "bun"}, {"yarn.lock", "yarn"}, {"package-lock.json", "npm"}} {
		if t.Exists(join(dir, l.file)) {
			pm, locks = l.pm, []string{l.file}
			break
		}
	}
	var pj packageJSON
	_ = json.Unmarshal([]byte(t.Read(join(dir, "package.json"))), &pj)
	if pj.PackageManager != "" {
		pm = strings.SplitN(pj.PackageManager, "@", 2)[0]
	}
	return pm, locks, pj.PackageManager
}

// workspaceMembers lists the folders a pnpm, npm, yarn or bun workspace at dir names.
func workspaceMembers(t Tree, dir string) []string {
	if raw := t.Read(join(dir, "pnpm-workspace.yaml")); raw != "" {
		return yamlList(raw, "packages")
	}
	var pj packageJSON
	if json.Unmarshal([]byte(t.Read(join(dir, "package.json"))), &pj) != nil || len(pj.Workspaces) == 0 {
		return nil
	}
	var list []string
	if json.Unmarshal(pj.Workspaces, &list) != nil {
		var obj struct {
			Packages []string `json:"packages"`
		}
		_ = json.Unmarshal(pj.Workspaces, &obj)
		list = obj.Packages
	}
	return list
}

// workspaceRoot finds the workspace above dir that dir is a member of.
func workspaceRoot(t Tree, dir string) (string, bool) {
	for root := dir; root != "."; {
		root = path.Dir(root)
		rel := strings.TrimPrefix(dir, root+"/")
		member := false
		for _, pattern := range workspaceMembers(t, root) {
			p, out := strings.CutPrefix(pattern, "!")
			if matchFolder(strings.Split(path.Clean(p), "/"), strings.Split(rel, "/")) {
				member = !out
			}
		}
		if member {
			return root, true
		}
	}
	return "", false
}

// matchFolder matches a folder with a pattern, part by part; ** is any number of parts.
func matchFolder(pattern, dir []string) bool {
	if len(pattern) == 0 {
		return len(dir) == 0
	}
	if pattern[0] == "**" {
		return matchFolder(pattern[1:], dir) || len(dir) > 0 && matchFolder(pattern, dir[1:])
	}
	if len(dir) == 0 {
		return false
	}
	ok, _ := path.Match(pattern[0], dir[0])
	return ok && matchFolder(pattern[1:], dir[1:])
}

// eslintLines turns ESLint's default output, a file name followed by indented
// findings, into "file:line:col: error message [rule]" for the generic parser.
// ESLint 9 dropped the unix formatter, which printed that itself.
const eslintLines = `awk '
!/^ +[0-9]+:[0-9]+ /{ if ($0 != "") file = $0; print; next }
{ at = $1; sub(/^ +[0-9:]+ +/, "")
  if (match($0, /  +[^ ]+$/)) { rule = substr($0, RSTART); sub(/^ +/, "", rule); $0 = substr($0, 1, RSTART - 1) " [" rule "]" }
  print file ":" at ": " $0 }'`

func (nodeDetector) DetectWorkspace(t Tree, dir string) []Workspace {
	var out []Workspace
	if t.Exists(join(dir, "pnpm-workspace.yaml")) {
		out = append(out, Workspace{Tool: "pnpm-workspaces", Dir: dir, Members: workspaceMembers(t, dir)})
	}
	if raw := t.Read(join(dir, "package.json")); raw != "" {
		var pj packageJSON
		if json.Unmarshal([]byte(raw), &pj) == nil && len(pj.Workspaces) > 0 {
			list := workspaceMembers(t, dir)
			pm := "npm"
			if t.Exists(join(dir, "yarn.lock")) {
				pm = "yarn"
			} else if t.Exists(join(dir, "bun.lock")) || t.Exists(join(dir, "bun.lockb")) {
				pm = "bun"
			}
			out = append(out, Workspace{Tool: pm + "-workspaces", Dir: dir, Members: list})
		}
	}
	for _, w := range []struct{ file, tool string }{{"turbo.json", "turborepo"}, {"nx.json", "nx"}, {"lerna.json", "lerna"}, {"rush.json", "rush"}} {
		if t.Exists(join(dir, w.file)) {
			out = append(out, Workspace{Tool: w.tool, Dir: dir})
		}
	}
	return out
}

// ---------- PHP / Composer / Laravel ----------

type phpDetector struct{}

func (phpDetector) Name() string { return "php" }

type composerJSON struct {
	Name         string            `json:"name"`
	Require      map[string]string `json:"require"`
	RequireDev   map[string]string `json:"require-dev"`
	Scripts      map[string]any    `json:"scripts"`
	Repositories json.RawMessage   `json:"repositories"`
}

func (phpDetector) Detect(t Tree, dir string) (*Package, bool) {
	raw := t.Read(join(dir, "composer.json"))
	if raw == "" {
		return nil, false
	}
	var cj composerJSON
	_ = json.Unmarshal([]byte(raw), &cj)
	p := &Package{Name: cj.Name, Languages: []string{"php"}, PackageManagers: []string{"composer"}, VersionFiles: map[string]string{}, Image: "composer"} // PHP's own image has no Composer
	all := map[string]string{}
	for k, v := range cj.Require {
		all[k] = v
	}
	for k, v := range cj.RequireDev {
		all[k] = v
	}
	if v := cj.Require["php"]; v != "" {
		p.VersionFiles["composer.json#require.php"] = v
	}
	if t.Exists(join(dir, "composer.lock")) {
		p.Lockfiles = []string{"composer.lock"}
		p.Install = "composer install --no-interaction --no-progress --prefer-dist"
	} else {
		p.Install = "composer update --no-interaction --no-progress --prefer-dist"
	}
	if _, ok := all["laravel/framework"]; ok || t.Exists(join(dir, "artisan")) {
		p.Frameworks = append(p.Frameworks, "laravel")
	}
	if _, ok := all["symfony/framework-bundle"]; ok {
		p.Frameworks = append(p.Frameworks, "symfony")
	}
	paths := []string{"**/*.php", "composer.json", "composer.lock"}
	p.Checks = append(p.Checks, Check{Name: "composer-validate", Kind: KindLint, Run: "composer validate --no-check-publish", Tiers: pc, Paths: []string{"composer.json"}})
	if _, ok := all["laravel/pint"]; ok {
		p.Formatters = append(p.Formatters, "pint")
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: "vendor/bin/pint --test", Tiers: pc, Paths: paths})
	} else if _, ok := all["friendsofphp/php-cs-fixer"]; ok {
		p.Formatters = append(p.Formatters, "php-cs-fixer")
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: "vendor/bin/php-cs-fixer fix --dry-run --diff", Tiers: pc, Paths: paths})
	}
	_, larastan := all["larastan/larastan"]
	if _, ok := all["phpstan/phpstan"]; ok || larastan || t.Exists(join(dir, "phpstan.neon")) || t.Exists(join(dir, "phpstan.neon.dist")) {
		p.Linters = append(p.Linters, "phpstan")
		p.Checks = append(p.Checks, Check{Name: "phpstan", Kind: KindTypecheck, Run: "vendor/bin/phpstan analyse --no-progress --error-format=raw", Tiers: pc, Paths: paths})
	}
	for _, l := range []struct{ dep, file, name, run string }{
		{"vimeo/psalm", "psalm.xml", "psalm", "vendor/bin/psalm --no-progress --output-format=emacs"},
		{"squizlabs/php_codesniffer", "phpcs.xml", "phpcs", "vendor/bin/phpcs -q --report=emacs"},
		{"deptrac/deptrac", "deptrac.yaml", "deptrac", "vendor/bin/deptrac analyse --no-progress --formatter=github-actions"},
		{"rector/rector", "rector.php", "rector", "vendor/bin/rector process --dry-run --no-progress-bar"},
	} {
		if _, ok := all[l.dep]; ok && (t.Exists(join(dir, l.file)) || t.Exists(join(dir, l.file+".dist"))) {
			p.Linters = append(p.Linters, l.name)
			p.Checks = append(p.Checks, Check{Name: l.name, Kind: KindLint, Run: l.run, Tiers: pp, Paths: append(paths, l.file)})
		}
	}
	if _, ok := all["pestphp/pest"]; ok {
		p.TestFrameworks = append(p.TestFrameworks, "pest")
		lock := t.Read(join(dir, "composer.lock"))
		// A project can tell Pest to choose tests on every run, CI too, and a whole run must not.
		pest := "vendor/bin/pest"
		if onlyPestTIA(all["pestphp/pest"], lock) {
			pest += " --no-tia"
		}
		c := Check{Name: "test", Kind: KindTest, Run: pest + " --log-junit \"$PROBACI_OUT/junit.xml\"", JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Paths: paths}
		if pestTIA(all["pestphp/pest"], lock) {
			p.Image, c.TIA = "pest", fmt.Sprintf(pestAffected, slug(cmp.Or(cj.Name, "project")+"/"+dir))
		}
		p.Checks = append(p.Checks, c)
	} else if _, ok := all["phpunit/phpunit"]; ok || t.Exists(join(dir, "phpunit.xml")) || t.Exists(join(dir, "phpunit.xml.dist")) {
		p.TestFrameworks = append(p.TestFrameworks, "phpunit")
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: "vendor/bin/phpunit --log-junit \"$PROBACI_OUT/junit.xml\"", JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Paths: paths})
	}
	if _, ok := all["shipmonk/composer-dependency-analyser"]; ok {
		p.Linters = append(p.Linters, "composer-dependency-analyser")
		p.Checks = append(p.Checks, Check{Name: "dependencies", Kind: KindLint, Run: "vendor/bin/composer-dependency-analyser", Tiers: pp, Paths: paths})
	}
	if _, ok := all["pestphp/pest-plugin-type-coverage"]; ok {
		c := Check{Name: "type-coverage", Kind: KindTypecheck, Run: "vendor/bin/pest --type-coverage", Tiers: pp, Paths: paths}
		// Without a minimum it only reports. The one the project's own script asks for is kept.
		if m := typeCoverageMin.FindStringSubmatch(raw); m != nil {
			c.Run += " --min=" + m[1]
		}
		p.Checks = append(p.Checks, c)
	}
	if _, ok := all["infection/infection"]; ok && len(p.TestFrameworks) > 0 && slices.ContainsFunc(infectionFiles, func(f string) bool { return t.Exists(join(dir, f)) }) {
		// It needs to know which test runs which line, so the image with PCOV.
		p.Image = "pest"
		p.TestFrameworks = append(p.TestFrameworks, "infection")
		p.Checks = append(p.Checks, Check{Name: "mutation", Kind: KindTest, Run: infection, Tiers: full, Paths: append(paths, "infection.json*")})
	}
	if contains(p.Frameworks, "laravel") && t.Exists(join(dir, "database/migrations")) {
		p.Checks = append(p.Checks, Check{Name: "migrations", Kind: KindMigration, Run: "php artisan migrate:fresh --force && php artisan migrate:rollback --force", Tiers: full, Paths: []string{"database/**"}})
	}
	if len(p.Lockfiles) > 0 {
		p.Checks = append(p.Checks, Check{Name: "audit", Kind: KindAudit, Run: "composer audit --locked --no-interaction", Tiers: pp, Network: "registry", Paths: []string{"composer.lock"}})
	}
	for k := range all {
		if strings.HasPrefix(k, "openai-php/") || k == "anthropic-ai/sdk" || strings.HasPrefix(k, "prism-php/") {
			p.AIProviders = append(p.AIProviders, "openai")
		}
	}
	p.AIProviders = append(p.AIProviders, aiProviders(raw)...)
	p.Services = servicesIn(t, dir, raw)
	p.DependsOn = append(p.DependsOn, composerPathRepos(cj.Repositories)...)
	return p, true
}

var (
	pestLocked = regexp.MustCompile(`"name": "pestphp/pest",\s*"version": "v?(\d+)\.`)
	pestAsked  = regexp.MustCompile(`(?:^|[^\d.])([5-9])(?:\.|\D|$)`)
	pestOlder  = regexp.MustCompile(`(?:^|[^\d.])[1-4](?:\.|\D|$)`)
	// typeCoverageMin is the minimum a script of composer.json gives Pest's type coverage.
	typeCoverageMin = regexp.MustCompile(`--type-coverage(?:\s+--?[\w-]+(?:=[\w.]+)?)*?\s+--min=(\d+(?:\.\d+)?)`)
	notSlug         = regexp.MustCompile(`[^a-z0-9]+`)
)

func slug(s string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// pestTIA says whether the project has a Pest that can tell which tests a change affects.
func pestTIA(asked, lock string) bool {
	if m := pestLocked.FindStringSubmatch(lock); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n >= 5
	}
	return pestAsked.MatchString(asked)
}

// onlyPestTIA says whether the Pest that will run is sure to have it: an older one does not
// know --no-tia, so a constraint that still allows one is not enough without a lock.
func onlyPestTIA(asked, lock string) bool {
	return pestTIA(asked, lock) && (pestLocked.MatchString(lock) || !pestOlder.MatchString(asked))
}

var infectionFiles = []string{"infection.json5", "infection.json", "infection.json5.dist", "infection.json.dist"}

// infection changes the code a little at a time and says which changes no test noticed. It
// fails where the project's own minMsi or minCoveredMsi is not reached. PHP says when it itself
// is newer than Infection, a line for each use, which the number leaves out.
const infection = `php -d pcov.enabled=1 -d error_reporting=24575 vendor/bin/infection --no-interaction --no-progress --threads=max --show-mutations=max --initial-tests-php-options="-d pcov.enabled=1"`

// pestAffected gives Pest what its --tia needs and a job has not: a git history, which a run
// leaves out, and a place that keeps its map from one run to the next. The history is one
// commit, of the first run, and Pest itself finds what is different since. Without git or a
// coverage driver every test runs, and Pest says so where it is the driver.
const pestAffected = `at="${PROBACI_PEST:-${XDG_CACHE_HOME:-$HOME/.cache}/probaci/pest}/%s"
if command -v git >/dev/null && vendor/bin/pest --help | grep -q -e --tia; then
  mkdir -p "$at/home"
  if [ ! -e .git ]; then
    [ -e "$at/git/HEAD" ] || git init --quiet --bare --initial-branch=main "$at/git"
    export GIT_DIR="$at/git" GIT_WORK_TREE="$PWD" GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
    git config core.bare false
    git config remote.origin.url "https://probaci.invalid/%[1]s.git"
    printf '/vendor/\n/node_modules/\n/.git\n' > "$at/git/info/exclude"
    if ! git rev-parse --quiet --verify HEAD >/dev/null; then
      git add --all && git -c user.name=probaci -c user.email=probaci@probaci.invalid -c commit.gpgsign=false commit --quiet --message snapshot
      git update-ref refs/remotes/origin/main HEAD && git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/main
    fi
    unset GIT_DIR GIT_WORK_TREE
    echo "gitdir: $at/git" > .git
  fi
  HOME="$at/home" XDEBUG_MODE=coverage php -d pcov.enabled=1 vendor/bin/pest --tia --filtered --log-junit "$PROBACI_OUT/junit.xml" > "$PROBACI_OUT/pest.txt" 2>&1 || code=$?
  cat "$PROBACI_OUT/pest.txt"
  # Pest fails when the change affects no test, which is no failure, and writes no report.
  grep -q 'No affected tests found' "$PROBACI_OUT/pest.txt" || exit "${code:-0}"
  echo '<testsuites><testsuite name="pest"></testsuite></testsuites>' > "$PROBACI_OUT/junit.xml"
else
  echo "Pest's --tia needs Git and Pest 5, so every test runs"
  vendor/bin/pest --log-junit "$PROBACI_OUT/junit.xml"
fi`

func composerPathRepos(raw json.RawMessage) []string {
	var list []struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	if json.Unmarshal(raw, &list) != nil {
		var m map[string]struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		}
		_ = json.Unmarshal(raw, &m)
		for _, v := range m {
			list = append(list, v)
		}
	}
	var out []string
	for _, r := range list {
		if r.Type == "path" {
			out = append(out, r.URL)
		}
	}
	sort.Strings(out)
	return out
}

func (phpDetector) DetectWorkspace(t Tree, dir string) []Workspace {
	raw := t.Read(join(dir, "composer.json"))
	if raw == "" {
		return nil
	}
	var cj composerJSON
	_ = json.Unmarshal([]byte(raw), &cj)
	if paths := composerPathRepos(cj.Repositories); len(paths) > 0 {
		return []Workspace{{Tool: "composer-path-repositories", Dir: dir, Members: paths}}
	}
	return nil
}

// ---------- Python ----------

const pytestRun = `pytest --junitxml="$PROBACI_OUT/junit.xml"`

type pythonDetector struct{}

func (pythonDetector) Name() string { return "python" }

func (pythonDetector) Detect(t Tree, dir string) (*Package, bool) {
	pyproject := t.Read(join(dir, "pyproject.toml"))
	var files []string // that pip installs from
	reqs, usual := "", ""
	pytest := namesPytest(pyproject)
	for _, f := range pipFiles(t, dir) {
		text := t.Read(join(dir, f))
		names := pytestLine.MatchString(text)
		switch {
		case f == "requirements.txt" || f == "requirements-dev.txt":
			usual += text
		case pytest || !names: // files for other versions of Python cannot be installed together
			continue
		}
		files, reqs, pytest = append(files, f), reqs+text, pytest || names
	}
	if pyproject == "" && (reqs == "" || usual == "" && len(t.below(dir, "*.py")) == 0) && !t.Exists(join(dir, "setup.py")) && !t.Exists(join(dir, "Pipfile")) {
		return nil, false
	}
	p := &Package{Languages: []string{"python"}, VersionFiles: map[string]string{}, Image: "python"}
	p.Name = tomlString(pyproject, "name")
	runner := ""
	// The program each job starts, or "" when it is in the project's virtualenv.
	tool := func(name string) string { return firstWord(runner + name) }
	switch {
	case t.Exists(join(dir, "uv.lock")):
		p.PackageManagers, p.Lockfiles, runner = []string{"uv"}, []string{"uv.lock"}, "uv run "
		p.Install = "uv sync --frozen"
		extras, groups := toolGroups(pyproject)
		for _, e := range extras {
			p.Install += " --extra " + e
		}
		for _, g := range groups {
			p.Install += " --group " + g
		}
	case t.Exists(join(dir, "poetry.lock")):
		p.PackageManagers, p.Lockfiles, runner = []string{"poetry"}, []string{"poetry.lock"}, "poetry run "
		// In the project, as each job sees its own copy of it and a container's HOME is gone.
		p.Install = "poetry check --lock && POETRY_VIRTUALENVS_IN_PROJECT=true poetry install --no-interaction"
	case t.Exists(join(dir, "Pipfile.lock")):
		p.PackageManagers, p.Lockfiles, runner = []string{"pipenv"}, []string{"Pipfile.lock"}, "pipenv run "
		// A container's HOME is gone after the install, so the virtualenv goes in the project.
		p.Install = "PIPENV_VENV_IN_PROJECT=1 pipenv sync --dev"
	default:
		p.PackageManagers = []string{"pip"}
		// Jobs run in new containers that share only the project directory, so the
		// packages go into a virtualenv there. PATH keeps a tool the project does not
		// list usable from the image or the host.
		runner = `PATH="$PWD/.venv/bin:$PATH" `
		tool = func(string) string { return "" }
		p.Install = "python3 -m venv .venv && .venv/bin/pip install"
		extras, groups := toolGroups(pyproject)
		if len(groups) > 0 {
			p.Install += " 'pip>=25.1' && .venv/bin/pip install" // the first that reads dependency groups
		}
		if reqs != "" {
			for _, f := range files {
				p.Install += " -r " + f
			}
		}
		if len(extras) > 0 {
			p.Install += " -e '.[" + strings.Join(extras, ",") + "]'"
		} else if reqs == "" {
			p.Install += " -e ."
		}
		for _, g := range groups {
			p.Install += " --group " + g
		}
	}
	if v := strings.TrimSpace(t.Read(join(dir, ".python-version"))); v != "" {
		p.VersionFiles[".python-version"] = firstLine(v)
	}
	text := pyproject + reqs
	paths := []string{"**/*.py", "pyproject.toml", "requirements*.txt", strings.Join(p.Lockfiles, "")}
	if has(text, "ruff") || t.Exists(join(dir, "ruff.toml")) {
		p.Linters = append(p.Linters, "ruff")
		p.Formatters = append(p.Formatters, "ruff")
		p.Checks = append(p.Checks,
			Check{Name: "format", Kind: KindFormat, Run: runner + "ruff format --check .", Tiers: pc, Tool: tool("ruff"), Paths: paths},
			Check{Name: "lint", Kind: KindLint, Run: runner + "ruff check --output-format=concise .", Tiers: pc, Tool: tool("ruff"), Paths: paths})
	} else if has(text, "black") {
		p.Formatters = append(p.Formatters, "black")
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: runner + "black --check .", Tiers: pc, Tool: tool("black"), Paths: paths})
	}
	if has(text, "flake8") {
		p.Linters = append(p.Linters, "flake8")
		p.Checks = append(p.Checks, Check{Name: "flake8", Kind: KindLint, Run: runner + "flake8 --extend-exclude=.venv .", Tiers: pc, Tool: tool("flake8"), Paths: paths})
	}
	for _, c := range []struct{ name, run string }{{"ty", "ty check --output-format concise"}, {"pyrefly", "pyrefly check --output-format min-text"}} {
		if tomlOrLine(text, c.name) {
			p.Linters = append(p.Linters, c.name)
			p.Checks = append(p.Checks, Check{Name: c.name, Kind: KindTypecheck, Run: runner + c.run, Tiers: pc, Tool: tool(c.name), Paths: paths})
		}
	}
	if tomlOrLine(text, "bandit") {
		p.Linters = append(p.Linters, "bandit")
		p.Checks = append(p.Checks, Check{Name: "bandit", Kind: KindSAST, Run: runner + `bandit -q -r . -x ./.venv,./tests,./test --format custom --msg-template '{relpath}:{line}:{col}: {test_id} {msg}'`, Tiers: pp, Tool: tool("bandit"), Paths: paths})
	}
	if has(text, "mypy") {
		p.Linters = append(p.Linters, "mypy")
		p.Checks = append(p.Checks, Check{Name: "typecheck", Kind: KindTypecheck, Run: runner + "mypy .", Tiers: pc, Tool: tool("mypy"), Paths: paths})
	} else if has(text, "pyright") {
		p.Checks = append(p.Checks, Check{Name: "typecheck", Kind: KindTypecheck, Run: runner + "pyright", Tiers: pc, Tool: tool("pyright"), Paths: paths})
	}
	if pytest := usesPytest(t, dir, text); !pytest && t.Exists(join(dir, "tests")) {
		p.TestFrameworks = append(p.TestFrameworks, "unittest")
		discover := "python -m unittest discover -s tests"
		if t.Exists(join(dir, "tests/__init__.py")) {
			discover += " -t ."
		}
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: runner + discover, Tiers: pp, Paths: paths})
	} else if pytest {
		p.TestFrameworks = append(p.TestFrameworks, "pytest")
		c := Check{Name: "test", Kind: KindTest, Run: runner + pytestRun, JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Paths: paths}
		if tomlOrLine(text, "pytest-testmon") {
			options := ""
			if tomlOrLine(text, "pytest-cov") {
				options = " --no-cov" // some of the tests cannot reach the project's minimum
			}
			c.TIA = testmonAffected("python-"+cmp.Or(p.Name, "project")+"/"+dir, runner, pytestRun, options)
		}
		p.Checks = append(p.Checks, c)
	}
	// These make their own environments, one for each version of Python that is there. The
	// image is named so that the project's packages are not installed first.
	if usesTox(t, dir, pyproject) {
		p.TestFrameworks = append(p.TestFrameworks, "tox")
		p.Checks = append(p.Checks, Check{Name: "tox", Kind: KindTest, Run: "tox run --skip-missing-interpreters true", Tool: "tox", Image: "python", Tiers: full, Network: "registry", Paths: append(paths, "tox.ini", "tox.toml", "setup.cfg")})
	}
	if t.Exists(join(dir, "noxfile.py")) {
		p.TestFrameworks = append(p.TestFrameworks, "nox")
		p.Checks = append(p.Checks, Check{Name: "nox", Kind: KindTest, Run: "nox --no-error-on-missing-interpreters", Tool: "nox", Image: "python", Tiers: full, Network: "registry", Paths: paths})
	}
	for fw, mark := range map[string]string{"django": "django", "fastapi": "fastapi", "flask": "flask", "airflow": "apache-airflow", "dbt": "dbt-core"} {
		if has(strings.ToLower(text), mark) {
			p.Frameworks = append(p.Frameworks, fw)
		}
	}
	p.Checks = append(p.Checks, Check{Name: "audit", Kind: KindAudit, Run: venvAudit, Tiers: pp, Network: "registry", Paths: paths})
	p.AIProviders = aiProviders(text)
	p.Services = servicesIn(t, dir, text)
	return p, true
}

// pipFiles lists the requirements files of a project: the two usual names, then those with
// the word "test" in their name. A name that a shell would not read as one word is left out.
func pipFiles(t Tree, dir string) []string {
	var out []string
	for _, name := range []string{"requirements.txt", "requirements-dev.txt"} {
		if t.Exists(join(dir, name)) {
			out = append(out, name)
		}
	}
	others := append(t.Glob(dir, "requirements*.txt"), t.Glob(join(dir, "requirements"), "*.txt")...)
	sort.SliceStable(others, func(i, j int) bool {
		return testName.MatchString(path.Base(others[i])) && !testName.MatchString(path.Base(others[j]))
	})
	for _, f := range others {
		name := below(dir, f)
		if !contains(out, name) && groupName.MatchString(path.Base(name)) {
			out = append(out, name)
		}
	}
	return out
}

// testName is a file name with the word "test" in it, which "latest" is not.
var testName = regexp.MustCompile(`(?i)(?:^|[^a-z])tests?(?:[^a-z]|$)`)

// pytestLine is where a requirements file names pytest itself, or a plugin of it.
var pytestLine = regexp.MustCompile(`(?m)^\s*pytest\b`)

// unittests is what a test file for Python's own unittest, or Django's, holds.
var unittests = regexp.MustCompile(`(?m)^\s*class\s+\w+\([^)]*TestCase\b|^\s*from\s.*\bimport\b.*TestCase\b|^import unittest\s*$`)

// usesPytest reports whether the project's tests are for pytest: it names pytest, in its
// files or in its tests, or has tests that unittest would pass over.
func usesPytest(t Tree, dir, text string) bool {
	for _, f := range []string{join(dir, "Pipfile"), join(dir, "setup.py"), join(dir, "setup.cfg"), join(dir, "tox.ini")} {
		text += t.Read(f)
	}
	if has(text, "pytest") || t.Exists(join(dir, "pytest.ini")) || t.Exists(join(dir, "conftest.py")) || t.Exists(join(dir, "tests/conftest.py")) {
		return true
	}
	others := false
	for _, f := range t.below(join(dir, "tests"), "*.py") {
		src := t.Read(f)
		if has(src, "pytest") {
			return true
		}
		others = others || unittests.MatchString(src)
	}
	return !others && t.Exists(join(dir, "tests"))
}

// toxEnv is where a file sets up tox itself. Many a tox.ini only holds the settings of others.
var toxEnv = regexp.MustCompile(`(?m)^\[(?:tox(?::tox)?|testenv(?::[^\]]+)?|tool\.tox(?:\.[^\]]+)?)\]`)

func usesTox(t Tree, dir, pyproject string) bool {
	return t.Exists(join(dir, "tox.toml")) || toxEnv.MatchString(pyproject) || toxEnv.MatchString(t.Read(join(dir, "tox.ini"))) || toxEnv.MatchString(t.Read(join(dir, "setup.cfg")))
}

// groupName is a name that needs no quoting in a shell.
var groupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// toolName is a tool the checks run, or a plugin of one, which brings it along.
var toolName = regexp.MustCompile(`(?i)^(?:ruff|black|flake8|mypy|pyright|pytest)(?:[-_].+)?$`)

// toolGroups lists the extras and the dependency groups of a pyproject.toml that hold a
// tool the checks run. pip installs neither unless it is asked to.
func toolGroups(pyproject string) (extras, groups []string) {
	return keysWith(pyproject, "project.optional-dependencies", toolName), keysWith(pyproject, "dependency-groups", toolName)
}

// pytestName is pytest or a plugin of it.
var pytestName = regexp.MustCompile(`(?i)^pytest(?:[-_].+)?$`)

// namesPytest reports whether what pip installs for a pyproject.toml holds pytest.
func namesPytest(pyproject string) bool {
	return len(keysWith(pyproject, "project.optional-dependencies", pytestName)) > 0 || len(keysWith(pyproject, "dependency-groups", pytestName)) > 0 ||
		contains(keysWith(pyproject, "project", pytestName), "dependencies")
}

// keysWith lists the keys of a table whose lists hold a package that tool matches.
func keysWith(pyproject, table string, tool *regexp.Regexp) []string {
	var out []string
	for _, key := range tomlKeys(pyproject, table) {
		for _, dep := range key.values {
			if name := regexp.MustCompile(`^[A-Za-z0-9._-]+`).FindString(strings.TrimSpace(dep)); groupName.MatchString(key.name) && tool.MatchString(name) {
				out = append(out, key.name)
				break
			}
		}
	}
	return out
}

// venvAudit checks the packages installed in the project's virtualenv; pip-audit
// alone checks the ones it is itself installed with.
const venvAudit = `if ! command -v pip-audit >/dev/null 2>&1; then
  tools=$(mktemp -d "${TMPDIR:-/tmp}/probaci.XXXXXX")
  trap 'rm -rf "$tools"' EXIT
  python3 -m venv "$tools" && "$tools/bin/pip" install -q pip-audit==2.10.1
  PATH="$tools/bin:$PATH"
fi
pip-audit --path .venv/lib/python*/site-packages`

// goRun runs a Go program from PATH, or builds the version given when the image or
// the machine does not have it. The build is kept in Go's own cache.
func goRun(program, module, args string) string {
	return "if command -v " + program + " >/dev/null 2>&1; then " + program + " " + args + "; else go run " + module + " " + args + "; fi"
}

// The newest releases on 2026-12-23. A configuration written for golangci-lint 1 is
// not read by 2, and has no version line.
const (
	govulncheck   = "golang.org/x/vuln/cmd/govulncheck@v1.11.0"
	golangciLint  = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0"
	golangciLint1 = "github.com/golangci/golangci-lint/cmd/golangci-lint@v1.64.8"
)

var golangciV2 = regexp.MustCompile(`(?m)^version:\s*["']?2`)

// ---------- Go ----------

type goDetector struct{}

func (goDetector) Name() string { return "go" }

var goModRe = regexp.MustCompile(`(?m)^module\s+(\S+)`)
var goVerRe = regexp.MustCompile(`(?m)^go\s+(\S+)`)

func (goDetector) Detect(t Tree, dir string) (*Package, bool) {
	mod := t.Read(join(dir, "go.mod"))
	if mod == "" {
		return nil, false
	}
	p := &Package{Languages: []string{"go"}, PackageManagers: []string{"go modules"}, VersionFiles: map[string]string{}, Image: "golang"}
	if m := goModRe.FindStringSubmatch(mod); m != nil {
		p.Name = m[1]
	}
	if m := goVerRe.FindStringSubmatch(mod); m != nil {
		p.VersionFiles["go.mod#go"] = m[1]
	}
	if t.Exists(join(dir, "go.sum")) {
		p.Lockfiles = []string{"go.sum"}
	}
	p.Install = "go mod download"
	p.TestFrameworks = []string{"go test"}
	p.Formatters = []string{"gofmt"}
	p.Linters = []string{"go vet"}
	paths := []string{"**/*.go", "go.mod", "go.sum"}
	p.Checks = append(p.Checks,
		Check{Name: "gofmt", Kind: KindFormat, Run: `out=$(gofmt -l .); if [ -n "$out" ]; then echo "$out" | sed 's/$/:1: file is not gofmt-formatted/'; exit 1; fi`, Tiers: pc, Paths: paths},
		Check{Name: "vet", Kind: KindLint, Run: "go vet ./...", Tiers: pc, Paths: paths})
	if t.Exists(join(dir, ".golangci.yml")) || t.Exists(join(dir, ".golangci.yaml")) {
		module := golangciLint1
		if golangciV2.MatchString(t.Read(join(dir, ".golangci.yml")) + t.Read(join(dir, ".golangci.yaml"))) {
			module = golangciLint
		}
		p.Linters = append(p.Linters, "golangci-lint")
		p.Checks = append(p.Checks, Check{Name: "golangci-lint", Kind: KindLint, Run: goRun("golangci-lint", module, "run"), Tiers: pc, Network: "registry", Paths: paths})
	}
	p.Checks = append(p.Checks,
		Check{Name: "test", Kind: KindTest, Run: "go test -json -count=1 -coverprofile=\"$PROBACI_OUT/coverage.out\" ./...", TIA: "go test -json ./...", Parser: "go-test", Tiers: pp, Paths: paths},
		Check{Name: "build", Kind: KindBuild, Run: "go build ./...", Tiers: pp, Paths: paths},
		Check{Name: "vulncheck", Kind: KindAudit, Run: goRun("govulncheck", govulncheck, "./..."), Tiers: pp, Network: "registry", Paths: paths})
	p.BuildCommands = []string{"go build ./..."}
	for _, line := range strings.Split(mod, "\n") {
		if f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "replace ")); len(f) >= 3 && f[len(f)-2] == "=>" && strings.HasPrefix(f[len(f)-1], ".") {
			p.DependsOn = append(p.DependsOn, f[len(f)-1])
		}
	}
	p.AIProviders = aiProviders(mod)
	p.Services = servicesIn(t, dir, mod)
	return p, true
}

func (goDetector) DetectWorkspace(t Tree, dir string) []Workspace {
	w := t.Read(join(dir, "go.work"))
	if w == "" {
		return nil
	}
	var members []string
	inUse := false
	for _, line := range strings.Split(w, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "use ("):
			inUse = true
		case inUse && line == ")":
			inUse = false
		case inUse && line != "":
			members = append(members, line)
		case strings.HasPrefix(line, "use "):
			members = append(members, strings.TrimSpace(strings.TrimPrefix(line, "use")))
		}
	}
	return []Workspace{{Tool: "go-workspace", Dir: dir, Members: members}}
}

// ---------- Rust ----------

// cargoAudit builds cargo-audit once, in cargo's own folder, where nothing has it.
// A container's /tmp is too small for the build.
const cargoAudit = `if ! cargo audit --version >/dev/null 2>&1; then
  CARGO_TARGET_DIR="${CARGO_HOME:-$HOME/.cargo}/probaci-build" cargo install --quiet --locked cargo-audit@0.23.0
fi
cargo audit`

// cargoDeny is built the same way.
const cargoDeny = `if ! cargo deny --version >/dev/null 2>&1; then
  CARGO_TARGET_DIR="${CARGO_HOME:-$HOME/.cargo}/probaci-build" cargo install --quiet --locked cargo-deny@0.22.3
fi
cargo deny check`

// nextestInstall belongs to the install step, as the job that tests has no network.
const nextestInstall = ` && { cargo nextest --version >/dev/null 2>&1 || CARGO_TARGET_DIR="${CARGO_HOME:-$HOME/.cargo}/probaci-build" cargo install --quiet --locked cargo-nextest@0.9.154; }`

// nextest gets its report from a file of settings, which those of the project outrank. It
// runs no examples of the documentation, so cargo does, where there is a library to have them.
const nextest = `printf '[profile.default.junit]\npath = "%s"\n' "$PROBACI_OUT/junit.xml" > "$PROBACI_OUT/nextest.toml"
code=0
cargo nextest run --workspace --no-fail-fast --no-tests=pass --tool-config-file "probaci:$PROBACI_OUT/nextest.toml" || code=$?
if cargo metadata --no-deps --offline --format-version 1 | grep -q '"doctest":true'; then
  cargo test --workspace --doc --no-fail-fast || code=$?
fi
exit "$code"`

// nextestAffected names the packages that hold the changed files. A file outside all of
// them, or in one the workspace leaves out, asks for every test. The shell
// of macOS needs the opening brackets of case. rdeps adds the packages that use those.
const nextestAffected = `packages=$(cargo metadata --no-deps --offline --format-version 1)
filter=$({ tr '\0' '\n' < "$PROBACI_OUT/changed.txt"; echo; } | while IFS= read -r f; do
  [ -n "$f" ] || continue
  d=$(dirname "$f")
  while [ ! -e "$d/Cargo.toml" ] && [ "$d" != . ]; do d=$(dirname "$d"); done
  name=$(sed -n '/^\[package\]/,/^\[/s/^name *= *"\([^"]*\)".*/\1/p' "$d/Cargo.toml")
  case "$packages" in
    (*"\"name\":\"${name:-,}\",\"version\""*) echo "rdeps(=$name)" ;;
    (*) echo 'all()' ;;
  esac
done | sort -u | tr '\n' '+')
filter=${filter%+}
echo "probaci: the packages of the changed files: $filter"
`

var nextestReport = regexp.MustCompile(`(?m)^\[profile\.default\.junit\]\s*(?:#.*)?\n(?:\s*(?:#.*)?\n|\w[^\n=]*=[^\n]*\n)*?path\s*=\s*"([^"]+)"`)

type rustDetector struct{}

func (rustDetector) Name() string { return "rust" }

func (rustDetector) Detect(t Tree, dir string) (*Package, bool) {
	cargo := t.Read(join(dir, "Cargo.toml"))
	if cargo == "" {
		return nil, false
	}
	if root, ok := cargoRoot(t, dir); ok {
		return &Package{Name: tomlString(cargo, "name"), Languages: []string{"rust"}, CoveredBy: root, AIProviders: aiProviders(cargo), Services: servicesIn(t, dir, cargo)}, true
	}
	isVirtual := strings.Contains(cargo, "[workspace]") && !strings.Contains(cargo, "[package]")
	p := &Package{Name: tomlString(cargo, "name"), Languages: []string{"rust"}, PackageManagers: []string{"cargo"}, VersionFiles: map[string]string{}, Image: "rust"}
	if t.Exists(join(dir, "Cargo.lock")) {
		p.Lockfiles = []string{"Cargo.lock"}
	}
	for _, f := range []string{"rust-toolchain.toml", "rust-toolchain"} {
		if v := t.Read(join(dir, f)); v != "" {
			p.VersionFiles[f] = firstLine(strings.TrimSpace(v))
		}
	}
	if isVirtual {
		p.Warnings = append(p.Warnings, "virtual workspace manifest: checks run across all members with --workspace")
	}
	p.Install = locked(p, "cargo fetch", "cargo fetch --locked")
	p.TestFrameworks, p.Linters, p.Formatters = []string{"cargo test"}, []string{"clippy"}, []string{"rustfmt"}
	paths := []string{"**/*.rs", "Cargo.toml", "Cargo.lock"}
	test := Check{Name: "test", Kind: KindTest, Run: "cargo test --workspace --no-fail-fast", Parser: "cargo-test", Tiers: pp, Paths: paths}
	if t.Exists(join(dir, ".config/nextest.toml")) {
		p.TestFrameworks = []string{"nextest"}
		p.Install += nextestInstall
		test.Run, test.Parser, test.JUnit = nextest, "", "$PROBACI_OUT/junit.xml"
		if strings.Contains(cargo, "[workspace]") {
			test.TIA = nextestAffected + strings.Replace(nextest, "--no-fail-fast", `-E "$filter" --no-fail-fast`, 1)
		}
		if m := nextestReport.FindStringSubmatch(t.Read(join(dir, ".config/nextest.toml"))); m != nil {
			test.JUnit = "target/nextest/default/" + m[1]
		}
		test.Paths = append(slices.Clone(paths), ".config/nextest.toml")
	}
	p.Checks = append(p.Checks,
		Check{Name: "fmt", Kind: KindFormat, Run: "cargo fmt --all -- --check", Tiers: pc, Paths: paths},
		Check{Name: "clippy", Kind: KindLint, Run: "cargo clippy --workspace --all-targets -- -D warnings", Tiers: pc, Paths: paths},
		test,
		Check{Name: "build", Kind: KindBuild, Run: "cargo build --workspace --release", Tiers: pp, Paths: paths})
	if len(p.Lockfiles) > 0 {
		p.Checks = append(p.Checks, Check{Name: "audit", Kind: KindAudit, Run: cargoAudit, Tiers: pp, Network: "registry", Paths: []string{"Cargo.lock"}})
	} else {
		p.Warnings = append(p.Warnings, "no Cargo.lock: the dependency audit has nothing to read; commit the lockfile")
	}
	if t.Exists(join(dir, "deny.toml")) {
		p.Linters = append(p.Linters, "cargo-deny")
		p.Checks = append(p.Checks, Check{Name: "deny", Kind: KindAudit, Run: cargoDeny, Image: "rust-git", Tiers: pp, Network: "registry", Paths: []string{"**/Cargo.toml", "Cargo.lock", "deny.toml"}})
	}
	p.AIProviders = aiProviders(cargo)
	p.Services = servicesIn(t, dir, cargo)
	return p, true
}

// locked picks the install that fails when the lock file does not fit the manifest, for a
// project that has one. Otherwise CI would test versions that nobody chose.
func locked(p *Package, plain, frozen string) string {
	if len(p.Lockfiles) > 0 {
		return frozen
	}
	return plain
}

// cargoRoot finds the workspace above dir that dir is a member of. The root's checks
// run with --workspace, which covers it.
func cargoRoot(t Tree, dir string) (string, bool) {
	for root := dir; root != "."; {
		root = path.Dir(root)
		cargo := t.Read(join(root, "Cargo.toml"))
		if !strings.Contains(cargo, "[workspace]") {
			continue
		}
		rel := strings.Split(strings.TrimPrefix(dir, root+"/"), "/")
		in := func(key string, rel []string) bool {
			for _, k := range tomlKeys(cargo, "workspace") {
				if k.name == key {
					return slices.ContainsFunc(k.values, func(p string) bool { return matchFolder(strings.Split(path.Clean(p), "/"), rel) })
				}
			}
			return false
		}
		left := false // out, with everything below
		for i := range rel {
			left = left || in("exclude", rel[:i+1])
		}
		if in("members", rel) && !left {
			return root, true
		}
	}
	return "", false
}

func (rustDetector) DetectWorkspace(t Tree, dir string) []Workspace {
	cargo := t.Read(join(dir, "Cargo.toml"))
	if !strings.Contains(cargo, "[workspace]") {
		return nil
	}
	return []Workspace{{Tool: "cargo-workspace", Dir: dir, Members: tomlArray(cargo, "members")}}
}

// ---------- Java / Kotlin ----------

type jvmDetector struct{}

func (jvmDetector) Name() string { return "jvm" }

// trivyAudit reads the versions from file, a lockfile or a pom.xml. It needs only the
// tools image, so it serves the ecosystems whose own tool has no audit.
func trivyAudit(file string) Check {
	return Check{Name: "audit", Kind: KindAudit, Run: "trivy fs --scanners vuln --exit-code 1 --severity HIGH,CRITICAL " + file, Tool: "trivy", Image: "tools", Tiers: pp, Network: "registry", Paths: []string{file}}
}

func (jvmDetector) Detect(t Tree, dir string) (*Package, bool) {
	pom := t.Read(join(dir, "pom.xml"))
	gradle := t.Read(join(dir, "build.gradle")) + t.Read(join(dir, "build.gradle.kts"))
	settings := gradleSettings(t, dir)
	if pom == "" && gradle == "" && !gradleInclude.MatchString(gradleOther.ReplaceAllString(settings, "")) {
		return nil, false
	}
	if root, ok := jvmRoot(t, dir, pom != ""); ok {
		return &Package{Languages: []string{"java"}, CoveredBy: root, AIProviders: aiProviders(pom, gradle), Services: servicesIn(t, dir, pom, gradle)}, true
	}
	reports := "" // of the modules, each in its own folder
	if len(mavenModules(pom)) > 0 || pom == "" && len(gradleModules(settings)) > 0 {
		reports = "**/"
	}
	p := &Package{Languages: []string{"java"}, VersionFiles: map[string]string{}, Image: "temurin"}
	if t.Exists(join(dir, "build.gradle.kts")) || has(gradle+pom, "kotlin") {
		p.Languages = append(p.Languages, "kotlin")
	}
	if has(gradle, "com.android.application", "com.android.library") {
		p.Frameworks = append(p.Frameworks, "android")
		p.Platforms = append(p.Platforms, "android")
	}
	if has(gradle+pom, "spring-boot") {
		p.Frameworks = append(p.Frameworks, "spring-boot")
	}
	if pom != "" {
		mvn := "mvn"
		for up := dir; ; up = path.Dir(up) { // that of a parent serves its modules
			if t.Exists(join(up, "mvnw")) {
				if mvn = "./mvnw"; up != dir {
					mvn = strings.Repeat("../", strings.Count(below(up, dir), "/")+1) + "mvnw"
				}
				break
			}
			if up == "." || up == "" {
				break
			}
		}
		if p.PackageManagers = []string{"maven"}; mvn == "mvn" {
			p.Image = "maven" // a wrapper brings its own
		}
		p.Install = mvn + " -B -q dependency:go-offline"
		p.TestFrameworks = []string{"surefire"}
		p.Checks = append(p.Checks,
			Check{Name: "compile", Kind: KindTypecheck, Run: mvn + " -B -q compile", Tiers: pc, Paths: []string{"**/*.java", "**/*.kt", "pom.xml"}},
			Check{Name: "verify", Kind: KindTest, Run: mvn + " -B verify", JUnit: reports + "target/surefire-reports/*.xml", Tiers: pp, Paths: []string{"**/*.java", "**/*.kt", "pom.xml"}})
	} else {
		gw := "gradle"
		if t.Exists(join(dir, "gradlew")) {
			gw = "./gradlew"
		}
		if p.PackageManagers = []string{"gradle"}; gw == "gradle" {
			p.Image = "gradle"
		}
		if t.Exists(join(dir, "gradle.lockfile")) {
			p.Lockfiles = []string{"gradle.lockfile"}
		}
		// It resolves and downloads what the code and the tests of every project are
		// compiled with; the dependencies task reports on one project and downloads nothing.
		// A fault in the code is for the jobs to report, so then it only resolves, as it does
		// for Android, whose modules have no such task.
		p.Install = gw + " --no-daemon dependencies"
		if !contains(p.Frameworks, "android") {
			p.Install = gw + " --no-daemon testClasses --continue || " + p.Install
		}
		p.TestFrameworks = []string{"junit"}
		p.Checks = append(p.Checks,
			Check{Name: "compile", Kind: KindTypecheck, Run: gw + " --no-daemon compileJava", Tiers: pc, Paths: []string{"**/*.java", "**/*.kt", "*.gradle*"}},
			Check{Name: "check", Kind: KindTest, Run: gw + " --no-daemon check", JUnit: reports + "build/test-results/test/*.xml", Tiers: pp, Network: "registry", // for what only running the tests needs
				Paths: []string{"**/*.java", "**/*.kt", "*.gradle*"}})
	}
	if pom != "" {
		mavenLinters(t, dir, pom, p)
	} else {
		gradleLinters(t, dir, settings, p)
	}
	// Neither build tool checks for known vulnerabilities by itself.
	switch {
	case pom != "":
		p.Checks = append(p.Checks, trivyAudit("pom.xml"))
	case len(p.Lockfiles) > 0:
		p.Checks = append(p.Checks, trivyAudit("gradle.lockfile"))
	default:
		p.Warnings = append(p.Warnings, "no gradle.lockfile: the dependency audit has nothing to read; turn on dependency locking")
	}
	if v := strings.TrimSpace(t.Read(join(dir, ".java-version"))); v != "" {
		p.VersionFiles[".java-version"] = v
	}
	p.AIProviders = aiProviders(pom, gradle)
	p.Services = servicesIn(t, dir, pom, gradle)
	return p, true
}

func gradleSettings(t Tree, dir string) string {
	return t.Read(join(dir, "settings.gradle")) + t.Read(join(dir, "settings.gradle.kts"))
}

var (
	// Also one whose modules are worked out by the file itself.
	gradleInclude = regexp.MustCompile(`\binclude\b`)
	gradleQuoted  = regexp.MustCompile(`["']([^"'$]+)["']`)
	gradleOther   = regexp.MustCompile(`(?s:(?:^|\s)/\*.*?\*/)|(?m)^\s*(?:includeBuild\b|//).*$`)
	gradleList    = regexp.MustCompile(`\binclude\b\s*(?:\([^)]*\)|(?:[^\n]*,[ \t]*\n)*[^\n]*)`)
)

// mavenModules lists the folders a parent pom always builds. Those of a profile keep their
// own jobs, as the profile may be off.
func mavenModules(pom string) []string {
	var project struct {
		Modules []string `xml:"modules>module"`
	}
	dec := xml.NewDecoder(strings.NewReader(pom))
	dec.Strict, dec.Entity = false, xml.HTMLEntity
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) {
		b, err := io.ReadAll(in)
		text := make([]rune, len(b))
		for i, c := range b { // right for ISO-8859-1, and for the names of folders in most others
			text[i] = rune(c)
		}
		return strings.NewReader(string(text)), err
	}
	_ = dec.Decode(&project) // what a broken file has before the fault counts
	var out []string
	for _, m := range project.Modules {
		out = append(out, strings.TrimSuffix(path.Clean(strings.TrimSpace(m)), "/pom.xml"))
	}
	return out
}

// gradleModules lists the folders a settings file includes, where Gradle looks unless
// the file says otherwise. Each folder above one is a project too.
func gradleModules(settings string) []string {
	var out []string
	for _, list := range gradleList.FindAllString(gradleOther.ReplaceAllString(settings, ""), -1) {
		for _, m := range gradleQuoted.FindAllStringSubmatch(list, -1) {
			for dir := strings.Trim(strings.ReplaceAll(m[1], ":", "/"), "/"); dir != "." && dir != ""; dir = path.Dir(dir) {
				if !contains(out, dir) {
					out = append(out, dir)
				}
			}
		}
	}
	return out
}

// jvmRoot finds the folder above dir whose build includes dir as a module.
func jvmRoot(t Tree, dir string, maven bool) (string, bool) {
	for root := dir; root != "."; {
		root = path.Dir(root)
		modules := gradleModules(gradleSettings(t, root))
		if maven {
			modules = mavenModules(t.Read(join(root, "pom.xml")))
		}
		if contains(modules, strings.TrimPrefix(dir, root+"/")) {
			return root, true
		}
	}
	return "", false
}

func (jvmDetector) DetectWorkspace(t Tree, dir string) []Workspace {
	if m := mavenModules(t.Read(join(dir, "pom.xml"))); len(m) > 0 {
		return []Workspace{{Tool: "maven-modules", Dir: dir, Members: m}}
	}
	if m := gradleModules(gradleSettings(t, dir)); len(m) > 0 {
		return []Workspace{{Tool: "gradle-projects", Dir: dir, Members: m}}
	}
	return nil
}

// ---------- .NET ----------

type dotnetDetector struct{}

func (dotnetDetector) Name() string { return "dotnet" }

func (dotnetDetector) Detect(t Tree, dir string) (*Package, bool) {
	sln := append(t.Glob(dir, "*.sln"), t.Glob(dir, "*.slnx")...)
	proj := append(append(t.Glob(dir, "*.csproj"), t.Glob(dir, "*.fsproj")...), t.Glob(dir, "*.vbproj")...)
	if len(sln) == 0 && len(proj) == 0 {
		return nil, false
	}
	// A project next to a solution is covered by the solution.
	if len(sln) == 0 && t.parentHasSolution(dir) {
		return nil, false
	}
	p := &Package{Languages: []string{"csharp"}, PackageManagers: []string{"nuget"}, VersionFiles: map[string]string{}, Image: "dotnet"}
	if len(t.Glob(dir, "*.fsproj")) > 0 {
		p.Languages = []string{"fsharp"}
	} else if len(t.Glob(dir, "*.vbproj")) > 0 {
		p.Languages = []string{"visualbasic"}
	}
	for _, f := range t.below(dir, "packages.lock.json") { // each project has its own
		p.Lockfiles = append(p.Lockfiles, below(dir, f))
	}
	if v := t.Read(join(dir, "global.json")); v != "" {
		p.VersionFiles["global.json"] = "present"
	}
	targets := dotnetTargets(sln, proj)
	p.Install = locked(p, eachTarget(targets, "dotnet restore", ""), eachTarget(targets, "dotnet restore", "--locked-mode"))
	p.Formatters = []string{"dotnet format"}
	paths := []string{"**/*.cs", "**/*.fs", "**/*.vb", "**/*.csproj", "**/*.fsproj", "**/*.vbproj", "*.sln", "*.slnx"}
	manifests := []string{t.Read(join(dir, "Directory.Packages.props"))}
	for _, f := range slices.Concat(t.below(dir, "*.csproj"), t.below(dir, "*.fsproj"), t.below(dir, "*.vbproj")) {
		manifests = append(manifests, t.Read(f))
	}
	test := Check{Name: "test", Kind: KindTest, Tiers: pp, Paths: paths}
	test.Run, test.JUnit = dotnetTest(t, dir, sln, proj, targets)
	p.Checks = append(p.Checks,
		Check{Name: "format", Kind: KindFormat, Run: eachTarget(targets, "dotnet format", "--verify-no-changes"), Tiers: pc, Paths: paths},
		Check{Name: "build", Kind: KindBuild, Run: eachTarget(targets, "dotnet build", "--no-restore"), Tiers: pp, Paths: paths},
		test,
		Check{Name: "audit", Kind: KindAudit, Run: dotnetAudit(targets), Tiers: pp, Network: "registry", Paths: paths})
	p.AIProviders = aiProviders(manifests...)
	p.Services = servicesIn(t, dir, manifests...)
	return p, true
}

// dotnetTargets are what each command must name, as dotnet asks which one is meant where a
// folder has several solutions or projects. There is none to name where it has one.
func dotnetTargets(sln, proj []string) []string {
	files := sln
	if len(sln) == 0 {
		files = proj
	}
	names := map[string]string{}
	for _, f := range files { // a.slnx beside a.sln is the same solution in the newer format
		name := path.Base(f)
		if stem := strings.TrimSuffix(strings.TrimSuffix(name, ".slnx"), ".sln"); strings.HasSuffix(name, ".slnx") || names[stem] == "" {
			names[stem] = name
		}
	}
	if len(sln)+len(proj) < 2 {
		return nil
	}
	return slices.Sorted(maps.Values(names))
}

// eachTarget runs a command for each target, all of them even when one fails.
func eachTarget(targets []string, command, options string) string {
	switch len(targets) {
	case 0:
		return strings.TrimSpace(command + " " + options)
	case 1:
		return strings.TrimSpace(command + " " + shellArg(targets[0]) + " " + options)
	}
	names := make([]string, len(targets))
	for i, f := range targets {
		names[i] = shellArg(f)
	}
	return "code=0; for target in " + strings.Join(names, " ") + "; do " + strings.TrimSpace(command+` "$target" `+options) + " || code=1; done; [ $code -eq 0 ]"
}

// dotnetTest is the command that runs the tests, and where it leaves a report of each.
func dotnetTest(t Tree, dir string, sln, proj, targets []string) (run, junit string) {
	options, command := "--no-restore", "dotnet test"
	if option := platformReport(t, dir); option != "" {
		if len(targets) > 0 {
			command += map[bool]string{true: " --solution", false: " --project"}[len(sln) > 0]
		}
		return eachTarget(targets, command, options+" "+option+` --results-directory "$PROBACI_OUT/tests"`), "$PROBACI_OUT/tests/*.trx"
	}
	if len(targets) > 0 {
		// Every one must know the logger, as they get the same options.
		for _, f := range targets {
			one, none := []string{join(dir, f)}, []string(nil)
			if len(sln) == 0 {
				one, none = none, one
			}
			if !reportsTRX(t, dir, one, none) {
				return eachTarget(targets, command, options), ""
			}
		}
		return eachTarget(targets, command, options+` --logger=trx --results-directory "$PROBACI_OUT/tests"`), "$PROBACI_OUT/tests/*.trx"
	}
	if reportsTRX(t, dir, sln, proj) {
		return command + " " + options + ` --logger trx --results-directory "$PROBACI_OUT"`, "$PROBACI_OUT/*.trx"
	}
	return command + " " + options, ""
}

var (
	platformRunner = regexp.MustCompile(`"runner"\s*:\s*"Microsoft\.Testing\.Platform"`)
	platformTests  = regexp.MustCompile(`(?i)Sdk="MSTest\.Sdk|Include="(?:MSTest(?:\.\w+)?|NUnit|xunit(?:\.v3[\w.-]*)?|TUnit(?:\.\w+)?|Microsoft\.NET\.Test\.Sdk|Microsoft\.Testing\.[\w.]+)"`)
	platformTRX    = regexp.MustCompile(`(?i)Sdk="MSTest\.Sdk|Include="(?:MSTest|TUnit|Microsoft\.Testing\.Extensions\.TrxReport)"`)
	platformXunit  = regexp.MustCompile(`(?i)Include="xunit\.v3[\w.-]*"`)
)

// platformReport is the option that makes the tests write a report where global.json chooses
// Microsoft.Testing.Platform for dotnet test. The option comes from a package, and a project
// without it fails on the option, so every test project must have the same one.
func platformReport(t Tree, dir string) string {
	if !platformRunner.Match(jsonc(t.Read(join(dir, "global.json")))) {
		return ""
	}
	all := t.Read(join(dir, "Directory.Build.props")) + t.Read(join(dir, "Directory.Build.targets")) + t.Read(join(dir, "Directory.Packages.props"))
	if has(all, "TestingExtensionsProfile") {
		return ""
	}
	tests, trx, xunit := 0, 0, 0
	common := platformTRX.MatchString(regexp.MustCompile(`<PackageVersion\b[^>]*>`).ReplaceAllString(all, "")) // a version alone adds nothing
	for _, f := range slices.Concat(t.below(dir, "*.csproj"), t.below(dir, "*.fsproj"), t.below(dir, "*.vbproj")) {
		text := t.Read(f)
		if !platformTests.MatchString(text) {
			continue
		}
		tests++
		if has(text, "TestingExtensionsProfile") {
			return "" // one that may leave the package out
		}
		if common || platformTRX.MatchString(text) {
			trx++
		}
		if platformXunit.MatchString(text) {
			xunit++
		}
	}
	switch tests {
	case 0:
	case trx:
		return "--report-trx"
	case xunit:
		return "--report-xunit-trx"
	}
	return ""
}

// reportsTRX reports whether dotnet test in dir is sure to run a test project that knows
// the trx logger. Those on Microsoft.Testing.Platform do not, and refuse the option.
func reportsTRX(t Tree, dir string, sln, proj []string) bool {
	other := func(text string) bool {
		return has(text, "Microsoft.Testing.Platform", "TestingPlatformDotnetTestSupport", "EnableMSTestRunner", "EnableNUnitRunner", "UseMicrosoftTestingPlatformRunner", "MSTest.Sdk")
	}
	if other(t.Read(join(dir, "global.json")) + t.Read(join(dir, "Directory.Build.props"))) {
		return false
	}
	run := proj
	if len(sln) == 1 {
		run = nil
		text := t.Read(sln[0])
		for _, f := range slices.Concat(t.below(dir, "*.csproj"), t.below(dir, "*.fsproj"), t.below(dir, "*.vbproj")) {
			if strings.Contains(text, path.Base(f)) {
				run = append(run, f)
			}
		}
	} else if len(sln) > 1 || len(proj) != 1 {
		return false // dotnet asks which one
	}
	tests := false
	for _, f := range run {
		text := t.Read(f)
		if other(text) {
			return false
		}
		tests = tests || strings.Contains(text, "Microsoft.NET.Test.Sdk")
	}
	return tests
}

// dotnetAudit fails when a package is listed: the command itself exits 0 either
// way. Rows start with ">" in every language the SDK prints.
func dotnetAudit(targets []string) string {
	list := "dotnet list package --vulnerable --include-transitive"
	if len(targets) > 0 {
		list = eachTarget(targets, "dotnet list", "package --vulnerable --include-transitive")
	}
	return `out=$(` + list + `); code=$?; printf '%s\n' "$out"; if [ "$code" -eq 0 ] && printf '%s\n' "$out" | grep -qE '^ *> '; then exit 1; fi; exit "$code"`
}

func (t Tree) parentHasSolution(dir string) bool {
	for dir != "." && dir != "" {
		i := strings.LastIndex(dir, "/")
		if i < 0 {
			dir = "."
		} else {
			dir = dir[:i]
		}
		if len(t.Glob(dir, "*.sln"))+len(t.Glob(dir, "*.slnx")) > 0 {
			return true
		}
	}
	return false
}

// ---------- Ruby ----------

type rubyDetector struct{}

func (rubyDetector) Name() string { return "ruby" }

func (rubyDetector) Detect(t Tree, dir string) (*Package, bool) {
	gem := t.Read(join(dir, "Gemfile"))
	if gem == "" {
		return nil, false
	}
	p := &Package{Languages: []string{"ruby"}, PackageManagers: []string{"bundler"}, VersionFiles: map[string]string{}, Image: "ruby"}
	if t.Exists(join(dir, "Gemfile.lock")) {
		p.Lockfiles = []string{"Gemfile.lock"}
	}
	if v := strings.TrimSpace(t.Read(join(dir, ".ruby-version"))); v != "" {
		p.VersionFiles[".ruby-version"] = v
	}
	p.Install = locked(p, "bundle install", "BUNDLE_FROZEN=true bundle install")
	if !bundlesForLinux(t.Read(join(dir, "Gemfile.lock"))) {
		p.Install = "bundle install"
		p.Warnings = append(p.Warnings, "Gemfile.lock does not name both Linux platforms, so installs may change it; bundle lock --add-platform x86_64-linux aarch64-linux lets them keep to it")
	}
	paths := []string{"**/*.rb", "Gemfile", "Gemfile.lock"}
	if has(gem, "rails") {
		p.Frameworks = append(p.Frameworks, "rails")
	}
	if has(gem, "rubocop") {
		p.Linters = append(p.Linters, "rubocop")
		p.Checks = append(p.Checks, Check{Name: "rubocop", Kind: KindLint, Run: "bundle exec rubocop --format emacs", Tiers: pc, Paths: paths})
	}
	if has(gem, "brakeman") {
		p.Linters = append(p.Linters, "brakeman")
		p.Checks = append(p.Checks, Check{Name: "brakeman", Kind: KindSAST, Run: `bundle exec brakeman --quiet --no-pager --output "$PROBACI_OUT/brakeman.sarif"`, SARIF: "$PROBACI_OUT/brakeman.sarif", Tiers: pp, Paths: paths})
	}
	if t.Exists(join(dir, "sorbet/config")) {
		p.Checks = append(p.Checks, Check{Name: "sorbet", Kind: KindTypecheck, Run: "bundle exec srb tc --remove-path-prefix=./", Tiers: pc, Paths: paths})
	}
	if has(gem, "rspec") || t.Exists(join(dir, "spec")) {
		p.TestFrameworks = append(p.TestFrameworks, "rspec")
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: "bundle exec rspec", Tiers: pp, Paths: paths})
		if has(gem, "rspec_junit_formatter") {
			c := &p.Checks[len(p.Checks)-1]
			c.Run, c.JUnit = "bundle exec rspec --format progress --format RspecJunitFormatter --out "+junitOut, "$PROBACI_OUT/junit.xml"
		}
	} else if t.Exists(join(dir, "test")) {
		p.TestFrameworks = append(p.TestFrameworks, "minitest")
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: "bundle exec rake test", Tiers: pp, Paths: paths})
	} else if t.Exists(join(dir, "Rakefile")) {
		p.TestFrameworks = append(p.TestFrameworks, "rake")
		p.Checks = append(p.Checks, Check{Name: "test", Kind: KindTest, Run: "bundle exec rake", Tiers: pp, Paths: append(paths, "Rakefile", "**/*.rake")})
	}
	if has(gem, "bundler-audit") {
		p.Checks = append(p.Checks, Check{Name: "audit", Kind: KindAudit, Run: "bundle exec bundle-audit check --update", Tiers: pp, Network: "registry", Paths: []string{"Gemfile.lock"}})
	} else if len(p.Lockfiles) > 0 {
		p.Checks = append(p.Checks, trivyAudit("Gemfile.lock"))
	} else {
		p.Warnings = append(p.Warnings, "no Gemfile.lock: the dependency audit has nothing to read; commit the lockfile")
	}
	p.AIProviders = aiProviders(gem)
	p.Services = servicesIn(t, dir, gem)
	return p, true
}

// bundlesForLinux reports whether a Gemfile.lock can be installed as it is in a container
// of any computer. A frozen install refuses a platform that the file does not name.
func bundlesForLinux(lock string) bool {
	_, list, ok := strings.Cut(lock, "\nPLATFORMS\n")
	if !ok {
		return true
	}
	list, _, _ = strings.Cut(list, "\n\n")
	names := strings.Fields(list)
	on := func(cpu string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return n == cpu+"-linux" || n == cpu+"-linux-gnu" })
	}
	return contains(names, "ruby") || on("x86_64") && on("aarch64")
}

// ---------- Swift ----------

type swiftDetector struct{}

func (swiftDetector) Name() string { return "swift" }

func (swiftDetector) Detect(t Tree, dir string) (*Package, bool) {
	pkg := t.Read(join(dir, "Package.swift"))
	xc := append(t.Glob(dir, "*.xcodeproj"), t.Glob(dir, "*.xcworkspace")...)
	if pkg == "" && len(xc) == 0 {
		return nil, false
	}
	p := &Package{Languages: []string{"swift"}, PackageManagers: []string{"swiftpm"}, Image: "swift"}
	if t.Exists(join(dir, "Package.resolved")) {
		p.Lockfiles = []string{"Package.resolved"}
	}
	paths := []string{"**/*.swift", "Package.swift"}
	if strings.Contains(pkg, ".package(") {
		p.Install = locked(p, "swift package resolve", "swift package --force-resolved-versions resolve")
	}
	if pkg != "" {
		p.Checks = append(p.Checks,
			Check{Name: "build", Kind: KindBuild, Run: "swift build", Tiers: pp, Paths: paths},
			Check{Name: "test", Kind: KindTest, Run: "swift test", Tiers: pp, Paths: paths})
		p.Platforms = append(p.Platforms, "linux", "macos")
	}
	if len(xc) > 0 || has(pkg, ".iOS(", ".macOS(") {
		p.Platforms = append(p.Platforms, "macos", "ios")
		p.Warnings = append(p.Warnings, "Apple-platform builds need a macOS host or macOS VM; containers cannot run xcodebuild")
	}
	if t.Exists(join(dir, ".swiftlint.yml")) {
		p.Linters = []string{"swiftlint"}
		p.Checks = append(p.Checks, Check{Name: "swiftlint", Kind: KindLint, Run: "swiftlint lint --strict", Tool: "swiftlint", Tiers: pc, Paths: paths})
	}
	if len(p.Lockfiles) > 0 {
		p.Checks = append(p.Checks, trivyAudit("Package.resolved"))
	}
	p.Platforms = uniq(p.Platforms)
	p.AIProviders = aiProviders(pkg)
	p.Services = servicesIn(t, dir, pkg)
	return p, true
}

// ---------- Dart / Flutter ----------

type dartDetector struct{}

func (dartDetector) Name() string { return "dart" }

func (dartDetector) Detect(t Tree, dir string) (*Package, bool) {
	pub := t.Read(join(dir, "pubspec.yaml"))
	if pub == "" {
		return nil, false
	}
	p := &Package{Name: yamlScalar(pub, "name"), Languages: []string{"dart"}, PackageManagers: []string{"pub"}, Image: "dart"}
	if t.Exists(join(dir, "pubspec.lock")) {
		p.Lockfiles = []string{"pubspec.lock"}
	}
	paths := []string{"**/*.dart", "pubspec.yaml", "pubspec.lock"}
	tool := "dart"
	if has(pub, "sdk: flutter") {
		tool = "flutter"
		p.Frameworks = []string{"flutter"}
		p.Image = "flutter"
		p.Platforms = []string{"android", "ios", "web"}
	}
	p.Install = locked(p, tool+" pub get", tool+" pub get --enforce-lockfile")
	p.Checks = append(p.Checks,
		Check{Name: "format", Kind: KindFormat, Run: "dart format --output=none --set-exit-if-changed .", Tiers: pc, Paths: paths},
		Check{Name: "analyze", Kind: KindLint, Run: tool + " analyze", Tiers: pc, Paths: paths},
		Check{Name: "test", Kind: KindTest, Run: tool + " test", Tiers: pp, Paths: paths})
	if len(p.Lockfiles) > 0 {
		p.Checks = append(p.Checks, trivyAudit("pubspec.lock"))
	} else {
		p.Warnings = append(p.Warnings, "no pubspec.lock: the dependency audit has nothing to read; commit the lockfile")
	}
	p.AIProviders = aiProviders(pub)
	p.Services = servicesIn(t, dir, pub)
	return p, true
}

// ---------- Elixir ----------

type elixirDetector struct{}

var mixApp = regexp.MustCompile(`\bapp:\s*:(\w+)`)

func (elixirDetector) Name() string { return "elixir" }

func (elixirDetector) Detect(t Tree, dir string) (*Package, bool) {
	mix := t.Read(join(dir, "mix.exs"))
	if mix == "" {
		return nil, false
	}
	p := &Package{Languages: []string{"elixir"}, PackageManagers: []string{"mix"}, Image: "elixir"}
	if t.Exists(join(dir, "mix.lock")) {
		p.Lockfiles = []string{"mix.lock"}
	}
	if has(mix, ":phoenix") {
		p.Frameworks = []string{"phoenix"}
	}
	p.Install = locked(p, "mix deps.get", "mix deps.get --check-locked")
	paths := []string{"**/*.ex", "**/*.exs", "mix.lock"}
	if t.Exists(join(dir, ".formatter.exs")) { // without it mix does not know which files to look at
		p.Checks = append(p.Checks, Check{Name: "format", Kind: KindFormat, Run: "mix format --check-formatted", Tiers: pc, Paths: paths})
	}
	p.Checks = append(p.Checks,
		Check{Name: "compile", Kind: KindTypecheck, Run: "mix compile --warnings-as-errors", Tiers: pc, Paths: paths},
		Check{Name: "test", Kind: KindTest, Run: "mix test", Tiers: pp, Paths: paths})
	name := "elixir-project/" + dir
	if m := mixApp.FindStringSubmatch(mix); m != nil {
		name = "elixir-" + m[1] + "/" + dir
	}
	p.Checks[len(p.Checks)-1].TIA = mixStale(name, "")
	if has(mix, ":junit_formatter") {
		c := &p.Checks[len(p.Checks)-1]
		c.Run, c.JUnit = "mix test --formatter JUnitFormatter --formatter ExUnit.CLIFormatter", "_build/test/lib/*/test-junit-report.xml"
		c.TIA = mixStale(name, " --formatter JUnitFormatter --formatter ExUnit.CLIFormatter") + mixNoReport
	}
	if has(mix, ":dialyxir") {
		p.Checks = append(p.Checks, Check{Name: "dialyzer", Kind: KindTypecheck, Run: "mix dialyzer", Tiers: full, Paths: paths})
	}
	if has(mix, ":credo") {
		p.Linters = []string{"credo"}
		p.Checks = append(p.Checks, Check{Name: "credo", Kind: KindLint, Run: "mix credo --strict", Tiers: pc, Paths: paths})
	}
	if has(mix, ":mix_audit") {
		p.Checks = append(p.Checks, Check{Name: "audit", Kind: KindAudit, Run: "mix deps.audit", Tiers: pp, Network: "registry", Paths: paths})
	} else if len(p.Lockfiles) > 0 {
		p.Checks = append(p.Checks, trivyAudit("mix.lock"))
	} else {
		p.Warnings = append(p.Warnings, "no mix.lock: the dependency audit has nothing to read; commit the lockfile")
	}
	p.Services = servicesIn(t, dir, mix)
	return p, true
}

// ---------- Infrastructure ----------

type infraDetector struct{}

func (infraDetector) Name() string { return "infra" }

func (infraDetector) Detect(t Tree, dir string) (*Package, bool) {
	tf := t.Glob(dir, "*.tf")
	if len(t.Glob(dir, "*.tofu")) > 0 {
		tf = nil // OpenTofu reads these too
	}
	chart := t.Exists(join(dir, "Chart.yaml"))
	pulumi := t.Exists(join(dir, "Pulumi.yaml"))
	ansible := t.Exists(join(dir, "ansible.cfg")) || t.Exists(join(dir, "playbook.yml"))
	if len(tf) == 0 && !chart && !pulumi && !ansible {
		return nil, false
	}
	p := &Package{Languages: []string{}, VersionFiles: map[string]string{}}
	if len(tf) > 0 {
		p.Languages = append(p.Languages, "hcl")
		p.PackageManagers = append(p.PackageManagers, "terraform")
		p.Image = "terraform"
		if t.Exists(join(dir, ".terraform.lock.hcl")) {
			p.Lockfiles = append(p.Lockfiles, ".terraform.lock.hcl")
		}
		if v := strings.TrimSpace(t.Read(join(dir, ".terraform-version"))); v != "" {
			p.VersionFiles[".terraform-version"] = v
		}
		paths := []string{"*.tf", "*.tfvars", ".terraform.lock.hcl"}
		p.Checks = append(p.Checks,
			Check{Name: "terraform-fmt", Kind: KindFormat, Run: "terraform fmt -check -recursive", Tiers: pc, Paths: paths},
			Check{Name: "terraform-validate", Kind: KindLint, Run: "terraform init -backend=false -input=false >/dev/null && terraform validate -no-color", Tiers: pp, Network: "registry", Paths: paths})
		if hclTests(t, dir) {
			p.TestFrameworks = append(p.TestFrameworks, "terraform test")
			p.Checks = append(p.Checks, Check{Name: "terraform-test", Kind: KindTest, Run: "terraform init -backend=false -input=false >/dev/null && terraform test -no-color -junit-xml=" + junitOut, JUnit: "$PROBACI_OUT/junit.xml", Tiers: pp, Network: "registry", Paths: append(paths, "**/*.tftest.hcl")})
		}
		if t.Exists(join(dir, ".tflint.hcl")) {
			p.Linters = append(p.Linters, "tflint")
			p.Checks = append(p.Checks, Check{Name: "tflint", Kind: KindLint, Run: "tflint --format compact", Tool: "tflint", Tiers: pc, Paths: paths})
		}
	}
	if chart {
		p.Languages = append(p.Languages, "helm")
		p.Checks = append(p.Checks, Check{Name: "helm-lint", Kind: KindLint, Run: "helm lint .", Tool: "helm", Tiers: pc, Paths: []string{"**"}})
	}
	if pulumi {
		p.Frameworks = append(p.Frameworks, "pulumi")
		p.Warnings = append(p.Warnings, "Pulumi programs are tested through their language package; `pulumi preview` needs cloud credentials and is not run by default")
	}
	if ansible {
		p.Languages = append(p.Languages, "ansible")
		p.Checks = append(p.Checks, Check{Name: "ansible-lint", Kind: KindLint, Run: "ansible-lint", Tool: "ansible-lint", Tiers: pc, Paths: []string{"**/*.yml", "**/*.yaml"}})
	}
	return p, true
}

// ---------- Dockerfiles ----------

type dockerDetector struct{}

func (dockerDetector) Name() string { return "docker" }

func (dockerDetector) Detect(t Tree, dir string) (*Package, bool) {
	files := append(t.Glob(dir, "Dockerfile"), t.Glob(dir, "*.Dockerfile")...)
	files = append(files, t.Glob(dir, "Dockerfile.*")...)
	// Docker reads Dockerfile.dockerignore as the list of files to leave out.
	files = slices.DeleteFunc(files, func(f string) bool { return strings.HasSuffix(f, ".dockerignore") })
	if len(files) == 0 {
		return nil, false
	}
	p := &Package{Languages: []string{"dockerfile"}, Linters: []string{"hadolint"}, Image: "tools"}
	for _, f := range files {
		base := f[strings.LastIndex(f, "/")+1:]
		p.Checks = append(p.Checks, Check{Name: "hadolint:" + base, Kind: KindLint, Run: "hadolint --format tty " + shellArg(base), Tool: "hadolint", Tiers: pc, Paths: []string{base}})
		if unpinned := unpinnedFrom(t.Read(f)); len(unpinned) > 0 {
			p.Warnings = append(p.Warnings, base+": base image not pinned by digest: "+strings.Join(unpinned, ", "))
		}
	}
	p.Checks = append(p.Checks,
		Check{Name: "image-scan", Kind: KindImageScan, Run: "trivy fs --scanners vuln,misconfig --exit-code 1 --severity HIGH,CRITICAL .", Tool: "trivy", Tiers: pp, Network: "registry", Paths: []string{"Dockerfile*", "*.Dockerfile"}})
	return p, true
}

var fromRe = regexp.MustCompile(`(?mi)^FROM\s+(?:--platform=\S+\s+)?(\S+)`)

func unpinnedFrom(dockerfile string) []string {
	var out []string
	stages := map[string]bool{}
	for _, line := range strings.Split(dockerfile, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && strings.EqualFold(f[0], "FROM") && strings.EqualFold(f[len(f)-2], "AS") {
			stages[strings.ToLower(f[len(f)-1])] = true
		}
	}
	for _, m := range fromRe.FindAllStringSubmatch(dockerfile, -1) {
		img := m[1]
		if !strings.Contains(img, "@sha256:") && img != "scratch" && !stages[strings.ToLower(img)] && !strings.Contains(img, "$") {
			out = append(out, img)
		}
	}
	return out
}

// ---------- Shell ----------

type shellDetector struct{}

func (shellDetector) Name() string { return "shell" }

func (shellDetector) Detect(t Tree, dir string) (*Package, bool) {
	sh := append(t.Glob(dir, "*.sh"), t.Glob(dir, "*.bash")...)
	if len(sh) == 0 {
		return nil, false
	}
	names := make([]string, 0, len(sh))
	for _, f := range sh {
		names = append(names, shellArg(f[strings.LastIndex(f, "/")+1:]))
	}
	p := &Package{Languages: []string{"shell"}, Linters: []string{"shellcheck"}, Formatters: []string{"shfmt"}, Image: "tools"}
	p.Checks = append(p.Checks,
		Check{Name: "shellcheck", Kind: KindLint, Run: "shellcheck --format=gcc " + strings.Join(names, " "), Tool: "shellcheck", Tiers: pc, Paths: []string{"*.sh", "*.bash"}},
		Check{Name: "shfmt", Kind: KindFormat, Run: "shfmt -d " + strings.Join(names, " "), Tool: "shfmt", Tiers: pc, Paths: []string{"*.sh", "*.bash"}})
	return p, true
}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9_./+][A-Za-z0-9_./+-]*$`)

// shellArg writes a file name as one shell word, unquoted when it needs no quotes.
// A leading dash gets "./" so a linter does not read the name as an option.
func shellArg(name string) string {
	if plainArg.MatchString(name) {
		return name
	}
	if strings.HasPrefix(name, "-") {
		name = "./" + name
	}
	return "'" + strings.ReplaceAll(name, "'", `'\''`) + "'"
}

// firstWord is the program a command starts. That is what must be on PATH: a tool
// installed inside the project (node_modules, a virtualenv) never is.
func firstWord(cmd string) string {
	w, _, _ := strings.Cut(strings.TrimSpace(cmd), " ")
	return w
}
