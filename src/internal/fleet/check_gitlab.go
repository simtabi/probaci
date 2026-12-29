package fleet

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/report"
)

const (
	gitLabFile = ".gitlab-ci.yml"

	// GitLab's own limits.
	maxIncludes = 150
	maxExtends  = 11
	maxMatrix   = 200

	maxValues = 20000 // that references may add to one job, which a loop of them would not end
)

// Check reads the workflows and the GitLab pipeline of the project at root, each with the
// pools that serve such a server.
func (s *Setup) Check(root string) (*Report, error) {
	out, err := CheckWorkflows(root, s.PoolsOn("github", "gitea", "forgejo"))
	if err != nil && !errors.Is(err, ErrNoWorkflows) {
		return nil, err
	}
	own, err := CheckGitLab(root, s.PoolsOn("gitlab"))
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = own
	} else {
		out.Files, out.Jobs, out.Findings = out.Files+own.Files, out.Jobs+own.Jobs, append(out.Findings, own.Findings...)
	}
	if out.Files == 0 {
		return nil, exitcode.New(exitcode.Usage, "%s has %w in .github/workflows, .gitea/workflows or .forgejo/workflows, and no %s", root, ErrNoWorkflows, gitLabFile)
	}
	return out, nil
}

// pipeline is a pipeline's file with everything of the project that it includes.
type pipeline struct {
	doc  map[string]any
	at   map[string]place // where each job was last written
	away []Finding        // what it takes from elsewhere
}

type place struct {
	file string
	line int
}

type gitLabReader struct {
	root  *os.Root
	pools []Pool
	seen  map[string]bool // files read, for the count
	out   *Report
}

// CheckGitLab reads .gitlab-ci.yml, the files of the project that it includes and those
// of its child pipelines. It reports what CheckWorkflows does.
func CheckGitLab(root string, pools []Pool) (*Report, error) {
	dir, err := os.OpenRoot(root) // so that no include leads out of the project
	if err != nil {
		return nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	defer func() { _ = dir.Close() }()
	r := &gitLabReader{root: dir, pools: pools, seen: map[string]bool{}, out: &Report{Findings: []Finding{}}}
	if _, err := dir.Lstat(gitLabFile); errors.Is(err, fs.ErrNotExist) {
		return r.out, nil
	}
	first, err := r.load([]string{gitLabFile})
	if err != nil {
		return nil, err
	}
	// Whether a fork's code can reach a child pipeline is decided by the job that starts it:
	// inside, $CI_PIPELINE_SOURCE is parent_pipeline.
	type child struct {
		*pipeline
		open bool
	}
	children, order := map[string]*child{}, []string{}
	var follow func(p *pipeline, open func(job map[string]any) bool) error
	follow = func(p *pipeline, open func(job map[string]any) bool) error {
		for _, name := range p.jobs() {
			job := p.job(name)
			trigger := asMap(job["trigger"])
			if trigger["include"] == nil {
				continue
			}
			files, away := r.included(trigger["include"])
			for _, a := range away {
				p.away = append(p.away, Finding{File: p.at[name].file, Line: p.at[name].line, Job: name, Kind: "called", Text: "it starts a pipeline from " + a + "; check there that it does not use a runner of your own"})
			}
			if len(files) == 0 {
				continue
			}
			key, reach := strings.Join(files, " "), open(job)
			c := children[key]
			if c != nil && (c.open || !reach) {
				continue
			}
			if c == nil {
				if len(children) >= maxIncludes {
					return exitcode.New(exitcode.ConfigError, "%s starts more than %d child pipelines", gitLabFile, maxIncludes)
				}
				loaded, err := r.load(files)
				if err != nil {
					return err
				}
				c = &child{pipeline: loaded}
				children[key], order = c, append(order, key)
			}
			c.open = reach
			c.away = slices.DeleteFunc(c.away, func(f Finding) bool { return f.Job != "include" }) // told again below
			if err := follow(c.pipeline, func(map[string]any) bool { return reach }); err != nil {
				return err
			}
		}
		return nil
	}
	if err := follow(first, first.open); err != nil {
		return nil, err
	}
	r.report(first, first.open)
	for _, key := range order {
		c := children[key]
		r.report(c.pipeline, func(map[string]any) bool { return c.open })
	}
	r.out.Files = len(r.seen)
	return r.out, nil
}

func (r *gitLabReader) report(p *pipeline, open func(job map[string]any) bool) {
	r.out.Findings = append(r.out.Findings, p.away...)
	for _, name := range p.jobs() {
		job, at := p.job(name), p.at[name]
		add := func(kind string, problem bool, text string) {
			r.out.Findings = append(r.out.Findings, Finding{File: at.file, Line: at.line, Job: name, Kind: kind, Problem: problem, Text: text})
		}
		if missing := p.missing(name); missing != "" {
			add("called", false, "it extends "+report.Plain(missing)+", which is not in this project; check there that it does not use a runner of your own")
		}
		if job["trigger"] != nil { // GitLab starts the other pipeline itself
			continue
		}
		own, waits := false, []string{}
		for _, tags := range p.tags(job) {
			switch {
			case tags.unknown:
				own = true
			case len(tags.all) == 0: // GitLab's own runners take it, and so does a pool without labels
				own = own || slices.ContainsFunc(r.pools, func(pool Pool) bool { return len(pool.Labels) == 0 })
			case !slices.ContainsFunc(tags.all, func(t string) bool { return strings.HasPrefix(t, "saas-") }): // the machines gitlab.com lends
				own = true
				if len(r.pools) > 0 && !slices.ContainsFunc(r.pools, func(pool Pool) bool { return pool.hasTags(tags.all) }) {
					waits = append(waits, strings.Join(tags.all, ", "))
				}
			}
		}
		if !own {
			continue
		}
		r.out.Jobs++
		if open(job) {
			add("fork", false, "a member who starts a pipeline for a fork's merge request in this project runs the fork's code on this runner; add the rule that `probaci runners snippet` prints")
		}
		slices.Sort(waits)
		for _, w := range slices.Compact(waits) {
			add("labels", true, "no pool has all of its tags ("+report.Plain(w)+"), so it would wait")
		}
		if job["timeout"] == nil {
			add("timeout", false, "it has no timeout, so it can hold a runner for as long as the project allows, an hour unless somebody changed that")
		}
	}
}

// hasTags is takes for GitLab, which tells capitals apart in tags.
func (p Pool) hasTags(tags []string) bool {
	return !slices.ContainsFunc(tags, func(t string) bool { return !slices.Contains(p.Labels, t) })
}

// ---------- reading ----------

// load reads the files, each after what it includes, so that the later one wins.
func (r *gitLabReader) load(files []string) (*pipeline, error) {
	p := &pipeline{doc: map[string]any{}, at: map[string]place{}}
	read := map[string]bool{}
	var add func(file string) error
	add = func(file string) error {
		if read[file] {
			return nil
		}
		read[file], r.seen[file] = true, true
		if len(read) > maxIncludes {
			return exitcode.New(exitcode.ConfigError, "%s includes more than %d files", files[0], maxIncludes)
		}
		raw, err := r.root.ReadFile(file)
		if err != nil {
			return exitcode.New(exitcode.ConfigError, "%s: %v", file, err)
		}
		doc, lines, err := decodeGitLab(raw)
		if err != nil {
			return exitcode.New(exitcode.ConfigError, "%s: %v", file, err)
		}
		inner, away := r.included(doc["include"])
		for _, a := range away {
			p.away = append(p.away, Finding{File: file, Line: lines["include"], Job: "include", Kind: "called", Text: "it includes " + a + "; check there that it does not use a runner of your own"})
		}
		for _, f := range inner {
			if err := add(f); err != nil {
				return err
			}
		}
		delete(doc, "include")
		p.doc = merged(p.doc, doc)
		for name, line := range lines {
			p.at[name] = place{file, line}
		}
		return nil
	}
	for _, f := range files {
		if err := add(f); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// decodeGitLab reads a file, or its second part when the first describes its inputs, and
// says on which line each name begins.
func decodeGitLab(raw []byte) (map[string]any, map[string]int, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var node yaml.Node
		if err := dec.Decode(&node); errors.Is(err, io.EOF) {
			return map[string]any{}, map[string]int{}, nil
		} else if err != nil {
			return nil, nil, err
		}
		references(&node)
		doc, lines := map[string]any{}, map[string]int{}
		if err := node.Decode(&doc); err != nil {
			return nil, nil, err
		}
		if doc["spec"] != nil {
			continue
		}
		if len(node.Content) == 1 && node.Content[0].Kind == yaml.MappingNode {
			for i, n := range node.Content[0].Content {
				if i%2 == 0 {
					lines[n.Value] = n.Line
				}
			}
		}
		return doc, lines, nil
	}
}

const reference = "!reference"

// references makes a !reference [job, key] a mapping, as decoding would lose what it is.
func references(n *yaml.Node) {
	for _, c := range n.Content {
		references(c)
	}
	if n.Kind == yaml.SequenceNode && n.Tag == reference {
		path := *n
		path.Tag, path.Anchor = "!!seq", ""
		n.Kind, n.Tag, n.Style = yaml.MappingNode, "!!map", 0
		n.Content = []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: reference}, &path}
	}
}

// included says which files of the project an include names, and describes the others.
func (r *gitLabReader) included(v any) (files, away []string) {
	list, ok := v.([]any)
	if !ok && v != nil {
		list = []any{v}
	}
	for _, item := range list {
		m := asMap(item)
		name, _ := item.(string)
		if local, ok := m["local"].(string); ok {
			name = local
		}
		if name == "" || strings.Contains(name, "://") {
			away = append(away, elsewhere(name, m))
			continue
		}
		name = path.Clean(strings.TrimLeft(name, "/"))
		var found []string
		switch {
		case strings.Contains(name, "$"): // a variable, or an input of the file
		case strings.Contains(name, "*"):
			found = r.matching(name)
		default:
			if fi, err := r.root.Stat(name); err == nil && fi.Mode().IsRegular() {
				found = []string{name}
			}
		}
		if len(found) == 0 {
			away = append(away, report.Plain(name)+", which was not found in this project")
		}
		files = append(files, found...)
	}
	return files, away
}

func elsewhere(name string, m map[string]any) string {
	for _, key := range []string{"remote", "project", "template", "component", "artifact"} {
		if v, ok := m[key].(string); ok {
			name = key + " " + v
			break
		}
	}
	return report.Plain(cmp.Or(name, "somewhere")) + ", which is not in this project"
}

// matching lists the files that a path with a * names.
func (r *gitLabReader) matching(pattern string) []string {
	from, _, _ := strings.Cut(pattern, "*")
	var out []string
	_ = fs.WalkDir(r.root.FS(), path.Dir(from+"x"), func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil // nothing to read there, and no reason to stop
		case d.IsDir() && d.Name() == ".git":
			return fs.SkipDir
		case d.Type().IsRegular() && guard.GlobMatch(pattern, p):
			out = append(out, p)
		}
		if len(out) > maxIncludes {
			return fs.SkipAll
		}
		return nil
	})
	return out
}

// ---------- what a job comes to ----------

// noJobs are the names at the top of a file that are not jobs.
var noJobs = []string{"default", "include", "stages", "variables", "workflow", "image", "services", "cache", "before_script", "after_script", "types", "spec"}

func (p *pipeline) jobs() []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(p.doc)), func(name string) bool {
		return strings.HasPrefix(name, ".") || slices.Contains(noJobs, name) || asMap(p.doc[name]) == nil
	})
}

// job is the job with what it extends, what references name, and the defaults.
func (p *pipeline) job(name string) map[string]any {
	left := maxValues
	out := asMap(p.resolved(p.extended(name, maxExtends), maxExtends, &left))
	for key, v := range asMap(p.doc["default"]) {
		if _, has := out[key]; !has && inherits(out["inherit"], key) {
			out[key] = p.resolved(v, maxExtends, &left)
		}
	}
	return out
}

func inherits(v any, key string) bool {
	switch d := asMap(v)["default"].(type) {
	case bool:
		return d
	case []any:
		return slices.Contains(d, any(key))
	}
	return true
}

func (p *pipeline) extended(name string, depth int) map[string]any {
	own := asMap(p.doc[name])
	out := map[string]any{}
	if depth > 0 {
		for _, base := range texts(own["extends"]) {
			out = merged(out, p.extended(base, depth-1))
		}
	}
	return merged(out, own)
}

// missing is the first name in what a job extends that no file has.
func (p *pipeline) missing(name string) string {
	todo, seen := texts(asMap(p.doc[name])["extends"]), map[string]bool{}
	for len(todo) > 0 {
		base := todo[0]
		todo = todo[1:]
		if seen[base] {
			continue
		}
		seen[base] = true
		if p.doc[base] == nil {
			return base
		}
		todo = append(todo, texts(asMap(p.doc[base])["extends"])...)
	}
	return ""
}

// resolved puts what references name in their place, and lists in lists flat. left bounds
// the values this may give.
func (p *pipeline) resolved(v any, depth int, left *int) any {
	if *left--; *left < 0 {
		return nil
	}
	switch t := v.(type) {
	case []any:
		out := []any{}
		for _, item := range t {
			got := p.resolved(item, depth, left)
			if inner, ok := got.([]any); ok {
				out = append(out, inner...)
				continue
			}
			out = append(out, got)
		}
		return out
	case map[string]any:
		if at, ok := t[reference]; ok {
			keys := texts(at)
			if depth == 0 || len(keys) < 2 {
				return nil
			}
			var found any = p.extended(keys[0], maxExtends)
			for _, k := range keys[1:] {
				found = asMap(found)[k]
			}
			return p.resolved(found, depth-1, left)
		}
		out := map[string]any{}
		for k, item := range t {
			out[k] = p.resolved(item, depth, left)
		}
		return out
	}
	return v
}

// merged is a with b over it: mappings are merged and everything else is replaced.
func merged(a, b map[string]any) map[string]any {
	out := maps.Clone(a)
	for k, v := range b {
		if x, y := asMap(out[k]), asMap(v); x != nil && y != nil && x[reference] == nil && y[reference] == nil {
			v = merged(x, y)
		}
		out[k] = v
	}
	return out
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// texts is a value that may be one or a list of them.
func texts(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		var out []string
		for _, item := range t {
			out = append(out, texts(item)...)
		}
		return out
	case map[string]any:
		return nil
	}
	return []string{fmt.Sprint(v)}
}

// ---------- tags ----------

type tagSet struct {
	all     []string
	unknown bool // one of them holds something that the files do not say
}

var variableRe = regexp.MustCompile(`\$(?:\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*))`)

// tags are the tags of the job, once for each entry of its matrix.
func (p *pipeline) tags(job map[string]any) []tagSet {
	written := texts(job["tags"])
	base := map[string]string{}
	for _, vars := range []any{p.doc["variables"], job["variables"]} {
		for k, v := range asMap(vars) {
			if m := asMap(v); m != nil {
				v = m["value"]
			}
			base[k] = fmt.Sprint(v)
		}
	}
	var out []tagSet
	for _, entry := range matrix(asMap(job["parallel"])["matrix"]) {
		var set tagSet
		for _, tag := range written {
			for range 3 { // a variable may hold another
				tag = variableRe.ReplaceAllStringFunc(tag, func(v string) string {
					name := strings.Trim(v, "${}")
					if value, ok := entry[name]; ok {
						return value
					}
					if value, ok := base[name]; ok {
						return value
					}
					return v
				})
			}
			set.all = append(set.all, tag)
			set.unknown = set.unknown || strings.Contains(tag, "$")
		}
		out = append(out, set)
	}
	return out
}

// matrix is every combination of values; one empty one where there is no matrix.
func matrix(v any) []map[string]string {
	var out []map[string]string
	list, _ := v.([]any)
	for _, item := range list {
		some := []map[string]string{{}}
		for name, values := range asMap(item) {
			var next []map[string]string
			for _, value := range texts(values) {
				for _, have := range some {
					if len(next) < maxMatrix {
						one := maps.Clone(have)
						one[name] = value
						next = append(next, one)
					}
				}
			}
			some = next
		}
		if out = append(out, some...); len(out) >= maxMatrix {
			break
		}
	}
	if len(out) == 0 {
		return []map[string]string{{}}
	}
	return out
}

// ---------- forks ----------

// open says whether the job can run in the pipeline of a fork's merge request. It knows
// the usual conditions, and takes any other for one that lets it in.
func (p *pipeline) open(job map[string]any) bool {
	workflow := asMap(p.doc["workflow"])["rules"]
	left := maxValues
	if workflow != nil && !reachable(p.resolved(workflow, maxExtends, &left)) {
		return false
	}
	if job["rules"] != nil {
		return reachable(job["rules"])
	}
	refs := func(key string) ([]string, bool) {
		if m := asMap(job[key]); m != nil {
			return texts(m["refs"]), m["refs"] != nil
		}
		return texts(job[key]), job[key] != nil
	}
	if job["only"] != nil {
		only, given := refs("only")
		return !given || slices.Contains(only, "merge_requests")
	}
	// Without rules and only, a job is for branches and tags, unless the pipeline has rules.
	except, _ := refs("except")
	return workflow != nil && !slices.Contains(except, "merge_requests")
}

// reachable goes through rules as GitLab does: the first that matches decides.
func reachable(rules any) bool {
	list, _ := rules.([]any)
	for _, item := range list {
		rule := asMap(item)
		cond, _ := rule["if"].(string)
		if rule["when"] == "never" {
			if rule["changes"] == nil && rule["exists"] == nil && (cond == "" || matchesForks(cond)) {
				return false
			}
			continue
		}
		if cond == "" || !excludesForks(cond) {
			return true
		}
	}
	return false
}

const (
	glPull  = `$CI_PIPELINE_SOURCE == "merge_request_event"`
	glOther = `$CI_MERGE_REQUEST_SOURCE_PROJECT_ID != $CI_PROJECT_ID`
)

// parts cuts a condition at op, and says nothing of one with a pattern that could be cut
// in the middle.
func parts(cond, op string) []string {
	if hiddenOp.MatchString(cond) {
		return nil
	}
	return split(bare(strings.ReplaceAll(strings.Join(strings.Fields(cond), " "), `"`, "'")), op)
}

var hiddenOp = regexp.MustCompile(`~\s*/[^/]*(&&|\|\||['"()])`)

// matchesForks says whether cond is surely true for a fork's merge request.
func matchesForks(cond string) bool {
	return slices.ContainsFunc(parts(cond, "||"), func(some string) bool {
		return !slices.ContainsFunc(parts(some, "&&"), func(one string) bool {
			one = strings.ReplaceAll(bare(one), "'", `"`)
			return !slices.Contains([]string{glPull, glOther, "$CI_MERGE_REQUEST_ID", "$CI_MERGE_REQUEST_IID"}, one)
		})
	})
}

var (
	sourceRe = regexp.MustCompile(`^\$CI_PIPELINE_SOURCE (==|!=) "([^"]*)"$`)
	// GitLab sets neither of the two for a merge request.
	branchRe = regexp.MustCompile(`^\$CI_COMMIT_(BRANCH|TAG)( == ("[^"]+"|\$CI_DEFAULT_BRANCH)| =~ /.*)?$`)
)

// excludesForks says whether cond is surely false for a fork's merge request.
func excludesForks(cond string) bool {
	either := parts(cond, "||")
	return len(either) > 0 && !slices.ContainsFunc(either, func(some string) bool {
		return !slices.ContainsFunc(parts(some, "&&"), func(one string) bool {
			one = strings.ReplaceAll(bare(one), "'", `"`)
			if m := sourceRe.FindStringSubmatch(one); m != nil {
				return (m[1] == "==") != (m[2] == "merge_request_event")
			}
			return branchRe.MatchString(one) || one == "$CI_MERGE_REQUEST_SOURCE_PROJECT_ID == $CI_PROJECT_ID" || one == "$CI_PROJECT_ID == $CI_MERGE_REQUEST_SOURCE_PROJECT_ID"
		})
	})
}
