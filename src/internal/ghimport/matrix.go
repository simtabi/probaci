package ghimport

import (
	"regexp"
	"sort"

	"gopkg.in/yaml.v3"
)

var matrixRe = regexp.MustCompile(`\$\{\{\s*matrix\.([A-Za-z0-9_-]+)\s*\}\}`)

// firstMatrix returns the values of a job's first matrix combination, and which
// parts of the matrix only GitHub can compute.
func firstMatrix(job *yaml.Node) (first map[string]string, computed []string) {
	var j struct {
		Strategy struct {
			Matrix yaml.Node `yaml:"matrix"`
		} `yaml:"strategy"`
	}
	first = map[string]string{}
	_ = job.Decode(&j) // a job that does not fit is reported when it is decoded in full
	m := &j.Strategy.Matrix
	if m.Kind == yaml.ScalarNode && exprRe.MatchString(m.Value) {
		return first, []string{"the matrix"}
	}
	scalars := func(n *yaml.Node) {
		for i := 0; n.Kind == yaml.MappingNode && i+1 < len(n.Content); i += 2 {
			if k, v := n.Content[i].Value, n.Content[i+1]; v.Kind == yaml.ScalarNode && first[k] == "" {
				first[k] = v.Value
			}
		}
	}
	var include *yaml.Node
	for i := 0; m.Kind == yaml.MappingNode && i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i].Value, m.Content[i+1]
		switch {
		case v.Kind == yaml.ScalarNode && exprRe.MatchString(v.Value):
			computed = append(computed, "matrix key "+k)
		case k == "include":
			include = v
		case k != "exclude" && v.Kind == yaml.SequenceNode && len(v.Content) > 0 && v.Content[0].Kind == yaml.ScalarNode:
			first[k] = v.Content[0].Value
		}
	}
	// With no axes, the first include entry is the first combination.
	if len(first) == 0 && include != nil && len(include.Content) > 0 {
		scalars(include.Content[0])
	}
	sort.Strings(computed)
	return first, computed
}

// substitute writes the matrix values into every string of a job.
func substitute(n *yaml.Node, first map[string]string) {
	if n.Kind == yaml.ScalarNode && matrixRe.MatchString(n.Value) {
		whole := matrixRe.FindString(n.Value) == n.Value
		n.Value = matrixRe.ReplaceAllStringFunc(n.Value, func(m string) string {
			if v, ok := first[matrixRe.FindStringSubmatch(m)[1]]; ok {
				return v
			}
			return m
		})
		if whole {
			n.Tag, n.Style = "", 0 // timeout-minutes: '${{ matrix.t }}' is a number
		}
	}
	for _, c := range n.Content {
		substitute(c, first)
	}
}
