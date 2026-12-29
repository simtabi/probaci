package ghimport

import (
	"cmp"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// GitHub runs each step in a shell of its own: bash if there is one, else sh.
const pickShell = `pbc_step=$(command -v bash || command -v sh)`

// A step with timeout-minutes runs under timeout where the image has it. Without it
// the job's own timeout is the limit.
const findTimeout = `pbc_limit=$(command -v timeout || true)`

// Steps hand values to later steps through files GitHub names in the environment.
// runnerFiles creates the files, and the two functions of readFiles read them after
// every step but the last: a step may write to them through a script it starts.
const runnerFiles = `export RUNNER_TEMP="$(mktemp -d "${TMPDIR:-/tmp}/probaci.XXXXXX")"
trap 'rm -rf "$RUNNER_TEMP"' EXIT
export GITHUB_ENV="$RUNNER_TEMP/env" GITHUB_PATH="$RUNNER_TEMP/path" GITHUB_OUTPUT="$RUNNER_TEMP/output" GITHUB_STEP_SUMMARY="$RUNNER_TEMP/summary"
touch "$GITHUB_ENV" "$GITHUB_PATH" "$GITHUB_OUTPUT" "$GITHUB_STEP_SUMMARY"`

// Its own variables begin with pbc_, or a step that sets one called name would lose it.
// A name that no shell variable can have is said and left out.
const readFiles = `set_env() {
  case "$1" in
    ''|[0-9]*|*[!A-Za-z0-9_]*) echo "probaci: GITHUB_ENV: $1 cannot be set here" >&2 ;;
    *) export "$1=$2" ;;
  esac
}
read_env() {
  while IFS= read -r pbc_line || [ -n "$pbc_line" ]; do
    pbc_name=${pbc_line%%<<*}
    case "$pbc_name" in
      *=*) set_env "${pbc_line%%=*}" "${pbc_line#*=}" ;;
      "$pbc_line") ;;
      *)
        pbc_end=${pbc_line#*<<} pbc_value=
        while { IFS= read -r pbc_line || [ -n "$pbc_line" ]; } && [ "$pbc_line" != "$pbc_end" ]; do
          pbc_value="$pbc_value${pbc_value:+
}$pbc_line"
        done
        set_env "$pbc_name" "$pbc_value"
        ;;
    esac
  done <"$GITHUB_ENV"
  : >"$GITHUB_ENV"
}
read_path() {
  while IFS= read -r pbc_line || [ -n "$pbc_line" ]; do PATH="$pbc_line:$PATH"; done <"$GITHUB_PATH"
  export PATH
  : >"$GITHUB_PATH"
}`

// jobScript joins the steps of a job whose directory is dir, on a system runner.os names.
// The exports in late need the folders of the run.
func jobScript(exports, late, cmds []string, dir, system string) string {
	lines := append([]string{"set -e", pickShell}, exports...)
	body := strings.Join(cmds, "\n")
	if strings.Contains(body, "${pbc_limit:+") {
		lines = append(lines, findTimeout)
	}
	if !strings.Contains(body, "RUNNER_OS") {
		system = "Linux" // jobs that differ in nothing else are one job
	}
	lines = append(lines, `export GITHUB_WORKSPACE="$(cd `+toRoot(dir)+` && pwd)"`, "export RUNNER_OS="+system, runnerFiles)
	lines = append(lines, late...)
	if len(cmds) > 1 {
		lines = append(lines, readFiles)
	}
	for i, c := range cmds {
		lines = append(lines, c)
		if i < len(cmds)-1 {
			lines = append(lines, "read_env", "read_path")
		}
	}
	return strings.Join(lines, "\n")
}

// toRoot is the way from a job's directory back to the repository root.
func toRoot(dir string) string {
	d := path.Clean(filepath.ToSlash(dir))
	if dir == "" || d == "." {
		return "."
	}
	return strings.TrimSuffix(strings.Repeat("../", strings.Count(d, "/")+1), "/")
}

// shellRe is an expression that the script has a variable for: a secret, or a folder that is
// known only when the job runs.
var shellRe = regexp.MustCompile(`\$\{\{\s*(?:secrets\.([A-Za-z0-9_]+)|(github\.workspace|runner\.temp))\s*\}\}`)

// variable names the variable for an expression that shellRe matches.
func variable(expression string) string {
	m := shellRe.FindStringSubmatch(expression)
	if m[2] != "" {
		return map[string]string{"github.workspace": "GITHUB_WORKSPACE", "runner.temp": "RUNNER_TEMP"}[m[2]]
	}
	return m[1]
}

// inWorkspace takes ${{ github.workspace }} off a folder, which begins there anyway.
func inWorkspace(dir string) string {
	if at := workspaceRe.FindString(dir); at != "" {
		return cmp.Or(dir[len(at):], ".")
	}
	return dir
}

var workspaceRe = regexp.MustCompile(`^\s*\$\{\{\s*github\.workspace\s*\}\}/*`)

// quotedSecret reports whether a ${{ secrets.X }} stands between single quotes.
// GitHub fills it in before the shell runs; a shell variable there stays as text.
func quotedSecret(script string) bool {
	var quote byte
	var docs []heredoc
	var inside []int  // open "$(...)": how many ( are open in each
	backtick := false // in a `...` that began inside double quotes
	for i := 0; i < len(script); i++ {
		c := script[i]
		switch {
		case quote == '\'' && c == '$':
			if at := shellRe.FindStringIndex(script[i:]); at != nil && at[0] == 0 {
				return true
			}
		case quote == 0 && c == '\n' && len(docs) > 0:
			for _, d := range docs {
				body, rest := d.split(script[i+1:])
				if d.quoted && shellRe.MatchString(body) {
					return true
				}
				i = len(script) - len(rest) - 1
			}
			docs = nil
		case quote == '"' && strings.HasPrefix(script[i:], "$(") && !strings.HasPrefix(script[i:], "$(("):
			inside, quote = append(inside, 0), 0 // quotes begin anew
			i++
		case quote == 0 && strings.HasPrefix(script[i:], "((") && arithmeticRe.MatchString(script[i:]):
			i += len(arithmeticRe.FindString(script[i:])) - 1 // where << shifts
		case quote == '"' && c == '`' && !backtick:
			backtick, quote = true, 0
		case quote == 0 && c == '`' && backtick:
			backtick, quote = false, '"'
		case quote == 0 && strings.HasPrefix(script[i:], "$'"): // where \' does not end it
			end := ansiRe.FindString(script[i:])
			if shellRe.MatchString(end) {
				return true
			}
			i += max(len(end), 1) - 1
		case quote == 0 && len(inside) > 0 && caseRe.MatchString(script[i:]) && (i == 0 || strings.ContainsRune(" \t\n;(", rune(script[i-1]))):
			// Its patterns end in a ) that has no (. What follows esac is read as usual.
			end := caseRe.FindString(script[i:])
			if quotedSecret(casePatternRe.ReplaceAllString(end[len("case"):], "$1")) {
				return true
			}
			i += len(end) - 1
		case quote == 0 && len(inside) > 0 && c == '(':
			inside[len(inside)-1]++
		case quote == 0 && len(inside) > 0 && c == ')':
			if n := len(inside) - 1; inside[n] > 0 {
				inside[n]--
			} else {
				inside, quote = inside[:n], '"'
			}
		case quote == 0 && strings.HasPrefix(script[i:], "<<<"):
			i += 2
		case quote == 0 && c == '<':
			if m := heredocRe.FindStringSubmatch(script[i:]); m != nil {
				docs = append(docs, heredoc{word: strings.Trim(m[1], `\'"`), quoted: strings.ContainsAny(m[1], `\'"`)})
				i += len(m[0]) - 1
			}
		case quote != 0 && c == quote:
			quote = 0
		case quote != '\'' && c == '\\':
			i++
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case quote == 0 && c == '#' && (i == 0 || strings.ContainsRune(" \t\n;", rune(script[i-1]))):
			for i < len(script) && script[i] != '\n' {
				i++
			}
		}
	}
	return false
}

// heredoc is a <<WORD. The shell fills in variables in its text unless WORD is quoted.
type heredoc struct {
	word   string
	quoted bool
}

var heredocRe = regexp.MustCompile(`^<<-?[ \t]*('[^'\n]+'|"[^"\n]+"|\\?[A-Za-z0-9_][A-Za-z0-9_.+-]*)`)

// arithmeticRe is ((...)) without a quote in it, ansiRe a $'...', caseRe a whole case,
// and casePatternRe the end of one of its patterns.
var (
	arithmeticRe  = regexp.MustCompile(`^\(\([^'"]*?\)\)`)
	ansiRe        = regexp.MustCompile(`^\$'(?:[^'\\]|\\.)*'?`)
	caseRe        = regexp.MustCompile(`(?s)^case\s.*?\sesac\b`)
	casePatternRe = regexp.MustCompile(`((?:\sin|;;)\s*[^()'"\s]+)\)`)
)

// split cuts s after the line that ends the heredoc.
func (h heredoc) split(s string) (body, rest string) {
	for at := 0; at < len(s); {
		line, _, more := strings.Cut(s[at:], "\n")
		end := at + len(line)
		if more {
			end++
		}
		if strings.TrimLeft(line, "\t") == h.word {
			return s[:at], s[end:]
		}
		at = end
	}
	return s, ""
}

// stepScript runs one step with its own directory, env and shell, stopping at the
// first failing command. lost is told about each part that had an expression.
func stepScript(s step, jobDir string, lost func(what string)) string {
	if quotedSecret(s.Run) {
		lost("a secret or a folder inside single quotes, where the shell does not fill it in (use double quotes); the command")
	}
	run := strings.TrimSpace(shellRe.ReplaceAllStringFunc(s.Run, func(e string) string { return "${" + variable(e) + "}" }))
	if exprRe.MatchString(run) {
		lost("the command")
		run = exprRe.ReplaceAllString(run, "")
	}
	var b strings.Builder
	b.WriteString("(")
	if wd := inWorkspace(s.WorkingDirectory); wd != "" {
		if hasOtherExpr(wd) {
			lost("working-directory")
		}
		// GitHub takes this from the repository root, not from the job's directory.
		if !path.IsAbs(wd) && (hasOtherExpr(wd) || !strings.HasPrefix(wd, "${{")) {
			wd = path.Join(toRoot(jobDir), wd)
		}
		b.WriteString("cd " + shellValue(wd) + " && ")
	}
	if s.action != "" {
		b.WriteString(`GITHUB_ACTION_PATH="$GITHUB_WORKSPACE"` + quote("/"+s.action) + " ")
	}
	for _, k := range sortedKeys(s.Env) {
		if hasOtherExpr(s.Env[k]) {
			lost("env " + k)
		}
		b.WriteString(k + "=" + shellValue(s.Env[k]) + " ")
	}
	flags := "-e"
	if s.Shell == "bash" {
		flags = "-eo pipefail"
	}
	minutes, err := strconv.ParseFloat(s.TimeoutMinutes, 64)
	limited := err == nil && minutes > 0
	if limited {
		fmt.Fprintf(&b, `${pbc_limit:+"$pbc_limit" %d} `, max(1, int(math.Round(minutes*60))))
	}
	b.WriteString(`"$pbc_step" ` + flags + " -c " + quote(run))
	if limited {
		b.WriteString(` || { code=$?; [ "$code" != 124 ] || echo "the step was stopped by timeout-minutes: ` + s.TimeoutMinutes + `"; exit "$code"; }`)
	}
	b.WriteString(")")
	if s.ContinueOnError == "true" {
		b.WriteString(` || echo "the step failed; continue-on-error is set"`)
	}
	return b.String()
}

// quote makes s one literal shell word.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// shellValue turns a workflow value into one shell word: a secret becomes its
// variable, any other expression becomes empty, and the rest is literal.
func shellValue(v string) string {
	var b strings.Builder
	last := 0
	for _, m := range exprRe.FindAllStringIndex(v, -1) {
		if m[0] > last {
			b.WriteString(quote(v[last:m[0]]))
		}
		if e := v[m[0]:m[1]]; shellRe.MatchString(e) {
			b.WriteString(`"${` + variable(e) + `}"`)
		}
		last = m[1]
	}
	if last < len(v) {
		b.WriteString(quote(v[last:]))
	}
	if b.Len() == 0 {
		return "''"
	}
	return b.String()
}

// hasOtherExpr reports an expression that is neither a plain secret nor a known folder.
func hasOtherExpr(v string) bool { return exprRe.MatchString(shellRe.ReplaceAllString(v, "")) }

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
