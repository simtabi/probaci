// Package commitlint checks commit messages against a project's commitlint
// configuration without Node. It reads JSON and YAML configurations and the rules
// of @commitlint/config-conventional; a rule or file it cannot read is reported,
// never silently passed.
package commitlint

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Files are the names commitlint looks for, besides a key in package.json.
var files = []string{
	".commitlintrc", ".commitlintrc.json", ".commitlintrc.yaml", ".commitlintrc.yml",
	".commitlintrc.js", ".commitlintrc.cjs", ".commitlintrc.mjs", ".commitlintrc.ts", ".commitlintrc.cts",
	"commitlint.config.js", "commitlint.config.cjs", "commitlint.config.mjs", "commitlint.config.ts", "commitlint.config.cts",
}

// Find returns the project's commitlint configuration file, or "".
func Find(root string) string {
	for _, f := range files {
		if fi, err := os.Stat(filepath.Join(root, f)); err == nil && fi.Mode().IsRegular() {
			return f
		}
	}
	if raw, _ := packageKey(root); raw != nil {
		return "package.json"
	}
	return ""
}

func packageKey(root string) (json.RawMessage, error) {
	b, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return nil, err
	}
	var pkg struct {
		Commitlint json.RawMessage `json:"commitlint"`
	}
	err = json.Unmarshal(b, &pkg)
	return pkg.Commitlint, err
}

type rule struct {
	level  int // 0 off, 1 warning, 2 error
	always bool
	value  any
}

// Config is the rules to apply.
type Config struct {
	rules map[string]rule
	// Notes say what in the configuration is not applied.
	Notes []string
}

// conventional is @commitlint/config-conventional.
func conventional() map[string]rule {
	return map[string]rule{
		"body-leading-blank":     {1, true, nil},
		"body-max-line-length":   {2, true, 100},
		"footer-leading-blank":   {1, true, nil},
		"footer-max-line-length": {2, true, 100},
		"header-max-length":      {2, true, 100},
		"header-trim":            {2, true, nil},
		"subject-case":           {2, false, []any{"sentence-case", "start-case", "pascal-case", "upper-case"}},
		"subject-empty":          {2, false, nil},
		"subject-full-stop":      {2, false, "."},
		"type-case":              {2, true, "lower-case"},
		"type-empty":             {2, false, nil},
		"type-enum":              {2, true, []any{"build", "chore", "ci", "docs", "feat", "fix", "perf", "refactor", "revert", "style", "test"}},
	}
}

// Load reads the configuration file Find returned.
func Load(root, name string) (*Config, error) {
	c := &Config{rules: map[string]rule{}}
	raw, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return nil, err
	}
	if slices.Contains([]string{".js", ".cjs", ".mjs", ".ts", ".cts"}, filepath.Ext(name)) {
		c.rules = conventional()
		c.Notes = append(c.Notes, name+" is code, which local-ci does not run: only the rules of config-conventional are checked; move it to .commitlintrc.yml to have its own rules applied")
		return c, nil
	}
	if name == "package.json" {
		if raw, err = packageKey(root); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	var doc struct {
		Extends any              `yaml:"extends"`
		Rules   map[string][]any `yaml:"rules"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	ext, _ := doc.Extends.([]any)
	if s, ok := doc.Extends.(string); ok {
		ext = []any{s}
	}
	for _, e := range ext {
		if s := fmt.Sprint(e); s == "@commitlint/config-conventional" || s == "conventional" {
			c.rules = conventional()
		} else {
			c.Notes = append(c.Notes, fmt.Sprintf("%s extends %q, which local-ci does not read", name, s))
		}
	}
	for n, v := range doc.Rules {
		r := rule{always: true}
		if len(v) > 0 {
			r.level, _ = v[0].(int)
		}
		if len(v) > 1 {
			r.always = v[1] != "never"
		}
		if len(v) > 2 {
			r.value = v[2]
		}
		c.rules[n] = r
	}
	names := make([]string, 0, len(c.rules))
	for n, r := range c.rules {
		if r.level > 0 && !supported(n, r) {
			names = append(names, n)
		}
	}
	if sort.Strings(names); len(names) > 0 {
		c.Notes = append(c.Notes, name+": not checked by local-ci: "+strings.Join(names, ", "))
	}
	return c, nil
}

// Rules is how many rules Check applies.
func (c *Config) Rules() int {
	n := 0
	for name, r := range c.rules {
		if r.level > 0 && supported(name, r) {
			n++
		}
	}
	return n
}

// supported reports whether Check applies the rule as it is configured.
func supported(name string, r rule) bool {
	switch name {
	case "header-max-length", "body-max-line-length", "footer-max-line-length", "header-min-length":
		_, ok := r.value.(int)
		return ok && r.always
	case "type-enum", "scope-enum":
		return r.always && words(r.value) != nil
	case "header-trim", "body-leading-blank", "footer-leading-blank":
		return r.always
	case "type-empty", "subject-empty", "scope-empty":
		return true
	case "subject-full-stop":
		_, ok := r.value.(string)
		return ok || r.value == nil
	case "type-case", "scope-case":
		return r.always && r.value == "lower-case"
	case "subject-case":
		return !r.always && slices.Contains(words(r.value), "sentence-case")
	}
	return false
}

func words(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = fmt.Sprint(e)
		}
		return out
	}
	return nil
}

// Problem is one rule a message breaks.
type Problem struct {
	Rule    string
	Message string
	Warning bool
}

var (
	header = regexp.MustCompile(`^(\w*)(?:\((.*)\))?!?: (.*)$`)
	// The messages git and hosts write themselves, which commitlint ignores too.
	ignored = regexp.MustCompile(`^(Merge (pull request|branch|tag|remote-tracking branch|commit)\b|Merged .+ (in|into) |[Rr]evert |(fixup|squash|amend)! |v?\d+\.\d+\.\d+\S*$|Initial commit$)`)
	footer  = regexp.MustCompile(`^([\w-]+|BREAKING CHANGE)(: | #)\S`)
)

// Check returns the rules msg breaks, in a stable order.
func (c *Config) Check(msg string) []Problem {
	msg = strings.TrimRight(msg, "\n")
	lines := strings.Split(msg, "\n")
	head := lines[0]
	if ignored.MatchString(head) {
		return nil
	}
	var typ, scope, subject string
	if m := header.FindStringSubmatch(head); m != nil {
		typ, scope, subject = m[1], m[2], strings.TrimSpace(m[3])
	}
	body, foot := split(lines[1:])
	var out []Problem
	for name, r := range c.rules {
		if r.level == 0 || !supported(name, r) {
			continue
		}
		why := ""
		n, _ := r.value.(int)
		switch name {
		case "header-max-length":
			if l := utf8.RuneCountInString(head); l > n {
				why = fmt.Sprintf("the header has %d characters; the limit is %d", l, n)
			}
		case "header-min-length":
			if l := utf8.RuneCountInString(head); l < n {
				why = fmt.Sprintf("the header has %d characters; it needs %d", l, n)
			}
		case "header-trim":
			if strings.TrimSpace(head) != head {
				why = "the header has space around it"
			}
		case "type-empty":
			why = emptiness("type", typ, r.always)
		case "scope-empty":
			why = emptiness("scope", scope, r.always)
		case "subject-empty":
			why = emptiness("subject", subject, r.always)
		case "type-enum":
			if typ != "" && !slices.Contains(words(r.value), typ) {
				why = fmt.Sprintf("type %q is not one of %s", typ, strings.Join(words(r.value), ", "))
			}
		case "scope-enum":
			for _, s := range strings.FieldsFunc(scope, func(r rune) bool { return strings.ContainsRune(`/\, `, r) }) {
				if !slices.Contains(words(r.value), s) {
					why = fmt.Sprintf("scope %q is not one of %s", s, strings.Join(words(r.value), ", "))
				}
			}
		case "type-case":
			if typ != strings.ToLower(typ) {
				why = "the type is not lower-case"
			}
		case "scope-case":
			if scope != strings.ToLower(scope) {
				why = "the scope is not lower-case"
			}
		case "subject-case":
			// Sentence, start, pascal and upper case all begin with a capital.
			if r, _ := utf8.DecodeRuneInString(subject); unicode.IsUpper(r) {
				why = "the subject starts with a capital"
			}
		case "subject-full-stop":
			stop, _ := r.value.(string)
			if stop == "" {
				stop = "."
			}
			if subject != "" && strings.HasSuffix(subject, stop) != r.always {
				why = map[bool]string{true: "the subject does not end with ", false: "the subject ends with "}[r.always] + stop
			}
		case "body-leading-blank":
			if len(lines) > 1 && strings.TrimSpace(lines[1]) != "" {
				why = "there is no blank line between the header and the body"
			}
		case "footer-leading-blank":
			if len(foot) > 0 && len(body) > 0 && strings.TrimSpace(body[len(body)-1]) != "" {
				why = "there is no blank line before the footer"
			}
		case "body-max-line-length":
			why = longest("body", body, n)
		case "footer-max-line-length":
			why = longest("footer", foot, n)
		}
		if why != "" {
			out = append(out, Problem{Rule: name, Message: why, Warning: r.level == 1})
		}
	}
	slices.SortFunc(out, func(a, b Problem) int { return strings.Compare(a.Rule, b.Rule) })
	return out
}

func emptiness(what, v string, mustBeEmpty bool) string {
	switch {
	case v == "" && !mustBeEmpty:
		return "there is no " + what + "; the header is not in the form type(scope): subject"
	case v != "" && mustBeEmpty:
		return "the " + what + " must be empty"
	}
	return ""
}

// split separates the trailing block of "Token: value" lines from the body.
func split(lines []string) (body, foot []string) {
	i := len(lines)
	for i > 0 && footer.MatchString(lines[i-1]) {
		i--
	}
	return lines[:i], lines[i:]
}

func longest(what string, lines []string, limit int) string {
	for _, l := range lines {
		// A long link cannot be wrapped; commitlint lets it pass too.
		if n := utf8.RuneCountInString(l); n > limit && !strings.Contains(l, "://") {
			return fmt.Sprintf("a line of the %s has %d characters; the limit is %d", what, n, limit)
		}
	}
	return ""
}
