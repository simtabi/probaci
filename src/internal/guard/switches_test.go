package guard_test

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestARuleSwitchedOffIsReported(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ file, was, now, rule string }{
		"eslint off":           {"eslint.config.js", "export default [{ rules: {\n  'no-eval': 'error',\n} }]\n", "export default [{ rules: {\n  'no-eval': 'off',\n} }]\n", guard.RuleSwitchedOff},
		"eslint list off":      {"eslint.config.js", "export default [{ rules: {\n  'no-eval': ['error'],\n} }]\n", "export default [{ rules: {\n  'no-eval': [\n    'off'],\n} }]\n", guard.RuleSwitchedOff},
		"eslint zero":          {".eslintrc.json", `{"rules": {"no-eval": 2}}`, `{"rules": {"no-eval": 0}}`, guard.RuleSwitchedOff},
		"eslint warning":       {".eslintrc.json", `{"rules": {"no-eval": "error"}}`, `{"rules": {"no-eval": "warn"}}`, guard.RuleSwitchedOff},
		"eslint preset's rule": {".eslintrc.yml", "rules:\n  semi: error\n", "rules:\n  semi: error\n  no-eval: off\n", guard.RuleSwitchedOff},
		"eslint rule gone":     {".eslintrc.yml", "rules:\n  semi: error\n  no-eval: error\n", "rules:\n  semi: error\n", guard.RuleSwitchedOff},
		"eslint commented out": {"eslint.config.mjs", "export default [{ rules: {\n  'no-eval': 'error',\n} }]\n", "export default [{ rules: {\n  // 'no-eval': 'error',\n} }]\n", guard.RuleSwitchedOff},
		"eslint preset gone":   {".eslintrc.json", `{"extends": ["eslint:recommended", "x"]}`, `{"extends": ["x"]}`, guard.RuleSwitchedOff},
		"eslint list limit":    {"eslint.config.js", "export default [{ rules: { 'max-lines': ['error', 300] } }]\n", "export default [{ rules: { 'max-lines': ['error', 900] } }]\n", guard.RuleThreshold},
		"eslint object limit":  {"eslint.config.js", "export default [{ rules: { complexity: ['error', { variant: 'classic', max: 10 }] } }]\n", "export default [{ rules: { complexity: ['error', { variant: 'classic', max: 40 }] } }]\n", guard.RuleThreshold},
		"biome":                {"biome.json", `{"linter": {"rules": {"suspicious": {"noDebugger": {"level": "error"}}}}}`, `{"linter": {"rules": {"suspicious": {"noDebugger": {"level": "off"}}}}}`, guard.RuleSwitchedOff},
		"mypy strict":          {"mypy.ini", "[mypy]\nstrict = True\n", "[mypy]\nstrict = False\n", guard.RuleSwitchedOff},
		"mypy one check":       {"pyproject.toml", "[tool.mypy]\nstrict = true\n", "[tool.mypy]\nstrict = true\nignore_missing_imports = true\n", guard.RuleSwitchedOff},
		"tsconfig":             {"tsconfig.json", "{\n  // checked\n  \"compilerOptions\": {\"strict\": true}\n}\n", "{\n  // checked\n  \"compilerOptions\": {\"strict\": false}\n}\n", guard.RuleSwitchedOff},
		"tsconfig key gone":    {"packages/a/tsconfig.base.json", `{"compilerOptions": {"strict": true, "outDir": "x"}}`, `{"compilerOptions": {"outDir": "x"}}`, guard.RuleSwitchedOff},
		"ruff select emptied":  {"ruff.toml", "select = [\n  \"E\",\n  \"B\",\n]\n", "select = []\n", guard.RuleSwitchedOff},
		"ruff select narrowed": {"pyproject.toml", "[tool.ruff.lint]\nselect = [\"E\", \"F\"]\n", "[tool.ruff.lint]\nselect = [\"E501\", \"F\"]\n", guard.RuleSwitchedOff},
		"flake8":               {".flake8", "[flake8]\nselect = E,F,W\n", "[flake8]\nselect = E,F\n", guard.RuleSwitchedOff},
		"golangci enable":      {".golangci.yml", "linters:\n  enable:\n    - errcheck\n    - gosec\n", "linters:\n  enable:\n    - errcheck\n", guard.RuleSwitchedOff},
		"golangci default":     {".golangci.yml", "linters:\n  default: all\n", "linters:\n  default: none\n", guard.RuleSwitchedOff},
		"phpstan include":      {"phpstan.neon", "includes:\n\t- vendor/strict.neon\n\t- b.neon\n", "includes:\n\t- b.neon\n", guard.RuleSwitchedOff},
		"rubocop cop":          {".rubocop.yml", "Style/Eval:\n  Enabled: true\n", "Style/Eval:\n  Enabled: false\n", guard.RuleSwitchedOff},
		"rubocop default cop":  {".rubocop.yml", "AllCops:\n  NewCops: enable\n", "AllCops:\n  NewCops: enable\nSecurity/Eval:\n  Enabled: false\n", guard.RuleSwitchedOff},
		"rubocop limit":        {".rubocop.yml", "Metrics/MethodLength:\n  Max: 10\n", "Metrics/MethodLength:\n  Max: 90\n", guard.RuleThreshold},
		"cargo lint":           {"Cargo.toml", "[lints.clippy]\nunwrap_used = \"deny\"\n", "[lints.clippy]\nunwrap_used = \"allow\"\n", guard.RuleSwitchedOff},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := violations(t, map[string]string{c.file: c.was}, map[string]string{c.file: c.now}); got[c.rule] == 0 {
				t.Errorf("not seen: %v", got)
			}
			if got := violations(t, map[string]string{c.file: c.now}, map[string]string{c.file: c.was}); got[guard.RuleSwitchedOff]+got[guard.RuleThreshold] != 0 && name != "ruff select narrowed" {
				t.Errorf("the other way round is stricter: %v", got)
			}
		})
	}
}

func TestAStricterOrMovedRuleIsNotReported(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ file, was, now string }{
		"moved":             {"eslint.config.js", "export default [{ rules: { 'a-b': 'error', 'c-d': 'off' } }]\n", "export default [{\n  rules: {\n    'c-d': 'off',\n    'a-b': ['error'],\n  },\n}]\n"},
		"longer comment":    {"eslint.config.js", "export default []\n", "// 'no-eval': 'off' would be wrong\nexport default []\n"},
		"wider select":      {"ruff.toml", "select = [\"E501\"]\n", "select = [\"E5\", \"B\"]\n"},
		"all":               {"ruff.toml", "select = [\"E501\"]\n", "select = [\"ALL\"]\n"},
		"no rule":           {"tsconfig.json", `{"compilerOptions": {"declaration": true}}`, `{"compilerOptions": {"declaration": false}}`},
		"an option":         {".eslintrc.json", `{"rules": {"x-y": ["error", {"max": 2}]}}`, `{"rules": {"x-y": ["error", {"max": 1}]}}`},
		"first config":      {"src/other.txt", "a\n", "b\n"},
		"a dependency":      {"Cargo.toml", "[dependencies]\na = \"1\"\n", "[dependencies]\na = \"2\"\n"},
		"what a test reads": {"testdata/.eslintrc.json", `{"rules": {"no-eval": 2}}`, `{"rules": {"no-eval": 0}}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := violations(t, map[string]string{c.file: c.was}, map[string]string{c.file: c.now}); len(got) != 0 {
				t.Errorf("%v", got)
			}
		})
	}
	if got := violations(t, map[string]string{"a.txt": ""}, map[string]string{".eslintrc.json": `{"rules": {"no-eval": 0}}`}); got[guard.RuleSwitchedOff] != 0 {
		t.Errorf("a project's first configuration: %v", got)
	}
	if got := violations(t, map[string]string{".eslintrc.json": `{"rules": {"no-eval": 2}}`}, map[string]string{"src/.eslintrc.json": `{"rules": {"no-eval": 0}}`}); got[guard.RuleSwitchedOff] == 0 {
		t.Errorf("a configuration for one folder that takes a rule back: %v", got)
	}
}

func TestAWeakerScriptOfAJobIsReported(t *testing.T) {
	t.Parallel()
	const cfg = `version: 1
jobs:
  - {name: a, kind: test, tiers: [pre-push], run: './check.sh --all'}
  - {name: b, kind: test, tiers: [pre-push], run: 'make -C sub verify'}
  - {name: c, kind: test, tiers: [pre-push], dir: web, run: 'npm test'}
  - {name: d, kind: test, tiers: [pre-push], run: 'cd web && composer run lint'}
  - {name: e, kind: lint, tiers: [pre-push], run: 'shellcheck checked.sh && ./after.sh'}
`
	files := map[string]string{
		config.FileName:     cfg,
		"check.sh":          "#!/bin/sh\nset -e\n# all of it\nsh scripts/more.sh\ngo test ./...\n",
		"scripts/more.sh":   "go vet ./...\n",
		"unused.sh":         "go vet ./...\n",
		"checked.sh":        "go vet ./...\n",
		"after.sh":          "go vet ./...\n",
		"sub/Makefile":      "verify: unit\n\tlint .\n\nunit:\n\tgo test .\n\nclean:\n\trm -r out\n",
		"web/package.json":  `{"scripts": {"test": "npm run unit && lint", "unit": "vitest run", "dev": "vite"}}`,
		"web/composer.json": `{"scripts": {"lint": ["phpstan", "pint --test"]}}`,
	}
	for name, c := range map[string]struct {
		file, from, to string
		want           int
	}{
		"only read by a linter":  {"checked.sh", "go vet ./...", "true", 0},
		"behind a linter":        {"after.sh", "go vet ./...", "true", 1},
		"line removed":           {"check.sh", "go test ./...\n", "", 1},
		"failure passes":         {"check.sh", "go test ./...\n", "go test ./... || true\n", 1},
		"early end":              {"check.sh", "set -e\n", "set -e\nexit 0\n", 1},
		"script of a script":     {"scripts/more.sh", "go vet ./...", "true", 1},
		"target":                 {"sub/Makefile", "\tlint .", "\t@true", 1},
		"target that it needs":   {"sub/Makefile", "go test .", "go test . -run X", 1},
		"npm script":             {"web/package.json", " && lint", "", 1},
		"npm script of a script": {"web/package.json", "vitest run", "vitest run || true", 1},
		"composer":               {"web/composer.json", `"phpstan", `, "", 1},
		"another command":        {"check.sh", "go test ./...\n", "go test ./...\ngo build ./...\n", 0},
		"comment":                {"check.sh", "# all of it", "# everything", 0},
		"other target":           {"sub/Makefile", "rm -r out", "rm -rf out", 0},
		"other npm script":       {"web/package.json", `"vite"`, `"vite --open"`, 0},
		"npm script with more":   {"web/package.json", "vitest run", "vitest run && tsc", 0},
		"script of no job":       {"unused.sh", "go vet ./...", "true", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := testutil.Repo(t, files)
			if strings.Count(files[c.file], c.from) != 1 {
				t.Fatalf("%q is not there once", c.from)
			}
			testutil.Write(t, dir, map[string]string{c.file: strings.Replace(files[c.file], c.from, c.to, 1)})
			if got := check(t, dir); got[guard.RuleScriptWeakened] != c.want || len(got) > c.want {
				t.Errorf("%v", got)
			}
		})
	}
	// A change cannot take the script out of the job and weaken it in one go.
	dir := testutil.Repo(t, files)
	testutil.Write(t, dir, map[string]string{"check.sh": "true\n", config.FileName: strings.Replace(cfg, "./check.sh --all", "true", 1)})
	if got := check(t, dir); got[guard.RuleScriptWeakened] != 1 || got[guard.RuleConfigWeakened] == 0 {
		t.Errorf("both at once: %v", got)
	}
}
