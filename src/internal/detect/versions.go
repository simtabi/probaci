package detect

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// setupInputs maps the version input of a setup action to the ecosystem it sets up.
var setupInputs = map[string]string{
	"go-version": "go", "node-version": "node", "python-version": "python",
	"php-version": "php", "java-version": "jvm", "ruby-version": "ruby",
}

var matrixRef = regexp.MustCompile(`^\$\{\{\s*matrix\.([\w-]+)\s*\}\}$`)

// VersionMismatches compares the language versions that workflows pin with the
// versions the project's own files declare. A pin it cannot read as a version
// (an expression, "stable", a range) is not reported.
func VersionMismatches(res *Result) []string {
	declared := map[string][][2]string{} // ecosystem -> file, version
	for _, p := range res.Packages {
		for file, v := range p.VersionFiles {
			if file == ".tool-versions" || !strings.ContainsAny(v, "0123456789") {
				continue
			}
			name, _, _ := strings.Cut(file, "#")
			declared[p.Ecosystem] = append(declared[p.Ecosystem], [2]string{join(p.Dir, name), v})
		}
	}
	for _, d := range declared {
		slices.SortFunc(d, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	}
	var out []string
	t := Tree{Root: res.Root}
	for _, ci := range res.CIPlatforms {
		if ci.Lint != "actionlint" {
			continue
		}
		for _, f := range ci.Files {
			for _, pin := range workflowPins(t.Read(f)) {
				want := declared[pin.ecosystem]
				if len(want) == 0 || !slices.ContainsFunc(pin.versions, readable) {
					continue
				}
				if !slices.ContainsFunc(want, func(w [2]string) bool {
					return slices.ContainsFunc(pin.versions, func(v string) bool { return !readable(v) || satisfies(v, w[1]) })
				}) {
					out = append(out, fmt.Sprintf("%s sets %s to %s, but %s says %s", f, pin.input, strings.Join(pin.versions, ", "), want[0][0], want[0][1]))
				}
			}
		}
	}
	return uniq(out)
}

type versionPin struct {
	ecosystem, input string
	versions         []string
}

func workflowPins(src string) []versionPin {
	var wf struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix yaml.Node `yaml:"matrix"`
			} `yaml:"strategy"`
			Steps []struct {
				With map[string]yaml.Node `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	// What decoded before an odd value is still worth comparing.
	_ = yaml.Unmarshal([]byte(src), &wf)
	jobs := make([]string, 0, len(wf.Jobs))
	for n := range wf.Jobs {
		jobs = append(jobs, n)
	}
	sort.Strings(jobs)
	var out []versionPin
	for _, n := range jobs {
		j := wf.Jobs[n]
		for _, s := range j.Steps {
			for _, input := range slices.Sorted(maps.Keys(setupInputs)) {
				node, ok := s.With[input]
				if !ok {
					continue
				}
				vs := strings.Fields(node.Value)
				if m := matrixRef.FindStringSubmatch(strings.TrimSpace(node.Value)); m != nil {
					vs = matrixValues(&j.Strategy.Matrix, m[1])
				}
				if len(vs) > 0 {
					out = append(out, versionPin{setupInputs[input], input, vs})
				}
			}
		}
	}
	return out
}

// matrixValues lists what a matrix key takes, from its own list and from include.
func matrixValues(m *yaml.Node, key string) []string {
	var out []string
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i].Value, m.Content[i+1]
		if v.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range v.Content {
			switch {
			case k == key && item.Kind == yaml.ScalarNode:
				out = append(out, item.Value)
			case k == "include" && item.Kind == yaml.MappingNode:
				for x := 0; x+1 < len(item.Content); x += 2 {
					if item.Content[x].Value == key {
						out = append(out, item.Content[x+1].Value)
					}
				}
			}
		}
	}
	return out
}

var plainVersion = regexp.MustCompile(`^v?\d+(\.\d+)*(\.[x*])?$`)

func readable(v string) bool { return plainVersion.MatchString(v) }

// satisfies reports whether the pinned version fits what a project file declares.
// Where the declaration is a range this does not fully read, the answer is yes.
func satisfies(pin, declared string) bool {
	got := numbers(pin)
	if len(got) == 0 {
		return true
	}
	for _, alt := range strings.Split(strings.ReplaceAll(declared, "||", "|"), "|") {
		alt = strings.TrimSpace(alt)
		op := alt[:len(alt)-len(strings.TrimLeft(alt, "^~>=<! "))]
		first := strings.FieldsFunc(alt[len(op):], func(r rune) bool { return r == ' ' || r == ',' })
		if len(first) == 0 {
			return true
		}
		want := numbers(first[0])
		if len(want) == 0 {
			return true
		}
		cmp := compareCommon(got, want)
		switch strings.TrimSpace(op) {
		case "", "=", "==":
			if cmp == 0 {
				return true
			}
		case ">=", ">":
			if cmp >= 0 {
				return true
			}
		case "^", "~", "~>":
			if cmp >= 0 && got[0] == want[0] {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// compareCommon compares the parts both versions have: 1.27 equals 1.27.5.
func compareCommon(a, b []int) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

var firstVersion = regexp.MustCompile(`\d+(\.\d+)*`)

func numbers(v string) []int {
	var out []int
	for _, s := range strings.Split(firstVersion.FindString(v), ".") {
		n, err := strconv.Atoi(s)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}
