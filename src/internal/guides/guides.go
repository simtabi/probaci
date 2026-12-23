// Package guides holds the documentation in docs/, so that `local-ci docs` prints it
// without a network. The files are copies made by `make guides`; a test compares them.
package guides

import (
	"embed"
	"path"
	"strings"
)

//go:embed text
var files embed.FS

// Topics lists the guides by name: a file of docs/, without its folder and .md.
func Topics() []string {
	var out []string
	for _, dir := range []string{"text", "text/tools"} {
		entries, _ := files.ReadDir(dir)
		for _, e := range entries {
			if !e.IsDir() {
				out = append(out, strings.TrimSuffix(e.Name(), ".md"))
			}
		}
	}
	return out
}

// Read returns one guide.
func Read(topic string) (string, bool) {
	for _, dir := range []string{"text", "text/tools"} {
		if b, err := files.ReadFile(path.Join(dir, path.Base(topic)+".md")); err == nil {
			return string(b), true
		}
	}
	return "", false
}

// Title is the guide's first heading.
func Title(topic string) string {
	text, _ := Read(topic)
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimPrefix(line, "# ")
}
