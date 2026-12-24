package detect

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Registry is every ecosystem detector, in output order. To add an ecosystem,
// write a type implementing Detector (and optionally WorkspaceDetector) and append it.
var Registry = []Detector{
	nodeDetector{},
	phpDetector{},
	pythonDetector{},
	goDetector{},
	rustDetector{},
	jvmDetector{},
	dotnetDetector{},
	rubyDetector{},
	swiftDetector{},
	dartDetector{},
	elixirDetector{},
	infraDetector{},
	dockerDetector{},
	shellDetector{},
	repoDetector{},
	semgrepDetector{},
}

// Names lists registered detector names.
func Names() []string {
	out := make([]string, len(Registry))
	for i, d := range Registry {
		out[i] = d.Name()
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// Minimal TOML/YAML readers: detection needs a handful of keys, not a full parser,
// and a malformed manifest must still produce a result rather than abort the walk.

func tomlString(src, key string) string {
	re := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(key) + `\s*=\s*"([^"]*)"`)
	if m := re.FindStringSubmatch(src); m != nil {
		return m[1]
	}
	return ""
}

func tomlArray(src, key string) []string {
	re := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(key) + `\s*=\s*\[(.*?)\]`)
	m := re.FindStringSubmatch(src)
	if m == nil {
		return nil
	}
	var out []string
	for _, q := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(m[1], -1) {
		out = append(out, q[1])
	}
	return out
}

func yamlScalar(src, key string) string {
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `:\s*['"]?([^'"\n#]+)`)
	if m := re.FindStringSubmatch(src); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func yamlList(src, key string) []string {
	var file map[string]yaml.Node
	if yaml.Unmarshal([]byte(src), &file) != nil {
		return nil
	}
	var list []string
	node := file[key]
	_ = node.Decode(&list)
	return list
}
