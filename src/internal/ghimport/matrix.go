package ghimport

import (
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxCombinations is how many jobs one matrix may become; GitHub allows 256.
const maxCombinations = 32

var matrixRe = regexp.MustCompile(`\$\{\{\s*matrix\.([A-Za-z0-9_.-]+)\s*\}\}`)

// combination is one job of a matrix.
type combination struct {
	label  string            // its values, "" when there is only one combination
	values map[string]string // by key; the parts of an object as key.part
}

// combinations lists the jobs a matrix stands for as GitHub does: every pairing of
// the axes, without those in exclude, then what include adds. computed names the
// parts only GitHub can fill in.
func combinations(job *yaml.Node) (all []combination, computed []string) {
	m := child(child(job, "strategy"), "matrix")
	if m != nil && m.Kind == yaml.ScalarNode && exprRe.MatchString(m.Value) {
		return []combination{{}}, []string{"the matrix"}
	}
	var axes []string
	made := []map[string]string{{}}
	for i := 0; m != nil && m.Kind == yaml.MappingNode && i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i].Value, m.Content[i+1]
		switch {
		case v.Kind == yaml.ScalarNode && exprRe.MatchString(v.Value):
			computed = append(computed, "matrix key "+k)
		case k != "include" && k != "exclude" && v.Kind == yaml.SequenceNode && len(v.Content) > 0:
			axes = append(axes, k)
			var longer []map[string]string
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
	sort.Strings(computed)
	if x := child(m, "exclude"); x != nil {
		for _, item := range x.Content {
			out := entry(item)
			made = slices.DeleteFunc(made, func(c map[string]string) bool { return len(out) > 0 && agrees(c, out, nil) })
		}
	}
	if len(axes) == 0 {
		made = nil
	}
	own := len(made) // include never changes one that it added itself
	if x := child(m, "include"); x != nil {
		original := make([]map[string]string, own)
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
	taken := map[string]bool{}
	for i, c := range made {
		label := ""
		if len(made) > 1 {
			label = labelOf(c, axes, i >= own)
			for taken[label] {
				label += "+"
			}
			taken[label] = true
		}
		all = append(all, combination{label, c})
	}
	if len(all) == 0 {
		all = []combination{{}}
	}
	return all, computed
}

// entry is one item of include or exclude.
func entry(n *yaml.Node) map[string]string {
	out := map[string]string{}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			flatten(out, n.Content[i].Value, n.Content[i+1])
		}
	}
	return out
}

func flatten(into map[string]string, key string, v *yaml.Node) {
	switch v.Kind {
	case yaml.ScalarNode:
		into[key] = v.Value
	case yaml.MappingNode:
		for i := 0; i+1 < len(v.Content); i += 2 {
			flatten(into, key+"."+v.Content[i].Value, v.Content[i+1])
		}
	}
}

// agrees reports whether c has the values of e. With axes, only the keys of e that
// belong to an axis count: the others are new to c.
func agrees(c, e map[string]string, axes []string) bool {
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
func labelOf(c map[string]string, axes []string, added bool) string {
	var parts []string
	for _, axis := range axes {
		for _, k := range slices.Sorted(maps.Keys(c)) {
			if k == axis || strings.HasPrefix(k, axis+".") {
				parts = append(parts, c[k])
			}
		}
	}
	if added {
		for _, k := range slices.Sorted(maps.Keys(c)) {
			if axis, _, _ := strings.Cut(k, "."); !slices.Contains(axes, axis) {
				parts = append(parts, c[k])
			}
		}
	}
	return strings.Join(parts, "-")
}

// copyNode copies n, so that filling in one combination leaves the next its text.
func copyNode(n *yaml.Node) *yaml.Node {
	c := *n
	c.Content = make([]*yaml.Node, len(n.Content))
	for i := range n.Content {
		c.Content[i] = copyNode(n.Content[i])
	}
	return &c
}

// substitute writes the matrix values into every string of a job. One the
// combination lacks is empty, as on GitHub, unless the matrix was not all known.
func substitute(n *yaml.Node, values map[string]string, computed bool) {
	if n.Kind == yaml.ScalarNode && matrixRe.MatchString(n.Value) {
		whole := matrixRe.FindString(n.Value) == n.Value
		n.Value = matrixRe.ReplaceAllStringFunc(n.Value, func(m string) string {
			v, ok := values[matrixRe.FindStringSubmatch(m)[1]]
			if !ok && computed {
				return m
			}
			return v
		})
		// timeout-minutes: '${{ matrix.t }}' is a number, but the version 3.10 is not 3.1.
		if v, err := strconv.ParseFloat(n.Value, 64); whole && err == nil && strconv.FormatFloat(v, 'f', -1, 64) == n.Value {
			n.Tag, n.Style = "", 0
		}
	}
	for _, c := range n.Content {
		substitute(c, values, computed)
	}
}
