package ghimport

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// maxNested is how deep workflows and actions may call each other; GitHub allows 10.
	maxNested = 10
	// maxCalls is how many calls one import follows. Two calls in each file would
	// otherwise be a thousand at that depth.
	maxCalls = 500
	// maxFile is the largest called file that is read, in bytes.
	maxFile = 1 << 20
)

// calls is what all files of one import share.
type calls struct {
	count  int
	called map[string]bool // workflows whose jobs came with a caller's
}

// onlyCalled reports a workflow that nothing but other workflows starts.
func (w *workflowImport) onlyCalled() bool {
	events := eventsOf(child(w.top, "on"))
	return len(events) == 1 && events[0] == "workflow_call"
}

// input is what a workflow or an action says of one of its inputs.
type input struct {
	name, kind string
	preset     *yaml.Node
	required   bool
}

func inputsOf(n *yaml.Node) []input {
	var out []input
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		v := n.Content[i+1]
		out = append(out, input{strings.ToLower(n.Content[i].Value), value(v, "type"), child(v, "default"), value(v, "required") == "true"})
	}
	return out
}

// typed is v as an input of this type has it. Text with an expression stays text.
func (in input) typed(v any) any {
	text := asText(v)
	switch {
	case exprRe.MatchString(text):
	case in.kind == "boolean":
		return strings.EqualFold(text, "true")
	case in.kind == "number":
		n, _ := strconv.ParseFloat(text, 64)
		return n
	}
	return text
}

// localInputs are the inputs of a workflow that is imported by itself, as far as they are
// known: the defaults, for a workflow that is called or started by hand. When neither is
// what a local run stands for, the inputs for a start by hand are empty, as on GitHub.
func (w *workflowImport) localInputs() map[string]any {
	on, out := child(w.top, "on"), map[string]any{}
	called, byHand := child(on, "workflow_call"), inputsOf(child(child(on, "workflow_dispatch"), "inputs"))
	for _, in := range byHand {
		switch {
		case called != nil:
		case w.picture.event == "workflow_dispatch":
			v := in.typed("")
			if in.preset != nil {
				v = in.typed(scalar(in.preset))
			}
			out["inputs."+in.name], out["github.event.inputs."+in.name] = v, asText(v)
		case w.picture.event != "":
			out["inputs."+in.name], out["github.event.inputs."+in.name] = nil, nil
		}
	}
	for _, in := range inputsOf(child(called, "inputs")) {
		if in.preset != nil {
			out["inputs."+in.name] = in.typed(scalar(in.preset))
		}
	}
	return out
}

// readLocal reads the first of these files that is there. No link leads out of the project.
func readLocal(root string, names ...string) ([]byte, string, error) {
	in, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = in.Close() }()
	for _, name := range names {
		f, openErr := in.Open(filepath.FromSlash(name))
		if openErr != nil {
			err = openErr
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxFile+1))
		_ = f.Close()
		if err == nil && len(raw) > maxFile {
			err = errors.New("it is larger than 1 MB")
		}
		return raw, name, err
	}
	return nil, "", err
}

// follow says why one more call to name is not followed, or "".
func (c *calls) follow(chain []string, name string) string {
	switch {
	case slices.Contains(chain, name):
		return "it calls itself, which GitHub refuses"
	case len(chain) >= maxNested:
		return fmt.Sprintf("the calls are nested deeper than %d, which GitHub refuses", maxNested)
	case c.count >= maxCalls:
		return fmt.Sprintf("the workflows make more than %d calls", maxCalls)
	}
	c.count++
	return ""
}

// call imports the jobs of a workflow in this project in place of the job id, which calls
// it. node is that job with what is known written into it.
func (w *workflowImport) call(id, uses string, node *yaml.Node, label string, needs []string) {
	refused := func(why string) { w.lost(id, "", "reusable workflow call ("+uses+"): "+why) }
	file := path.Clean(strings.TrimPrefix(uses, "./"))
	if why := w.calls.follow(w.chain, file); why != "" {
		refused(why)
		return
	}
	raw, _, err := readLocal(w.root, file)
	if err != nil {
		refused("the file cannot be read, so its jobs are missing: " + err.Error())
		return
	}
	for _, k := range ignoredInJob(node) {
		w.lost(id, "", k+unused)
	}
	to := newWorkflow(w.res, w.root, w.prefix, file, labelled(file))
	to.calls, to.chain, to.title = w.calls, append(slices.Clone(w.chain), file), w.title
	to.base, to.outer = w.name(id, label), needs
	if !to.open(raw) {
		refused("it is no workflow")
		return
	}
	on := child(to.top, "on")
	if !slices.Contains(eventsOf(on), "workflow_call") {
		refused("it has no on: workflow_call, so GitHub refuses the call")
		return
	}
	called := child(on, "workflow_call")
	to.picture.event = w.picture.event
	to.picture.names = w.passed(id, uses, inputsOf(child(called, "inputs")), child(node, "with"))
	if value(node, "secrets") != "inherit" {
		w.passSecrets(id, uses, to, child(node, "secrets"))
	}
	if err := to.top.Decode(&to.from); err != nil {
		refused(err.Error())
		return
	}
	before := len(w.res.Jobs)
	to.jobs()
	w.decoded = true
	w.calls.called[file] = true
	for _, j := range w.res.Jobs[before:] {
		w.made[id] = append(w.made[id], j.Name)
	}
}

// passed are the inputs of a called workflow, as far as they are known.
func (w *workflowImport) passed(id, uses string, takes []input, with *yaml.Node) map[string]any {
	out, given := map[string]any{}, map[string]any{}
	if with != nil && with.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(with.Content); i += 2 {
			k := with.Content[i].Value
			given[strings.ToLower(k)] = scalar(with.Content[i+1])
			if !slices.ContainsFunc(takes, func(in input) bool { return in.name == strings.ToLower(k) }) {
				w.lost(id, "", "with: "+k+" is no input of "+uses)
			}
		}
	}
	for _, in := range takes {
		v, ok := given[in.name]
		switch {
		case ok:
		case in.preset != nil:
			v = w.picture.text(asText(scalar(in.preset)))
		case in.required:
			w.lost(id, "", "the input "+in.name+" of "+uses+" is required, and is not given")
			continue
		}
		out["inputs."+in.name] = in.typed(v)
	}
	return out
}

// passSecrets writes the caller's secrets into the called workflow in place of the names
// they have there. One that is not passed is empty, as on GitHub.
func (w *workflowImport) passSecrets(id, uses string, to *workflowImport, given *yaml.Node) {
	missing := map[string]bool{}
	eachText(to.top, func(n *yaml.Node) {
		n.Value = secretRe.ReplaceAllStringFunc(n.Value, func(whole string) string {
			name := secretRe.FindStringSubmatch(whole)[1]
			if strings.EqualFold(name, "GITHUB_TOKEN") {
				return whole
			}
			if given != nil && given.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(given.Content); i += 2 {
					if strings.EqualFold(given.Content[i].Value, name) {
						return given.Content[i+1].Value
					}
				}
			}
			missing[name] = true
			return ""
		})
	})
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		w.lost(id, "", "the secret "+name+" is not passed to "+uses+", so it is empty there, as on GitHub")
	}
}

// composite puts the steps of an action in this project in place of the step that uses it.
func (j *jobImport) composite(label string, s step) {
	refused := func(why string) { j.lost(label, "local action "+s.Uses+": "+why) }
	dir := path.Clean(strings.TrimPrefix(s.Uses, "./"))
	if why := j.calls.follow(j.actions, dir); why != "" {
		refused(why)
		return
	}
	raw, _, err := readLocal(j.root, path.Join(dir, "action.yml"), path.Join(dir, "action.yaml"))
	if err != nil {
		refused("it cannot be read; put its commands in the workflow: " + err.Error())
		return
	}
	var doc yaml.Node
	var action struct {
		Runs struct {
			Using string `yaml:"using"`
			Steps []step `yaml:"steps"`
		} `yaml:"runs"`
	}
	err = yaml.Unmarshal(raw, &doc)
	top := &doc
	if err == nil {
		top, err = resolved(&doc)
	}
	if err == nil && len(top.Content) > 0 {
		err = top.Decode(&action)
	}
	if err != nil || len(top.Content) == 0 {
		refused(fmt.Sprintf("it cannot be read: %v", err))
		return
	}
	if action.Runs.Using != "composite" {
		refused("it runs with " + action.Runs.Using + ", and only composite actions are imported; put a command that does the same in the workflow")
		return
	}
	if steps := child(child(top.Content[0], "runs"), "steps"); steps != nil {
		for i, st := range steps.Content {
			for _, k := range otherKeys(st, stepKeys) {
				refused(fmt.Sprintf("step %d: %s", i+1, k) + unused)
			}
		}
	}
	if s.ContinueOnError != "" && s.ContinueOnError != "false" {
		refused("continue-on-error" + unused + ": a failure in it fails the job")
	}
	if s.TimeoutMinutes != "" {
		refused("timeout-minutes" + unused)
	}
	in := scope{label: label, action: dir, env: s.Env, steps: map[string]bool{}, inputs: map[string]any{}}
	takes := inputsOf(child(top.Content[0], "inputs"))
	for _, i := range takes {
		if i.preset != nil {
			in.inputs["inputs."+i.name] = j.at().text(asText(scalar(i.preset)))
		} else {
			in.inputs["inputs."+i.name] = "" // GitHub only warns when a required one is missing
		}
	}
	for _, k := range slices.Sorted(maps.Keys(s.With)) {
		if !slices.ContainsFunc(takes, func(i input) bool { return i.name == strings.ToLower(k) }) {
			refused("with: " + k + " is no input of it")
			continue
		}
		v := fmt.Sprint(s.With[k])
		if s.With[k] == nil {
			v = ""
		}
		in.inputs["inputs."+strings.ToLower(k)] = v
	}
	outer, actions := j.scope, j.actions
	j.scope, j.actions = in, append(slices.Clone(actions), dir)
	j.run(action.Runs.Steps)
	j.scope, j.actions = outer, actions
}
