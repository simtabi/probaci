package guard

import (
	"cmp"
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/report"
)

// A setting is one rule, switch or limit of a tool's configuration. A lower strength
// is the weaker setting.
type setting struct {
	key, name, raw string
	strength       float64
	off            bool // set like this, it checks nothing: worth a word also where it was not set before
	limit          bool // a number, not a switch
	n              int  // the line
}

const word = `["']?([@\w][\w@/.:-]*)["']?`

var (
	// severity is a rule with how much it counts, as ESLint, Biome, stylelint, golangci-lint's
	// revive, Dart and Cargo's lints write it: a word, or a list that begins with it.
	severity = regexp.MustCompile(word + `\s*[:=]\s*(?:\[\s*)?(?:["'](off|warn|warning|error|info|ignore|allow|deny|forbid)["']|(off|warn|warning|error|ignore|null)\b|([012])\s*[,}\]\n])`)
	// level is the same in Biome's and Cargo's long form: a rule = { level: "off" }.
	level = regexp.MustCompile(word + `\s*[:=]\s*\{\s*["']?level["']?\s*[:=]\s*["'](off|warn|error|info|allow|deny|forbid)["']`)
	// notRules are options with such a value: level belongs to the rule before it.
	notRules = regexp.MustCompile(`^(?:level|max|min|indent|tabWidth|printWidth|indentWidth|lineWidth|before|after|ecmaVersion|version|depth)$`)
	// ruleMax is a limit in a list or behind the word max: max-lines: [error, 300].
	ruleMax = regexp.MustCompile(`["']?((?:[@\w-]+/)?(?:max-[a-z-]+|complexity|cognitive-complexity))["']?\s*:\s*\[\s*["']?\w+["']?\s*,\s*(?:\{[^{}]*?["']?max["']?\s*:\s*)?([0-9]+)`)
	// boolean is a switch.
	boolean = regexp.MustCompile(`(?i)` + word + `\s*[:=]\s*["']?(true|false)\b`)
	// strictKeys check more when true, looseKeys when false.
	strictKeys = regexp.MustCompile(`^(?:strict\w*|disallow_\w+|check_untyped_defs|warn_\w+|no_implicit_\w+|extra_checks|noImplicit\w+|noUnused\w+|noUnchecked\w+|noFallthrough\w+|noPropertyAccessFromIndexSignature|exactOptionalPropertyTypes|useUnknownInCatchVariables|alwaysStrict|check(?:[A-Z]|-)[\w-]+|report[A-Z]\w+|treatPhpDocTypesAsCertain|forceErrors|recommended|enable-all|branch|failOn\w+|beStrictAbout\w+|strict-casts|strict-inference|strict-raw-types)$`)
	looseKeys  = regexp.MustCompile(`^(?:ignore_missing_imports|ignore_errors|allow_\w+|implicit_\w+|allowUnreachableCode|allowUnusedLabels|skipLibCheck|suppress\w+|disable-all|passWithNoTests)$`)
	// chosen are lists that name what a tool checks.
	chosen = regexp.MustCompile(`(?m)(?:^|[{,\s])["']?(select|extend-select|enable|extends|includes|enable_error_code|opt_in_rules|only_rules|analyzer_rules)["']?\s*[:=][ \t]*(\[[^\]]*\]|[^\s#\[{][^\n]*|(?:\n[ \t]*-[ \t]+[^\n]*)+|(?:\n[ \t]+[^\s=:]+)+)`)
	// golangciDefault is the set golangci-lint 2 starts from.
	golangciDefault = regexp.MustCompile(`(?m)^\s+(default):\s*["']?(all|standard|fast|none)\b`)

	eslintFile   = regexp.MustCompile(`(?:^|/)(?:\.eslintrc[^/]*|eslint\.config\.[^/]*|\.stylelintrc[^/]*|stylelint\.config\.[^/]*|biome\.jsonc?|\.oxlintrc\.json|\.commitlintrc[^/]*|commitlint\.config\.[^/]*|analysis_options\.yaml|Cargo\.toml|\.golangci\.[^/]*)$`)
	switchFile   = regexp.MustCompile(`(?:^|/)(?:mypy\.ini|\.mypy\.ini|setup\.cfg|pyproject\.toml|tox\.ini|\.coveragerc|[^/]*tsconfig[^/]*\.json|pyrightconfig\.json|phpstan\.neon[^/]*|phpunit\.xml[^/]*|analysis_options\.yaml|biome\.jsonc?|\.golangci\.[^/]*|(?:jest|vitest)\.config\.[^/]*)$`)
	listFile     = regexp.MustCompile(`(?:^|/)(?:\.eslintrc[^/]*|\.?ruff\.toml|pyproject\.toml|\.flake8|setup\.cfg|tox\.ini|mypy\.ini|\.golangci\.[^/]*|phpstan\.neon[^/]*|\.swiftlint\.yml|\.stylelintrc[^/]*|[^/]*tsconfig[^/]*\.json)$`)
	rubocopFile  = regexp.MustCompile(`(?:^|/)\.rubocop[^/]*\.yml$`)
	slashComment = regexp.MustCompile(`\.(?:[cm]?[jt]sx?|jsonc?)$|rc$`)
)

// switched reports whether f is a tool's configuration in which a rule can be switched off.
func switched(f string) bool {
	return !fixture.MatchString(f) && (eslintFile.MatchString(f) || switchFile.MatchString(f) || listFile.MatchString(f) || rubocopFile.MatchString(f))
}

// switchedOff compares every rule, switch, list of rules and limit of a tool's
// configuration with what it was. A new file counts where the project's root has one of
// that name, whose rules it can take back for a folder.
func switchedOff(in Input, base, f, st string) []report.Violation {
	if !switched(f) {
		return nil
	}
	was, had := gitx.Show(in.Root, base, f)
	if !had {
		if _, root := gitx.Show(in.Root, base, path.Base(f)); !root || path.Base(f) == "Cargo.toml" || st != "A" {
			return nil
		}
	}
	before, after := settings(f, was), settings(f, content(in, f))
	var v []report.Violation
	add := func(rule string, n int, format string, a ...any) {
		v = append(v, report.Violation{Rule: rule, File: f, Line: n, Message: fmt.Sprintf(format, a...)})
	}
	for _, key := range keysOf(before, after) {
		old, now := of(before, key), of(after, key)
		for i, s := range now {
			switch {
			case i >= len(old):
				if s.off {
					add(RuleSwitchedOff, s.n, "%s set to %s", s.name, s.raw)
				}
			case s.strength < old[i].strength:
				rule := RuleSwitchedOff
				if s.limit {
					rule = RuleThreshold
				}
				add(rule, s.n, "%s changed from %s to %s", s.name, old[i].raw, s.raw)
			}
		}
		for _, o := range old[min(len(now), len(old)):] {
			if !o.off && !o.limit { // without a limit there is the tool's own, which may be stricter
				add(RuleSwitchedOff, 0, "%s (was %s) removed", o.name, o.raw)
			}
		}
	}
	for key, names := range chosenLists(f, was) {
		now := chosenLists(f, content(in, f))
		for _, n := range names {
			if !covers(now, key, n) {
				add(RuleSwitchedOff, 0, "%s taken out of %s", n, key)
			}
		}
	}
	slices.SortFunc(v, func(a, b report.Violation) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Message, b.Message))
	})
	return v
}

func keysOf(lists ...[]setting) []string {
	var out []string
	for _, l := range lists {
		for _, s := range l {
			if !slices.Contains(out, s.key) {
				out = append(out, s.key)
			}
		}
	}
	return out
}

// of returns the settings of key, the strictest first, so that blocks can change places.
func of(l []setting, key string) []setting {
	var out []setting
	for _, s := range l {
		if s.key == key {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b setting) int { return cmp.Compare(b.strength, a.strength) })
	return out
}

var ranks = map[string]float64{
	"off": 0, "0": 0, "ignore": 0, "allow": 0, "none": 0, "null": 0, "false": 0,
	"info": 1, "warn": 1, "warning": 1, "1": 1,
	"error": 2, "2": 2, "deny": 2, "true": 2, "forbid": 3,
}

// settings reads what a configuration sets. It goes by the text, because half of these
// files are programs.
func settings(f, text string) []setting {
	text = uncommented(f, text)
	if rubocopFile.MatchString(f) {
		return rubocop(text)
	}
	var out []setting
	at := func(i int) int { return 1 + strings.Count(text[:i], "\n") }
	add := func(kind, name, raw string, i int, strength float64) {
		out = append(out, setting{key: kind + name, name: name, raw: raw, strength: strength, off: strength == 0, n: at(i)})
	}
	if eslintFile.MatchString(f) {
		for _, re := range []*regexp.Regexp{severity, level} {
			for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
				name, raw := text[m[2]:m[3]], ""
				for g := 4; g < len(m); g += 2 {
					if m[g] >= 0 {
						raw = text[m[g]:m[g+1]]
					}
				}
				if notRules.MatchString(name) || raw == "null" && !strings.Contains(path.Base(f), "stylelint") {
					continue
				}
				add("rule ", name, raw, m[2], ranks[raw])
			}
		}
		for _, m := range ruleMax.FindAllStringSubmatchIndex(text, -1) {
			n, _ := strconv.ParseFloat(text[m[4]:m[5]], 64)
			name := text[m[2]:m[3]]
			out = append(out, setting{key: "limit " + name, name: name, raw: text[m[4]:m[5]], strength: -n, limit: true, n: at(m[2])})
		}
	}
	if switchFile.MatchString(f) {
		for _, m := range boolean.FindAllStringSubmatchIndex(text, -1) {
			name, raw := text[m[2]:m[3]], strings.ToLower(text[m[4]:m[5]])
			switch {
			case strictKeys.MatchString(name):
				add("switch ", name, raw, m[2], ranks[raw])
			case looseKeys.MatchString(name):
				add("switch ", name, raw, m[2], 2-ranks[raw])
			}
		}
	}
	if strings.HasPrefix(path.Base(f), ".golangci.") {
		for _, m := range golangciDefault.FindAllStringSubmatchIndex(text, -1) {
			raw := text[m[4]:m[5]]
			add("switch ", "linters.default", raw, m[2], map[string]float64{"none": 0, "fast": 1, "standard": 2, "all": 3}[raw])
		}
	}
	return out
}

// rubocop reads cops, whose settings are on lines of their own below the name.
func rubocop(text string) []setting {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	var out []setting
	top := doc.Content[0].Content
	for i := 0; i+1 < len(top); i += 2 {
		cop, sets := top[i].Value, top[i+1]
		if sets.Kind != yaml.MappingNode {
			continue
		}
		for k := 0; k+1 < len(sets.Content); k += 2 {
			key, val := sets.Content[k].Value, sets.Content[k+1]
			name := cop + " " + key
			switch key {
			case "Enabled", "DisabledByDefault":
				strength := 2.0
				if (val.Value == "false") == (key == "Enabled") {
					strength = 0
				}
				out = append(out, setting{key: name, name: name, raw: val.Value, strength: strength, off: strength == 0, n: val.Line})
			case "Max":
				n, err := strconv.ParseFloat(val.Value, 64)
				if err != nil {
					n = math.Inf(1)
				}
				out = append(out, setting{key: name, name: name, raw: val.Value, strength: -n, limit: true, n: val.Line})
			}
		}
	}
	return out
}

var listName = regexp.MustCompile(`[^\s,"'\[\]#]+`)

// chosenLists reads the lists that say what a tool checks, by the key of each.
func chosenLists(f, text string) map[string][]string {
	if !listFile.MatchString(f) {
		return nil
	}
	out := map[string][]string{}
	for _, m := range chosen.FindAllStringSubmatch(uncommented(f, text), -1) {
		for _, n := range listName.FindAllString(m[2], -1) {
			if n != "-" && !slices.Contains(out[m[1]], n) {
				out[m[1]] = append(out[m[1]], n)
			}
		}
	}
	return out
}

// covers reports whether a name is still among those chosen: itself, a group that it
// belongs to as E501 does to E5, or everything.
func covers(lists map[string][]string, key, name string) bool {
	keys := []string{key}
	if key == "select" || key == "extend-select" {
		keys = []string{"select", "extend-select"}
	}
	for _, k := range keys {
		for _, n := range lists[k] {
			if n == name || strings.EqualFold(n, "all") || strings.Contains(key, "select") && strings.HasPrefix(name, n) {
				return true
			}
		}
	}
	return false
}

// uncommented blanks comments out, so that lines keep their numbers and a rule in a
// comment is not set. A quoted string keeps what looks like the start of one.
func uncommented(f, text string) string {
	slashes := slashComment.MatchString(f)
	b := []byte(text)
	quote, blank := byte(0), byte(0) // blank is '\n' until the end of a line, '*' until the end of a block
	for i := 0; i < len(b); i++ {
		c := b[i]
		next := byte(0)
		if i+1 < len(b) {
			next = b[i+1]
		}
		switch {
		case blank == '\n' && c == '\n':
			blank = 0
		case blank == '*' && c == '*' && next == '/':
			b[i], b[i+1], blank = ' ', ' ', 0
			i++
		case blank != 0:
			if c != '\n' {
				b[i] = ' '
			}
		case quote != 0:
			switch c {
			case '\\':
				i++
			case quote, '\n':
				quote = 0
			}
		case c == '"' || c == '\'' && (i == 0 || !isLetter(b[i-1])) || c == '`':
			quote = c
		case slashes && c == '/' && (next == '/' || next == '*'):
			blank = '\n'
			if next == '*' {
				blank = '*'
			}
			b[i] = ' '
			b[i+1] = ' '
			i++
		case !slashes && (c == '#' || c == ';' && (i == 0 || b[i-1] == '\n')) || c == '#' && strings.HasSuffix(path.Base(f), "rc"):
			b[i], blank = ' ', '\n'
		}
	}
	return string(b)
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
