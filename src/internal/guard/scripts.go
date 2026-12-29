package guard

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/report"
)

// A command is what a job runs, or what a script or a target it calls runs in turn.
type command struct {
	text string
	dir  string // where it runs, from the project's root
	from string // the job it belongs to
}

var (
	// shellFile is a script whose lines are commands. Programs in other languages are left
	// out: a job that runs one may well be testing it.
	shellFile = regexp.MustCompile(`(?:\.(?:sh|bash|zsh|ksh|ps1|bat|cmd))$`)
	shebang   = regexp.MustCompile(`^#!.*\b(?:ba|z|k|da)?sh\b`)
	words     = regexp.MustCompile("[^\\s;&|()<>\"'`$=]+")
	// calls of a target or a script that a file of the project holds.
	makeCall     = regexp.MustCompile(`(?:^|[\s;&|(])(?:g?make|just)((?:\s+[^\s;&|()]+)*)`)
	packageCall  = regexp.MustCompile(`(?:^|[\s;&|(])(?:npm|pnpm|yarn|bun)\s+(?:run\s+|run-script\s+)?((?:-{1,2}[\w-]+\s+)*)([\w:.-]+)`)
	composerCall = regexp.MustCompile(`(?:^|[\s;&|(])composer\s+(?:run-script\s+|run\s+)?((?:-{1,2}[\w-]+\s+)*)([\w:.-]+)`)
	// a tool that reads a script to check it, and does not run it.
	readsScripts = regexp.MustCompile(`(?:^|[;&|(\n])\s*(?:shellcheck|shfmt)\s[^;&|()\n\x60]*`)
	goesTo       = regexp.MustCompile(`^\s*cd\s+["']?([\w./-]+)["']?\s*(?:&&|;|\n)`)
	// letsPass is a line that makes a failure count as a pass, or ends before the rest.
	letsPass = regexp.MustCompile(`\|\|\s*(?:true|:|exit\s+0|return\s+0|echo\b)|^\s*(?:exit|return)\s+0\b|^\s*set\s+\+(?:e|o\s+pipefail)\b|\$ErrorActionPreference\s*=\s*["']?(?:Silently)?Continue`)
)

// deep is how far a script is followed into others that it calls.
const deep = 5

// scriptsWeakened compares the scripts that jobs call with what they were: shell scripts,
// targets of a Makefile, and the scripts of package.json and composer.json. A line that is
// gone or different is reported, as a job's command is, and a new one when it lets a
// failure pass. What only adds a check is not.
func scriptsWeakened(in Input, base string, status map[string]string) []report.Violation {
	cfg := in.Config
	if raw, ok := configAt(in.Root, base); ok {
		if c := lenient(raw); c != nil {
			cfg = c
		}
	}
	var todo []command
	for _, j := range cfg.Jobs {
		todo = append(todo, command{j.Run, j.Dir, j.Name})
	}
	var v []report.Violation
	seen := map[string]bool{}
	for step := 0; step < deep && len(todo) > 0; step++ {
		var next []command
		for _, c := range todo {
			for _, s := range calledBy(in, base, c) {
				if id := s.file + "\x00" + s.part; seen[id] {
					continue
				} else {
					seen[id] = true
				}
				next = append(next, command{s.before, s.dir, c.from})
				if st := status[s.file]; st == "" || st == "D" {
					continue // a job whose script is gone fails by itself
				}
				if m := weakerScript(s); m != "" {
					v = append(v, report.Violation{Rule: RuleScriptWeakened, File: s.file, Message: fmt.Sprintf("%s, which job %s runs: %s", s.name(), c.from, m)})
				}
			}
		}
		todo = next
	}
	slices.SortFunc(v, func(a, b report.Violation) int { return strings.Compare(a.File+a.Message, b.File+b.Message) })
	return v
}

// A script is one that a command calls, as it was and as it is.
type script struct {
	file, part, dir string // part is the target or the entry; empty for a whole file
	before, after   string
	entry           bool // one command, as package.json holds it
}

func (s script) name() string {
	if s.part == "" {
		return "the script"
	}
	return s.part
}

func calledBy(in Input, base string, c command) []script {
	var out []script
	show := func(f string) (was, now string, ok bool) {
		if was, ok = gitx.Show(in.Root, base, f); ok {
			now = content(in, f)
		}
		return was, now, ok
	}
	dir := path.Clean(c.dir)
	if m := goesTo.FindStringSubmatch(c.text); m != nil {
		dir = path.Join(dir, m[1])
	}
	for _, w := range words.FindAllString(readsScripts.ReplaceAllString(c.text, ";"), -1) {
		f := path.Join(dir, w)
		if strings.HasPrefix(w, "/") || strings.HasPrefix(f, "..") || !strings.Contains(w, "/") && !shellFile.MatchString(w) || strings.ContainsAny(w, "*?{") {
			continue
		}
		if ext := path.Ext(f); ext != "" && !shellFile.MatchString(f) {
			continue
		}
		if was, now, ok := show(f); ok && (shellFile.MatchString(f) || shebang.MatchString(was)) {
			out = append(out, script{file: f, dir: dir, before: was, after: now})
		}
	}
	for _, m := range makeCall.FindAllStringSubmatch(c.text, -1) {
		at, targets := dir, []string{}
		args := strings.Fields(m[1])
		for i := 0; i < len(args); i++ {
			switch a := args[i]; {
			case a == "-C" && i+1 < len(args):
				i++
				at = path.Join(dir, args[i])
			case !strings.HasPrefix(a, "-") && !strings.Contains(a, "="):
				targets = append(targets, a)
			}
		}
		for _, name := range []string{"GNUmakefile", "makefile", "Makefile", "justfile", "Justfile"} {
			f := path.Join(at, name)
			was, now, ok := show(f)
			if !ok {
				continue
			}
			for _, t := range orFirst(targets, was) {
				if old := recipe(was, t); old != "" {
					out = append(out, script{file: f, part: t, dir: at, before: old, after: recipe(now, t)})
				}
			}
			break
		}
	}
	for file, call := range map[string]*regexp.Regexp{"package.json": packageCall, "composer.json": composerCall} {
		for _, m := range call.FindAllStringSubmatch(c.text, -1) {
			f := path.Join(dir, file)
			was, now, ok := show(f)
			if !ok {
				continue
			}
			for _, name := range []string{"pre" + m[2], m[2], "post" + m[2]} {
				if old := entry(was, name); old != "" {
					out = append(out, script{file: f, part: name, dir: dir, before: old, after: entry(now, name), entry: true})
				}
			}
		}
	}
	return out
}

// weakerScript says how a script checks less than before, or nothing.
func weakerScript(s script) string {
	before, after := lines(s.before), lines(s.after)
	if s.entry && len(before) == 1 && len(after) == 1 && strings.HasPrefix(after[0], before[0]+" && ") {
		after = append(before, strings.Split(after[0][len(before[0])+4:], " && ")...) // another command behind the same one
	}
	left := slices.Clone(after)
	var gone []string
	for _, l := range before {
		if i := slices.Index(left, l); i >= 0 {
			left = slices.Delete(left, i, i+1)
		} else {
			gone = append(gone, l)
		}
	}
	if len(gone) > 0 {
		return fmt.Sprintf("%d line(s) changed or removed, the first: %s", len(gone), clip(gone[0], 80))
	}
	for _, l := range left {
		if letsPass.MatchString(l) {
			return "a line was added that lets a failure pass: " + clip(l, 80)
		}
	}
	return ""
}

// lines are the commands of a script, without comments and layout.
func lines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, "::") {
			out = append(out, l)
		}
	}
	return out
}

var target = regexp.MustCompile(`^@?([\w./-]+(?:\s+[\w./-]+)*)[^:=]*?::?(?:\s([^=]*)|)$`)

// orFirst is what make builds when it is given no target.
func orFirst(targets []string, makefile string) []string {
	if len(targets) > 0 {
		return targets
	}
	for _, l := range strings.Split(makefile, "\n") {
		if m := target.FindStringSubmatch(l); m != nil && !strings.HasPrefix(l, ".") {
			return strings.Fields(m[1])[:1]
		}
	}
	return nil
}

// recipe returns the lines of a target, with those of the targets it needs.
func recipe(makefile, name string) string { return recipeOf(makefile, name, map[string]bool{}) }

func recipeOf(makefile, name string, seen map[string]bool) string {
	if seen[name] {
		return ""
	}
	seen[name] = true
	var b strings.Builder
	in := false
	for _, l := range strings.Split(makefile, "\n") {
		if m := target.FindStringSubmatch(l); m != nil {
			in = slices.Contains(strings.Fields(m[1]), name)
			if in {
				for _, need := range strings.Fields(strings.Split(m[2], "#")[0]) {
					b.WriteString(recipeOf(makefile, need, seen))
				}
			}
			continue
		}
		if in && (strings.HasPrefix(l, "\t") || strings.HasPrefix(l, "  ")) {
			b.WriteString(l + "\n")
		} else if strings.TrimSpace(l) != "" {
			in = false
		}
	}
	return b.String()
}

// entry returns a script of package.json or composer.json.
func entry(raw, name string) string {
	var p struct {
		Scripts map[string]any `json:"scripts"`
	}
	if json.Unmarshal([]byte(raw), &p) != nil {
		return ""
	}
	switch s := p.Scripts[name].(type) {
	case string:
		return s
	case []any: // composer runs them one after the other
		var l []string
		for _, one := range s {
			l = append(l, fmt.Sprint(one))
		}
		return strings.Join(l, "\n")
	}
	return ""
}
