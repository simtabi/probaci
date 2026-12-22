package ghimport

import (
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// GitHub runs each step in a shell of its own: bash if there is one, else sh.
const pickShell = `step=$(command -v bash || command -v sh)`

// Steps hand values to later steps through files GitHub names in the environment.
// These lines create the files, and the two functions read them after a step.
const runnerFiles = `export RUNNER_TEMP="$(mktemp -d "${TMPDIR:-/tmp}/local-ci.XXXXXX")" RUNNER_OS=Linux
export GITHUB_ENV="$RUNNER_TEMP/env" GITHUB_PATH="$RUNNER_TEMP/path" GITHUB_OUTPUT="$RUNNER_TEMP/output" GITHUB_STEP_SUMMARY="$RUNNER_TEMP/summary"
touch "$GITHUB_ENV" "$GITHUB_PATH" "$GITHUB_OUTPUT" "$GITHUB_STEP_SUMMARY"
read_env() {
  while IFS= read -r line; do
    name=${line%%<<*}
    case "$name" in
      *=*) export "$line" ;;
      "$line") ;;
      *)
        end=${line#*<<} value=
        while IFS= read -r line && [ "$line" != "$end" ]; do
          value="$value${value:+
}$line"
        done
        export "$name=$value"
        ;;
    esac
  done <"$GITHUB_ENV"
  : >"$GITHUB_ENV"
}
read_path() {
  while IFS= read -r line; do PATH="$line:$PATH"; done <"$GITHUB_PATH"
  export PATH
  : >"$GITHUB_PATH"
}`

// jobScript joins the steps of a job whose directory is dir.
func jobScript(exports, cmds []string, dir string) string {
	lines := append([]string{"set -e", pickShell}, exports...)
	body := strings.Join(cmds, "\n")
	if !strings.Contains(body, "GITHUB_") && !strings.Contains(body, "RUNNER_") {
		return strings.Join(append(lines, cmds...), "\n")
	}
	lines = append(lines, `export GITHUB_WORKSPACE="$(cd `+toRoot(dir)+` && pwd)"`, runnerFiles)
	for _, c := range cmds {
		lines = append(lines, c)
		if strings.Contains(c, "GITHUB_ENV") {
			lines = append(lines, "read_env")
		}
		if strings.Contains(c, "GITHUB_PATH") {
			lines = append(lines, "read_path")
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

// quotedSecret reports whether a ${{ secrets.X }} stands between single quotes.
// GitHub fills it in before the shell runs; a shell variable there stays as text.
func quotedSecret(script string) bool {
	var quote byte
	for i := 0; i < len(script); i++ {
		c := script[i]
		switch {
		case quote == '\'' && c == '$':
			if at := secretRe.FindStringIndex(script[i:]); at != nil && at[0] == 0 {
				return true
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

// stepScript runs one step with its own directory, env and shell, stopping at the
// first failing command. lost is told about each part that had an expression.
func stepScript(s step, jobDir string, lost func(what string)) string {
	if quotedSecret(s.Run) {
		lost("a secret inside single quotes, where the shell does not fill it in (use double quotes); the command")
	}
	run := strings.TrimSpace(secretRe.ReplaceAllString(s.Run, "$${$1}"))
	if exprRe.MatchString(run) {
		lost("the command")
		run = exprRe.ReplaceAllString(run, "")
	}
	var b strings.Builder
	b.WriteString("(")
	if wd := s.WorkingDirectory; wd != "" {
		if exprRe.MatchString(wd) {
			lost("working-directory")
		}
		// GitHub takes this from the repository root, not from the job's directory.
		if !path.IsAbs(wd) {
			wd = path.Join(toRoot(jobDir), wd)
		}
		b.WriteString("cd " + shellValue(wd) + " && ")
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
	b.WriteString(`"$step" ` + flags + " -c " + quote(run) + ")")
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
		if name := secretRe.FindStringSubmatch(v[m[0]:m[1]]); name != nil {
			b.WriteString(`"${` + name[1] + `}"`)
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

// hasOtherExpr reports an expression that is not a plain secret.
func hasOtherExpr(v string) bool { return exprRe.MatchString(secretRe.ReplaceAllString(v, "")) }

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
