package ghimport

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// structure is a value with parts: a list or an object.
type structure struct{ node *yaml.Node }

// structureOf reads a list or an object. JSON is YAML too, which keeps its order.
func structureOf(b []byte) (any, bool) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil || len(doc.Content) != 1 {
		return nil, false
	}
	return structure{doc.Content[0]}, true
}

// scalar is the value of a node without parts.
func scalar(n *yaml.Node) any {
	switch n.ShortTag() {
	case "!!null":
		return nil
	case "!!bool":
		return strings.EqualFold(n.Value, "true")
	case "!!int", "!!float":
		var number float64
		if n.Decode(&number) == nil {
			return number
		}
	}
	return n.Value
}

// result is what a function gives for arguments that are known, unless it is one that
// needs the run or is asked for something that is not read here.
func result(name string, args []any) (any, bool) {
	lower := func(i int) string { return strings.ToLower(asText(args[i])) }
	switch {
	case name == "contains" && len(args) == 2:
		if s, ok := args[0].(structure); ok {
			return s.node.Kind == yaml.SequenceNode && slices.ContainsFunc(s.node.Content, func(n *yaml.Node) bool {
				return n.Kind == yaml.ScalarNode && compareValues("==", scalar(n), args[1])
			}), true
		}
		return strings.Contains(lower(0), lower(1)), true
	case name == "startswith" && len(args) == 2:
		return strings.HasPrefix(lower(0), lower(1)), true
	case name == "endswith" && len(args) == 2:
		return strings.HasSuffix(lower(0), lower(1)), true
	case name == "format" && len(args) > 0:
		return format(asText(args[0]), args[1:])
	case name == "join" && (len(args) == 1 || len(args) == 2):
		between := ","
		if len(args) == 2 {
			between = asText(args[1])
		}
		s, ok := args[0].(structure)
		if !ok {
			return asText(args[0]), true
		}
		var parts []string
		for _, n := range s.node.Content {
			if n.Kind != yaml.ScalarNode || s.node.Kind != yaml.SequenceNode {
				return nil, false
			}
			parts = append(parts, asText(scalar(n)))
		}
		return strings.Join(parts, between), true
	case name == "fromjson" && len(args) == 1:
		text, ok := args[0].(string)
		if !ok || !json.Valid([]byte(text)) {
			return nil, false
		}
		v, ok := structureOf([]byte(text))
		if s, _ := v.(structure); ok && s.node.Kind == yaml.ScalarNode {
			return scalar(s.node), true
		}
		return v, ok
	case name == "tojson" && len(args) == 1:
		if _, ok := args[0].(structure); ok {
			return nil, false
		}
		var b bytes.Buffer
		to := json.NewEncoder(&b)
		to.SetEscapeHTML(false)
		err := to.Encode(args[0])
		return strings.TrimSpace(b.String()), err == nil
	}
	return nil, false
}

var placeRe = regexp.MustCompile(`\{\{|\}\}|\{([0-9]+)\}|[{}]`)

// format puts the arguments in the places {0}, {1} and so on. {{ and }} are single braces.
func format(s string, args []any) (any, bool) {
	ok := true
	out := placeRe.ReplaceAllStringFunc(s, func(m string) string {
		if m == "{{" || m == "}}" {
			return m[:1]
		}
		i, err := strconv.Atoi(strings.Trim(m, "{}"))
		if err != nil || i >= len(args) {
			ok = false // GitHub refuses it
			return ""
		}
		if _, parts := args[i].(structure); parts {
			ok = false
		}
		return asText(args[i])
	})
	return out, ok
}
