package commitlint_test

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/commitlint"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func load(t *testing.T, file, body string) *commitlint.Config {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{file: body})
	if got := commitlint.Find(dir); got != file {
		t.Fatalf("Find: %q, want %q", got, file)
	}
	c, err := commitlint.Load(dir, file)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func broken(c *commitlint.Config, msg string) string {
	var out []string
	for _, p := range c.Check(msg) {
		name := p.Rule
		if p.Warning {
			name += "?"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func TestConventionalRules(t *testing.T) {
	c := load(t, ".commitlintrc.json", `{"extends":["@commitlint/config-conventional"]}`)
	if len(c.Notes) != 0 {
		t.Errorf("every conventional rule is supported: %v", c.Notes)
	}
	long := strings.Repeat("a", 101)
	for msg, want := range map[string]string{
		"feat: add it": "", "feat(api)!: add it\n\nBREAKING CHANGE: gone": "",
		"Add it": "subject-empty type-empty", "feature: add it": "type-enum", "Fix: add it": "type-case type-enum",
		"fix: Add it": "subject-case", "fix: add it.": "subject-full-stop", "fix: ": "header-trim subject-empty",
		"fix: " + long:                    "header-max-length",
		"fix: " + strings.Repeat("é", 95): "", "fix: " + strings.Repeat("é", 96): "header-max-length",
		"fix: a\n\n" + long: "body-max-line-length", "fix: a\n\nhttps://x/" + long: "",
		"fix: a\nbody": "body-leading-blank?", "fix: a\n\nbody\nRefs: x": "footer-leading-blank?",
		"Merge branch 'x'": "", "fixup! nope": "", "Revert \"x\"": "", "revert: Undo it": "subject-case", "v1.2.3": "",
	} {
		if got := broken(c, msg); got != want {
			t.Errorf("%.30q breaks %q, want %q", msg, got, want)
		}
	}
}

func TestOwnRulesAndWhatIsNotRead(t *testing.T) {
	c := load(t, ".commitlintrc.yml", "extends: ['@commitlint/config-conventional', 'other']\nrules:\n  type-enum: [2, always, [new]]\n  scope-enum: [2, always, [api, ui]]\n  subject-case: [0]\n  signed-off-by: [2, always, x]\n")
	for msg, want := range map[string]string{"new(api): A": "", "feat: a": "type-enum", "new(db): a": "scope-enum"} {
		if got := broken(c, msg); got != want {
			t.Errorf("%q breaks %q, want %q", msg, got, want)
		}
	}
	notes := strings.Join(c.Notes, "\n")
	if !strings.Contains(notes, `"other"`) || !strings.Contains(notes, "signed-off-by") {
		t.Errorf("what is not applied must be said: %q", notes)
	}
	if c := load(t, "commitlint.config.js", "module.exports = {}"); len(c.Notes) != 1 || broken(c, "nope") == "" {
		t.Errorf("a config that is code: %v", c.Notes)
	}
	if c := load(t, "package.json", `{"commitlint":{"rules":{"type-enum":[2,"always",["new"]]}}}`); broken(c, "fix: a") != "type-enum" {
		t.Error("rules in package.json are not read")
	}
}
