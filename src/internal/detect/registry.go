package detect

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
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
	denoDetector{},
	cmakeDetector{},
	mesonDetector{},
	zigDetector{},
	nimDetector{},
	ocamlDetector{},
	luaDetector{},
	powershellDetector{},
	solidityDetector{},
	scalaDetector{},
	clojureDetector{},
	haskellDetector{},
	erlangDetector{},
	gleamDetector{},
	crystalDetector{},
	juliaDetector{},
	rDetector{},
	perlDetector{},
	protoDetector{},
	sqlDetector{},
	apiDetector{},
	graphqlDetector{},
	groovyDetector{},
	nixDetector{},
	bazelDetector{},
	cloudformationDetector{},
	bicepDetector{},
	infraDetector{},
	tofuDetector{},
	kubernetesDetector{},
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

type tomlKey struct {
	name   string
	values []string // the strings of a list
}

var (
	tomlTable = regexp.MustCompile(`(?m)^\s*\[+\s*([A-Za-z0-9_."-]+)\s*\]+\s*(?:#.*)?$`)
	tomlList  = regexp.MustCompile(`(?m)^\s*["']?([A-Za-z0-9_.-]+)["']?\s*=\s*\[((?:[^\]"'#]|"[^"]*"|'[^']*'|#[^\n]*)*)\]`)
	tomlText  = regexp.MustCompile(`#[^\n]*|"([^"]*)"|'([^']*)'`)
)

// tomlKeys lists the keys of one table whose value is a list of strings.
func tomlKeys(src, table string) []tomlKey {
	var out []tomlKey
	heads := tomlTable.FindAllStringSubmatchIndex(src, -1)
	for i, h := range heads {
		if src[h[2]:h[3]] != table {
			continue
		}
		end := len(src)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		for _, m := range tomlList.FindAllStringSubmatch(src[h[1]:end], -1) {
			k := tomlKey{name: m[1]}
			for _, v := range tomlText.FindAllStringSubmatch(m[2], -1) {
				if s := v[1] + v[2]; s != "" {
					k.values = append(k.values, s)
				}
			}
			out = append(out, k)
		}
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
