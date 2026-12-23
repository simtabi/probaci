// Package output decides how results are printed. local-ci never prompts and never
// pages; colour appears only when stdout is a terminal NO_COLOR is unset
// and TERM is not dumb.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Printer writes either one JSON document or plain text.
type Printer struct {
	Out   io.Writer
	Err   io.Writer
	JSON  bool
	Color bool
}

// New builds a printer for the process streams.
func New(jsonMode bool) *Printer {
	return &Printer{Out: os.Stdout, Err: os.Stderr, JSON: jsonMode, Color: !jsonMode && colour(os.Getenv, IsTerminal(os.Stdout))}
}

// colour says whether the terminal shows colours and the person wants them.
func colour(getenv func(string) string, tty bool) bool {
	return tty && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"
}

// IsTerminal reports whether f is a character device. It avoids a dependency on
// x/term; a pipe, file or socket is never a terminal.
func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// Emit prints v as JSON in JSON mode, otherwise calls text.
func (p *Printer) Emit(v any, text func(w io.Writer)) error {
	if p.JSON {
		enc := json.NewEncoder(p.Out)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(v)
	}
	text(p.Out)
	return nil
}

// Paint wraps s in an ANSI colour when colour is on.
func (p *Printer) Paint(code, s string) string {
	if !p.Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// Errorf writes a diagnostic to stderr; it never mixes into JSON on stdout.
func (p *Printer) Errorf(format string, args ...any) {
	fmt.Fprintf(p.Err, format+"\n", args...)
}
