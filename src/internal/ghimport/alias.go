package ghimport

import (
	"errors"

	"go.yaml.in/yaml/v3"
)

// maxNodes is how large a workflow may become when its aliases are written out.
const maxNodes = 200_000

// resolved copies a document with every alias and merge key written out, so that
// nothing after it needs to know about them.
func resolved(n *yaml.Node) (*yaml.Node, error) {
	r := resolver{left: maxNodes, open: map[*yaml.Node]bool{}}
	return r.copy(n)
}

type resolver struct {
	left int
	open map[*yaml.Node]bool // anchors being copied
}

func (r *resolver) copy(n *yaml.Node) (*yaml.Node, error) {
	if r.left--; r.left < 0 {
		return nil, errors.New("the workflow is too large with its aliases written out")
	}
	if n.Kind == yaml.AliasNode {
		if n.Alias == nil || r.open[n.Alias] {
			return nil, errors.New("the alias *" + n.Value + " contains itself")
		}
		r.open[n.Alias] = true
		defer delete(r.open, n.Alias)
		return r.copy(n.Alias)
	}
	out := *n
	out.Anchor, out.Content = "", make([]*yaml.Node, 0, len(n.Content))
	for _, c := range n.Content {
		made, err := r.copy(c)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, made)
	}
	if out.Kind == yaml.MappingNode {
		merge(&out)
	}
	return &out, nil
}

// merge writes out << keys. The mapping's own keys win, then the earlier source.
// GitHub does not know them; Gitea and Forgejo do.
func merge(m *yaml.Node) {
	var own, from []*yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		switch {
		case k.ShortTag() != "!!merge":
			own = append(own, k, v)
		case v.Kind == yaml.SequenceNode:
			from = append(from, v.Content...)
		default:
			from = append(from, v)
		}
	}
	m.Content = own
	for _, src := range from {
		if src.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(src.Content); i += 2 {
			if child(m, src.Content[i].Value) == nil {
				m.Content = append(m.Content, src.Content[i], src.Content[i+1])
			}
		}
	}
}
