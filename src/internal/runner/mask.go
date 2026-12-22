package runner

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// inside reports whether p is a regular file that, with every link resolved, is
// in one of the roots. A job writes where the host reads: a link could point the
// host at any file, and a pipe would block it.
func inside(p string, roots ...string) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	for _, root := range roots {
		r, err := filepath.EvalSymlinks(root)
		if err == nil && strings.HasPrefix(real, r+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// maskReports redacts the reports a job declared, in place, before anything reads
// them, and returns the ones this run wrote that are safe to read. Masking the file covers test
// names, file names and messages at once.
func (e *engine) maskReports(paths []string, work, out string) ([]string, error) {
	var safe []string
	for _, p := range paths {
		if !inside(p, work, out) || !written(p) {
			continue
		}
		if err := maskFile(p, e.masker.String); err != nil {
			return nil, err
		}
		safe = append(safe, p)
	}
	return safe, nil
}

// maskOutputs redacts declared secrets in every file a job left in its output
// directory, which outlives the run.
func (e *engine) maskOutputs(out string) error {
	return filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		return maskFile(p, e.masker.Registered)
	})
}

// maskFile rewrites p only when mask changes it. The new content goes to a new
// file, so a hard link to p keeps its own content.
func maskFile(p string, mask func(string) string) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	masked := mask(string(b))
	if masked == string(b) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".mask-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(masked); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}
