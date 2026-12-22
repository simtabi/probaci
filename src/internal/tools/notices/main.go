// Command notices writes the licence texts of the Go modules, the Go standard
// library and the web assets that local-ci's binaries contain. Run it from src/
// with `make notices`.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const target = "internal/notices/THIRD_PARTY_NOTICES.txt"

func main() {
	text, _, err := collect(".")
	if err == nil {
		err = os.WriteFile(target, []byte(text), 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

// collect returns the notices for the module in src, and the names they cover.
func collect(src string) (text string, names []string, err error) {
	dirs := map[string]string{}
	for _, goos := range []string{"darwin", "linux", "windows"} { // each links modules of its own
		out, err := run(src, goos, "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/local-ci")
		if err != nil {
			return "", nil, err
		}
		for _, line := range strings.Split(out, "\n") {
			if name, dir, ok := strings.Cut(line, "\t"); ok {
				dirs[name] = dir
			}
		}
	}
	root, err := run(src, "", "env", "GOROOT")
	if err != nil {
		return "", nil, err
	}
	dirs["The Go standard library"] = strings.TrimSpace(root)
	for name := range dirs {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("local-ci contains the software listed here. Each part keeps its own licence.\n")
	add := func(name, file string) error {
		body, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
		fmt.Fprintf(&b, "\n%s\n%s (%s)\n%s\n\n%s\n", strings.Repeat("=", 78), name, filepath.Base(file), strings.Repeat("=", 78), strings.TrimSpace(string(body)))
		return nil
	}
	for _, name := range names {
		files := licences(dirs[name])
		if len(files) == 0 {
			return "", nil, fmt.Errorf("%s has no licence file in %s", name, dirs[name])
		}
		for _, f := range files {
			if err := add(name, f); err != nil {
				return "", nil, err
			}
		}
	}
	web, _ := filepath.Glob(filepath.Join(src, "internal/web/assets/vendor/LICENSES/*.txt"))
	if len(web) == 0 {
		return "", nil, fmt.Errorf("no web asset licences found")
	}
	for _, f := range web {
		name := "Web UI: " + strings.TrimSuffix(filepath.Base(f), ".txt")
		names = append(names, name)
		if err := add(name, f); err != nil {
			return "", nil, err
		}
	}
	return b.String(), names, nil
}

// licences lists the licence and notice files at the top of a module.
func licences(dir string) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := strings.ToUpper(e.Name())
		if !e.IsDir() && (strings.HasPrefix(n, "LICENSE") || strings.HasPrefix(n, "LICENCE") || strings.HasPrefix(n, "COPYING") || strings.HasPrefix(n, "NOTICE")) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func run(dir, goos string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	if goos != "" {
		cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
