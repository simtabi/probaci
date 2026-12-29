package ghimport

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// maxCombinations is how many jobs one matrix may become; GitHub allows 256.
	maxCombinations = 32
	// maxPairings is how large a matrix is worked out at all, before exclude.
	maxPairings = 10_000
)

var matrixRe = regexp.MustCompile(`(?i)\$\{\{\s*matrix\.([a-z0-9_.-]+)\s*\}\}`)

// values are those of one combination, by key in lower case; the parts of an object
// as key.part. Each is text, a float64, a bool, nil or a list.
type values map[string]any

// list is a value that is itself a list, as YAML. Nothing here looks inside one.
type list string

// find looks up a key. isPart reports the name of an object, which has parts but no
// value of its own.
func (vs values) find(key string) (v any, ok, isPart bool) {
	key = strings.ToLower(key)
	if v, ok := vs[key]; ok {
		return v, true, false
	}
	for k := range vs {
		if strings.HasPrefix(k, key+".") {
			return nil, false, true
		}
	}
	return nil, false, false
}

// asText is what GitHub writes for a value.
func asText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case list:
		return string(x)
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// combination is one job of a matrix.
type combination struct {
	label  string // its values, "" when there is only one combination
	values values
}

// matrix is what a job's strategy stands for.
type matrix struct {
	all      []combination // at least one, unless refused
	computed []string      // the parts only GitHub can fill in
	refused  string        // why there is no job at all
}

// combinations lists the jobs a matrix stands for as GitHub does: every pairing of
// the axes, without those in exclude, then what include adds.
func combinations(job *yaml.Node) matrix {
	strategy := child(job, "strategy")
	m := child(strategy, "matrix")
	for what, n := range map[string]*yaml.Node{"the strategy": strategy, "the matrix": m} {
		if n != nil && n.Kind == yaml.ScalarNode && exprRe.MatchString(n.Value) {
			return matrix{all: []combination{{}}, computed: []string{what}}
		}
	}
	if m == nil || m.Kind != yaml.MappingNode {
		return matrix{all: []combination{{}}}
	}
	var out matrix
	var axes []string
	made := []values{{}}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i].Value, m.Content[i+1]
		switch {
		case v.Kind == yaml.ScalarNode && exprRe.MatchString(v.Value):
			out.computed = append(out.computed, "matrix key "+k)
		case k != "include" && k != "exclude" && v.Kind == yaml.SequenceNode:
			if len(made)*len(v.Content) > maxPairings {
				return matrix{refused: "the matrix has more than " + strconv.Itoa(maxPairings) + " combinations, and GitHub runs at most 256; the job is not imported"}
			}
			axes = append(axes, strings.ToLower(k))
			var longer []values
			for _, c := range made {
				for _, item := range v.Content {
					with := maps.Clone(c)
					flatten(with, k, item)
					longer = append(longer, with)
				}
			}
			made = longer
		}
	}
	sort.Strings(out.computed)
	if x := child(m, "exclude"); x != nil {
		for _, item := range x.Content {
			leave := entry(item)
			made = slices.DeleteFunc(made, func(c values) bool { return len(leave) > 0 && agrees(c, leave, nil) })
		}
	}
	if len(axes) == 0 {
		made = nil
	}
	own := len(made) // include never changes one that it added itself
	if x := child(m, "include"); x != nil {
		original := make([]values, own)
		for i := range original {
			original[i] = maps.Clone(made[i])
		}
		for _, item := range x.Content {
			extra, joined := entry(item), false
			for i := range original {
				if agrees(original[i], extra, axes) {
					maps.Copy(made[i], extra)
					joined = true
				}
			}
			if !joined && len(extra) > 0 {
				made = append(made, extra)
			}
		}
	}
	for i, c := range made {
		label := ""
		if len(made) > 1 {
			label = labelOf(c, axes, i >= own)
		}
		out.all = append(out.all, combination{label, c})
	}
	switch {
	case len(out.all) > 0:
	case len(out.computed) > 0 || len(axes) == 0:
		out.all = []combination{{}}
	default:
		out.refused = "the matrix has no combination, which GitHub refuses; the job is not imported"
	}
	return out
}

// entry is one item of include or exclude.
func entry(n *yaml.Node) values {
	out := values{}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			flatten(out, n.Content[i].Value, n.Content[i+1])
		}
	}
	return out
}

func flatten(into values, key string, n *yaml.Node) {
	key = strings.ToLower(key)
	switch n.Kind {
	case yaml.ScalarNode:
		into[key] = scalar(n)
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			flatten(into, key+"."+n.Content[i].Value, n.Content[i+1])
		}
	case yaml.SequenceNode:
		b, _ := yaml.Marshal(n)
		into[key] = list(b)
	}
}

// agrees reports whether c has the values of e. With axes, only the keys of e that
// belong to an axis count: the others are new to c.
func agrees(c, e values, axes []string) bool {
	for k, v := range e {
		axis, _, _ := strings.Cut(k, ".")
		if axes != nil && !slices.Contains(axes, axis) {
			continue
		}
		if had, ok := c[k]; !ok || had != v {
			return false
		}
	}
	return true
}

// labelOf joins the values that tell a combination from the others.
func labelOf(c values, axes []string, added bool) string {
	var parts []string
	for _, axis := range axes {
		for _, k := range slices.Sorted(maps.Keys(c)) {
			if k == axis || strings.HasPrefix(k, axis+".") {
				parts = append(parts, asText(c[k]))
			}
		}
	}
	if added {
		for _, k := range slices.Sorted(maps.Keys(c)) {
			if axis, _, _ := strings.Cut(k, "."); !slices.Contains(axes, axis) {
				parts = append(parts, asText(c[k]))
			}
		}
	}
	return cmp.Or(strings.Join(parts, "-"), "empty")
}

// missingKeys lists the matrix values a job uses that no combination has.
func missingKeys(job *yaml.Node, all []combination) []string {
	var out []string
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		for _, m := range matrixRe.FindAllStringSubmatch(n.Value, -1) {
			had := slices.ContainsFunc(all, func(c combination) bool {
				_, ok, isPart := c.values.find(m[1])
				return ok || isPart
			})
			if !had && !slices.Contains(out, m[1]) {
				out = append(out, m[1])
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(job)
	return out
}

// fill copies a job with what p knows written into its text: the values of one combination,
// inputs and more. A matrix value the combination lacks is empty, as on GitHub, unless the
// matrix was not all known. Conditions keep their text: there, the text "false" is not the
// value false.
func (p picture) fill(job *yaml.Node) *yaml.Node {
	out := *job
	out.Content = slices.Clone(job.Content)
	for i := 1; i < len(out.Content); i += 2 {
		switch v := out.Content[i]; {
		case out.Content[i-1].Value == "if":
		case out.Content[i-1].Value == "steps" && v.Kind == yaml.SequenceNode:
			steps := *v
			steps.Content = make([]*yaml.Node, len(v.Content))
			for k, s := range v.Content {
				if s.Kind == yaml.MappingNode {
					steps.Content[k] = p.fill(s)
				} else {
					steps.Content[k] = p.substitute(s, false)
				}
			}
			out.Content[i] = &steps
		default:
			out.Content[i] = p.substitute(v, false)
		}
	}
	return &out
}

// fillStrategy copies a job with what p knows written into its strategy, where a list or
// an object may stand for a whole value, as in ${{ fromJSON(inputs.versions) }}.
func (p picture) fillStrategy(job *yaml.Node) *yaml.Node {
	out := *job
	out.Content = slices.Clone(job.Content)
	for i := 0; i+1 < len(out.Content); i += 2 {
		if out.Content[i].Value == "strategy" {
			out.Content[i+1] = p.substitute(out.Content[i+1], true)
		}
	}
	return &out
}

func (p picture) substitute(n *yaml.Node, parts bool) *yaml.Node {
	out := *n
	out.Content = make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		out.Content[i] = p.substitute(c, parts)
	}
	if n.Kind != yaml.ScalarNode || !exprRe.MatchString(n.Value) {
		return &out
	}
	whole := exprRe.FindString(n.Value) == strings.TrimSpace(n.Value)
	if whole && parts {
		if v, ok := p.expr(strings.TrimSpace(n.Value)); ok {
			if s, ok := v.(structure); ok {
				return s.node
			}
			if b, ok := v.(bool); ok {
				return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(b)}
			}
		}
	}
	out.Value = p.text(n.Value)
	if !whole || out.Value == n.Value {
		return &out
	}
	// timeout-minutes: '${{ matrix.t }}' is a number, but the version "3.10" is not 3.1.
	if v, err := strconv.ParseFloat(out.Value, 64); err == nil && asText(v) == out.Value {
		out.Tag, out.Style = "", 0
	} else if out.Value == "" {
		out.Tag, out.Style = "!!null", 0
	}
	return &out
}
