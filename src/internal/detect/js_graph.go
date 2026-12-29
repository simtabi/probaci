package detect

import (
	"encoding/json"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The packages of a JavaScript workspace use one another in more ways than package.json
// says. Nx and Turborepo work the rest out by running; this reads the same files. What it
// cannot tell it counts as used, which costs a job and never misses one.

// jsProject is a folder with a package.json or an Nx project.json.
type jsProject struct {
	dir   string
	names []string // that package.json and Nx know it by
	tags  []string // Nx's
	uses  []string // folders
	files []string // files and patterns outside every project
}

// nxProject is what of project.json, or of "nx" in package.json, names other projects.
type nxProject struct {
	Name         string          `json:"name"`
	Tags         []string        `json:"tags"`
	ImplicitDeps []string        `json:"implicitDependencies"`
	Targets      json.RawMessage `json:"targets"`
}

type turboFile struct {
	GlobalDependencies []string             `json:"globalDependencies"`
	Tasks              map[string]turboTask `json:"tasks"`
	Pipeline           map[string]turboTask `json:"pipeline"` // before Turborepo 2
}

type turboTask struct {
	DependsOn []string `json:"dependsOn"`
	Inputs    []string `json:"inputs"`
}

// jsGraph reads the workspaces under Turborepo or Nx, and those whose tsconfig.json has
// paths. It is keyed by folder.
func jsGraph(t Tree, res *Result) map[string]*jsProject {
	graph := map[string]*jsProject{}
	seen := map[string]bool{}
	for _, w := range res.Workspaces {
		if seen[w.Dir] || !strings.HasSuffix(w.Tool, "-workspaces") && w.Tool != "nx" && w.Tool != "turborepo" {
			continue
		}
		seen[w.Dir] = true
		projects := jsProjects(t, w.Dir)
		for _, p := range projects {
			readImports(t, w.Dir, p, projects)
			graph[p.dir] = p
		}
		readTurbo(t, w.Dir, projects)
		readNx(t, w.Dir, projects)
	}
	return graph
}

// jsProjects finds the projects below root, which is not one of them: its jobs see every file.
func jsProjects(t Tree, root string) []*jsProject {
	var out []*jsProject
	dirs := map[string]*jsProject{}
	for _, file := range slices.Concat(t.below(root, "package.json"), t.below(root, "project.json")) {
		dir := path.Dir(file)
		if dir == root {
			continue
		}
		p := dirs[dir]
		if p == nil {
			p = &jsProject{dir: dir}
			dirs[dir] = p
			out = append(out, p)
		}
		var own struct {
			Name string    `json:"name"`
			Tags []string  `json:"tags"`
			Nx   nxProject `json:"nx"`
		}
		if json.Unmarshal(jsonc(t.Read(file)), &own) != nil {
			continue
		}
		p.names = append(p.names, own.Name, own.Nx.Name, path.Base(dir)) // the last is what Nx calls one without a name
		p.tags = append(p.tags, slices.Concat(own.Tags, own.Nx.Tags)...)
	}
	return out
}

// holder is the project that rel is in, the deepest of them.
func holder(projects []*jsProject, rel string) *jsProject {
	var in *jsProject
	for _, p := range projects {
		if (rel == p.dir || strings.HasPrefix(rel, p.dir+"/")) && (in == nil || len(p.dir) > len(in.dir)) {
			in = p
		}
	}
	return in
}

// use records that p uses rel, a path from the top of the repository.
func (p *jsProject) use(t Tree, projects []*jsProject, rel string) {
	if rel == "." || strings.HasPrefix(rel, "../") || rel == ".." || strings.Contains(rel, "node_modules") || strings.HasPrefix(p.dir+"/", rel+"/") {
		return
	}
	if in := holder(projects, rel); in != nil {
		if in != p {
			p.uses = append(p.uses, in.dir)
		}
		return
	}
	if len(t.Glob(rel, "*")) > 0 {
		p.files = append(p.files, rel+"/**")
		return
	}
	if t.Exists(rel) {
		p.files = append(p.files, rel)
	}
	if !strings.ContainsAny(rel, `*?[\`) {
		p.files = append(p.files, t.Glob(path.Dir(rel), path.Base(rel)+".*")...) // an import leaves the ending out
	}
}

var (
	jsSource = regexp.MustCompile(`\.([cm]?[jt]sx?|vue|svelte|astro)$|^tsconfig[^/]*\.json$`)
	jsQuoted = regexp.MustCompile("[\"'`]([^\"'`\\s]+)[\"'`]")
)

// readImports reads every string in the source of p that is a path or a name from paths in
// tsconfig.json, an import or not.
func readImports(t Tree, root string, p *jsProject, projects []*jsProject) {
	aliases := map[string][]string{}
	for _, f := range []string{join(root, "tsconfig.base.json"), join(root, "tsconfig.json"), join(p.dir, "tsconfig.json")} {
		var ts struct {
			Options struct {
				Base  string              `json:"baseUrl"`
				Paths map[string][]string `json:"paths"`
			} `json:"compilerOptions"`
		}
		if json.Unmarshal(jsonc(t.Read(f)), &ts) != nil {
			continue
		}
		for name, to := range ts.Options.Paths {
			for _, at := range to {
				aliases[name] = append(aliases[name], path.Join(path.Dir(f), ts.Options.Base, at))
			}
		}
	}
	words := map[string]bool{} // each with the folder it is relative to
	_ = filepath.WalkDir(t.abs(p.dir), func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(t.Root, file)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != p.dir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "dist" || holder(projects, rel) != p) {
				return fs.SkipDir
			}
			return nil
		}
		if !jsSource.MatchString(d.Name()) {
			return nil
		}
		for _, m := range jsQuoted.FindAllStringSubmatch(t.Read(rel), -1) {
			if strings.HasPrefix(m[1], ".") {
				words[path.Join(path.Dir(rel), m[1])] = true
				continue
			}
			for name, to := range aliases {
				before, after, star := strings.Cut(name, "*")
				if m[1] != name && (!star || len(m[1]) < len(before)+len(after) || !strings.HasPrefix(m[1], before) || !strings.HasSuffix(m[1], after)) {
					continue
				}
				for _, at := range to {
					if star {
						at = strings.Replace(at, "*", strings.TrimSuffix(strings.TrimPrefix(m[1], before), after), 1)
					}
					words[path.Clean(at)] = true
				}
			}
		}
		return nil
	})
	for rel := range words {
		if holder(projects, rel) != p {
			p.use(t, projects, rel)
		}
	}
}

// readTurbo adds the tasks of one package that wait for those of another, and the files
// that Turborepo counts as part of every package.
func readTurbo(t Tree, root string, projects []*jsProject) {
	read := func(dir string) (turboFile, bool) {
		var f turboFile
		raw := t.Read(join(dir, "turbo.json")) + t.Read(join(dir, "turbo.jsonc"))
		return f, raw != "" && json.Unmarshal(jsonc(raw), &f) == nil
	}
	named := func(name string) *jsProject {
		i := slices.IndexFunc(projects, func(p *jsProject) bool { return name != "" && slices.Contains(p.names, name) })
		if i < 0 {
			return nil
		}
		return projects[i]
	}
	tasks := func(f turboFile, all []*jsProject, at string) {
		for _, group := range []map[string]turboTask{f.Tasks, f.Pipeline} {
			for name, task := range group {
				of := all
				if owner, _, one := strings.Cut(name, "#"); one {
					of = nil
					if p := named(owner); p != nil {
						of = []*jsProject{p}
					}
				}
				for _, p := range of {
					for _, d := range task.DependsOn {
						if other := named(strings.TrimPrefix(strings.SplitN(d, "#", 2)[0], "^")); strings.Contains(d, "#") && other != nil && other != p {
							p.uses = append(p.uses, other.dir)
						}
					}
					for _, in := range task.Inputs {
						if rest, ok := strings.CutPrefix(in, "$TURBO_ROOT$/"); ok {
							p.files = append(p.files, path.Join(root, rest))
						} else if strings.HasPrefix(in, "../") && at != root {
							p.files = append(p.files, path.Join(at, in))
						}
					}
				}
			}
		}
	}
	if f, ok := read(root); ok {
		for _, p := range projects {
			for _, name := range []string{"turbo.json", "turbo.jsonc", "package.json"} {
				if t.Exists(join(root, name)) {
					p.files = append(p.files, join(root, name))
				}
			}
			for _, g := range f.GlobalDependencies {
				if !strings.HasPrefix(g, "!") {
					p.files = append(p.files, path.Join(root, strings.TrimPrefix(g, "$TURBO_ROOT$/")))
				}
			}
		}
		tasks(f, projects, root)
	}
	for _, p := range projects {
		if f, ok := read(p.dir); ok {
			tasks(f, []*jsProject{p}, p.dir)
		}
	}
}

var nxInput = regexp.MustCompile(`"\{workspaceRoot\}/([^"]+)"`)

// readNx adds the projects that others name as ones they depend on, and the files of the
// workspace that are an input of theirs.
func readNx(t Tree, root string, projects []*jsProject) {
	nx := t.Read(join(root, "nx.json"))
	if nx == "" {
		return
	}
	inputs := func(p *jsProject, text string) {
		for _, m := range nxInput.FindAllStringSubmatch(text, -1) {
			if m[1] != "**/*" { // every file: such a job is no package's
				p.files = append(p.files, path.Join(root, m[1]))
			}
		}
	}
	for _, p := range projects {
		p.files = append(p.files, join(root, "nx.json"))
		inputs(p, string(jsonc(nx)))
		var own nxProject
		var pkg struct {
			Nx nxProject `json:"nx"`
		}
		raw := t.Read(join(p.dir, "project.json"))
		_ = json.Unmarshal(jsonc(raw), &own)
		inputs(p, string(jsonc(raw)))
		raw = t.Read(join(p.dir, "package.json"))
		_ = json.Unmarshal([]byte(raw), &pkg)
		inputs(p, raw)
		wants := slices.Concat(own.ImplicitDeps, pkg.Nx.ImplicitDeps)
		for _, targets := range []json.RawMessage{own.Targets, pkg.Nx.Targets} {
			var each map[string]struct {
				DependsOn []json.RawMessage `json:"dependsOn"`
			}
			_ = json.Unmarshal(targets, &each)
			for _, target := range each {
				for _, d := range target.DependsOn {
					var list struct{ Projects []string }
					var one struct{ Projects string }
					if json.Unmarshal(d, &list) == nil {
						wants = append(wants, list.Projects...)
					} else if json.Unmarshal(d, &one) == nil && one.Projects != "self" && one.Projects != "dependencies" {
						wants = append(wants, one.Projects)
					}
				}
			}
		}
		for _, want := range wants {
			for _, other := range projects {
				if other != p && other.is(root, want) {
					p.uses = append(p.uses, other.dir)
				}
			}
		}
	}
}

// is reports whether want, a name, a tag, a folder or a pattern, means p.
func (p *jsProject) is(root, want string) bool {
	if tag, ok := strings.CutPrefix(want, "tag:"); ok {
		return slices.ContainsFunc(p.tags, func(s string) bool { m, _ := path.Match(tag, s); return m })
	}
	if want == "*" {
		return true
	}
	at := below(root, p.dir)
	return matchFolder(strings.Split(want, "/"), strings.Split(at, "/")) ||
		slices.ContainsFunc(p.names, func(s string) bool { m, _ := path.Match(want, s); return m && s != "" })
}

// jsonc takes the comments and the commas before a closing bracket out of a JSON file, which
// tsconfig.json, turbo.json and nx.json may have.
func jsonc(text string) []byte {
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '"':
			end := i + 1
			for end < len(text) && text[end] != '"' {
				if text[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end, len(text)-1)
			out = append(out, text[i:end+1]...)
			i = end
		case strings.HasPrefix(text[i:], "//"):
			for i+1 < len(text) && text[i+1] != '\n' {
				i++
			}
		case strings.HasPrefix(text[i:], "/*"):
			_, rest, _ := strings.Cut(text[i+2:], "*/")
			i = len(text) - len(rest) - 1
		case c == '}' || c == ']':
			at := len(out)
			for at > 0 && strings.IndexByte(" \t\r\n", out[at-1]) >= 0 {
				at--
			}
			if at > 0 && out[at-1] == ',' {
				out = out[:at-1]
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}
