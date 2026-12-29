package runner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// toolCheck ends a job's script with 127 when the program it needs is missing.
func toolCheck(tool string) string {
	return fmt.Sprintf("command -v %s >/dev/null 2>&1 || { echo 'probaci: required tool %s is not installed in this environment' >&2; exit 127; }\n", tool, tool)
}

const (
	// afterEach leaves as sh does under set -e, and lastly with the status of the program
	// that ran last.
	afterEach = "if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n"
	// The mark makes Windows PowerShell read the file as UTF-8.
	scriptStart = "\ufeff$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n$global:LASTEXITCODE = 0\n"
)

// inPowerShell is how a job runs on a Windows without sh. PowerShell reads much of what
// sh does as something else, $NAME for one, so a job runs there only when every line is a
// program with plain words; any other is refused before a part of it ran. done removes
// the file that holds the script.
func inPowerShell(s Spec, env map[string]string) (cmd *exec.Cmd, done func(), err error) {
	shell := ""
	for _, name := range []string{"pwsh", "powershell"} {
		if found, err := exec.LookPath(name); err == nil {
			shell = found
			break
		}
	}
	if shell == "" {
		return nil, nil, errors.New("no sh and no PowerShell found; install Git for Windows, which brings sh")
	}
	dir := filepath.Join(s.Work, filepath.FromSlash(s.Subdir))
	text, err := powerShell(s.Script, func(name string) (string, error) { return program(name, dir, env["PATH"]) })
	if err != nil {
		return nil, nil, fmt.Errorf("this Windows has no sh, and PowerShell cannot run the job in its place: %w; install Git for Windows, which brings sh, or put the job in a container", err)
	}
	f, err := os.CreateTemp("", "probaci-*.ps1")
	if err != nil {
		return nil, nil, err
	}
	done = func() { _ = os.Remove(f.Name()) }
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err != nil {
		done()
		return nil, nil, err
	}
	// The policy is for this process only: many Windows refuse every script file, this one too.
	return exec.Command(shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", f.Name()), done, nil
}

// program finds what a name starts, among the folders of path, or from dir for one with a
// slash. It has to be of a kind that Windows itself starts: a script for sh would open a
// window that asks for a program.
func program(name, dir, path string) (string, error) {
	folders := filepath.SplitList(path)
	if strings.Contains(name, "/") {
		folders = []string{dir}
	}
	for _, folder := range folders {
		if !filepath.IsAbs(folder) {
			continue
		}
		found, err := exec.LookPath(filepath.Join(folder, filepath.FromSlash(name)))
		if err == nil && slices.Contains([]string{".exe", ".com", ".bat", ".cmd", ".ps1"}, strings.ToLower(filepath.Ext(found))) {
			return found, nil
		}
	}
	return "", fmt.Errorf("%s is not a program on this computer", name)
}

// notThere are names that Windows has too, for something else, or that start sh.
var notThere = []string{"find", "sort", "timeout", "more", "comp", "expand", "link", "sh", "bash", "dash", "zsh"}

// powerShell writes a script of sh in PowerShell, or says which line it cannot. It knows
// comments, set -e and -u, and programs with plain or quoted words, joined with &&.
// Between double quotes a variable of the environment is filled in.
func powerShell(script string, find func(name string) (string, error)) (string, error) {
	var out strings.Builder
	out.WriteString(scriptStart)
	strict := false
	for _, line := range strings.Split(strings.ReplaceAll(script, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		case line == "set -e" || line == "set -eu" || line == "set -e -u":
			strict = true
			continue
		}
		if f := strings.Fields(line); len(f) > 2 && line+"\n" == toolCheck(f[2]) {
			if _, err := find(f[2]); err != nil {
				return "", err
			}
			continue
		}
		commands, err := words(line)
		if err != nil {
			return "", fmt.Errorf("%w in: %s", err, line)
		}
		for i, c := range commands {
			if c[0].variable || slices.Contains(notThere, c[0].text) {
				return "", fmt.Errorf("%s means something else on Windows, in: %s", c[0].text, line)
			}
			found, err := find(c[0].text)
			if err != nil {
				return "", fmt.Errorf("%w, in: %s", err, line)
			}
			if i > 0 {
				out.WriteString("if ($LASTEXITCODE -eq 0) {\n")
			}
			out.WriteString("& " + single(found))
			for _, w := range c[1:] {
				out.WriteString(" " + w.text)
			}
			out.WriteString("\n")
		}
		if strict { // sh goes on when another than the last of a && b failed
			out.WriteString(afterEach)
		}
		out.WriteString(strings.Repeat("}\n", len(commands)-1))
	}
	out.WriteString("exit $LASTEXITCODE\n")
	return out.String(), nil
}

// single is s between the quotes in which PowerShell reads nothing.
func single(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// word is one word of a command: the first as it is, the others as PowerShell writes them.
type word struct {
	text     string
	variable bool
}

var (
	plainRe    = regexp.MustCompile(`^[A-Za-z0-9_./:=@,+-]+`)
	variableRe = regexp.MustCompile(`^\$(?:\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*))`)
	// What cmd.exe, which runs .cmd files, or Windows PowerShell would read in a word,
	// and the quotes of a printed page, which PowerShell takes for its own.
	notPlain = "\"%^&|<>`!\u2018\u2019\u201a\u201b\u201c\u201d\u201e"
)

// words cuts a line into commands and their words. Anything it does not know is an error.
func words(line string) ([][]word, error) {
	var out [][]word
	var command []word
	for line != "" {
		if rest, ok := strings.CutPrefix(line, "&&"); ok && len(command) > 0 {
			out, command, line = append(out, command), nil, strings.TrimLeft(rest, " \t")
			if line == "" {
				return nil, errors.New("nothing after &&")
			}
			continue
		}
		raw, quoted := "", ""
		w := word{}
		for line != "" && !strings.ContainsRune(" \t", rune(line[0])) {
			text, closed, rest := plainRe.FindString(line), false, ""
			switch line[0] {
			case '\'':
				text, rest, closed = strings.Cut(line[1:], "'")
			case '"':
				text, rest, closed = strings.Cut(line[1:], `"`)
			default:
				if text == "" {
					return nil, fmt.Errorf("%q is for sh", string([]rune(line)[0]))
				}
				rest, closed = line[len(text):], true
			}
			if !closed {
				return nil, errors.New("a quote is not closed")
			}
			double := line[0] == '"'
			line = rest
			for text != "" {
				if v := variableRe.FindStringSubmatch(text); double && v != nil {
					quoted, w.variable = quoted+"${env:"+v[1]+v[2]+"}", true
					text = text[len(v[0]):]
					continue
				}
				r := []rune(text)[0]
				if r < ' ' || strings.ContainsRune(notPlain, r) || double && (r == '$' || r == '\\') {
					return nil, fmt.Errorf("%q in quotes is for sh", string(r))
				}
				raw += string(r)
				if r == '$' {
					quoted += "`"
				}
				quoted += string(r)
				text = text[len(string(r)):]
			}
		}
		switch {
		case !w.variable && (raw == "" || strings.HasSuffix(raw, `\`)):
			return nil, errors.New("an empty word is lost in Windows PowerShell, and so is a \\ at the end of one")
		case len(command) == 0 && !w.variable:
			if strings.ContainsAny(raw, "= ") {
				return nil, errors.New("a variable is set")
			}
			w.text = raw
		case w.variable:
			w.text = `"` + quoted + `"`
		default:
			w.text = single(raw)
		}
		command = append(command, w)
		line = strings.TrimLeft(line, " \t")
	}
	return append(out, command), nil
}
