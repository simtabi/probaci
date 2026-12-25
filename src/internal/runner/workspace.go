package runner

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/store"
)

// workspace gives a job its own copy of the project, taken after its install, so
// what one job writes cannot change what another one tests. drop removes it.
func (e *engine) workspace(slug string) (dir string, drop func(), err error) {
	if w := e.cfg.Runner.Workspace; w == "shared" || w == "checkout" {
		return e.shared(), func() {}, nil
	}
	dir = filepath.Join(e.runDir, "workspaces", slug)
	drop = func() { removeTree(dir) }
	e.workMu.RLock() // an install may be writing to the original
	defer e.workMu.RUnlock()
	if err := cloneTree(e.work, dir); err != nil {
		drop()
		return "", nil, err
	}
	return dir, drop, nil
}

// shared is the copy of the project that installs write to and jobs start from, or
// the checkout itself with workspace: checkout.
func (e *engine) shared() string {
	if e.cfg.Runner.Workspace == "checkout" {
		return e.opt.Root
	}
	return e.work
}

// removeTree removes dir, including folders a job made read-only, as a Go module
// cache does.
func removeTree(dir string) {
	if os.RemoveAll(dir) == nil {
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700) // called before the folder is read
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

// beforeRun is the time given to reports and model outputs that came with the
// project, so they are not mistaken for something a job of this run wrote.
var beforeRun = time.Date(1980, 1, 2, 0, 0, 0, 0, time.UTC)

// written reports whether a job of this run wrote p.
func written(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.ModTime().Equal(beforeRun)
}

// markOldReports marks every report and model output the snapshot already holds.
func (e *engine) markOldReports(jobs []config.Job) error {
	var old []string
	for _, j := range jobs {
		old = append(old, report.ExpandReports(filepath.Join(e.shared(), j.Dir), []string{j.JUnit, j.SARIF})...)
	}
	if c := e.cfg.Coverage; c != nil && c.Report != "" {
		old = append(old, filepath.Join(e.shared(), c.Report))
	}
	if g := e.cfg.AI.Goldens; g != nil {
		_ = filepath.WalkDir(filepath.Join(e.shared(), g.Outputs), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				old = append(old, p)
			}
			return nil
		})
	}
	return e.age(e.shared(), old)
}

// inOut is a report's pattern with the output folder in it.
func inOut(pattern, out string) string { return strings.ReplaceAll(pattern, "$PROBACI_OUT", out) }

// firstReports are the reports of a job's first attempt.
type firstReports struct {
	passed []passedReport
	failed bool           // one held a failure, or could not be read
	counts map[string]int // of each test's name, in all of them
}

type passedReport struct {
	path  string
	data  []byte
	tests []report.TestCase
}

// ageReports marks what the first attempt of j reported in work, so that a retry is
// judged by its own reports, and returns what it reported, for keep.
func (e *engine) ageReports(work, out string, j config.Job) (firstReports, error) {
	dir := filepath.Join(work, j.Dir)
	first := firstReports{counts: map[string]int{}}
	for _, p := range report.ExpandReports(dir, []string{inOut(j.JUnit, out)}) {
		if !inside(p, work, out) || !written(p) {
			continue
		}
		r := junit(p)
		for _, t := range r.Tests {
			first.counts[t.Name]++
		}
		if len(r.Unread)+len(failedTests(r)) > 0 {
			first.failed = true
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return first, err
		}
		first.passed = append(first.passed, passedReport{p, b, r.Tests})
	}
	return first, e.age(work, report.ExpandReports(dir, []string{j.JUnit, j.SARIF}))
}

func junit(paths ...string) report.Parsed {
	return report.Parse("", report.ParseInput{JUnit: paths}, false)
}

// keep lets a passed report of the first attempt count again when it holds a test that
// the retry's reports name less often: a build tool does not repeat the part that had
// passed, and the reports of several packages can name the same test.
// A retry that reports nothing has not repeated a failure either, so then it counts only
// if there was none. It returns the tests that now count more often than in either attempt.
func (first firstReports) keep(work, out string, j config.Job) ([]report.TestCase, error) {
	var twice []report.TestCase
	reports := slices.DeleteFunc(report.ExpandReports(filepath.Join(work, j.Dir), []string{inOut(j.JUnit, out)}), func(p string) bool {
		return !inside(p, work, out) || !written(p) // a pipe would block
	})
	if len(reports) == 0 && first.failed {
		return nil, nil
	}
	again, now := map[string]int{}, map[string]int{}
	for _, t := range junit(reports...).Tests {
		again[t.Name]++
		now[t.Name]++
	}
	for _, p := range first.passed {
		missing := func(t report.TestCase) bool { return again[t.Name] < first.counts[t.Name] }
		if written(p.path) || !slices.ContainsFunc(p.tests, missing) {
			continue
		}
		root := work
		if rel, err := filepath.Rel(out, p.path); err == nil && filepath.IsLocal(rel) {
			root = out
			if fi, err := os.Lstat(out); err != nil || !fi.IsDir() {
				continue // the retry put a link in its place, which may lead anywhere
			}
		}
		if err := store.WriteIn(root, p.path, p.data, 0o644); err != nil {
			return nil, err
		}
		for _, t := range p.tests {
			if now[t.Name]++; now[t.Name] > max(first.counts[t.Name], again[t.Name]) {
				twice = append(twice, t)
			}
		}
	}
	return twice, nil
}

// without is tests less one of each in twice, with that name and status.
func without(tests, twice []report.TestCase) []report.TestCase {
	for _, t := range twice {
		if i := slices.IndexFunc(tests, func(o report.TestCase) bool { return o.Name == t.Name && o.Status == t.Status }); i >= 0 {
			tests = slices.Delete(tests, i, i+1)
		}
	}
	return tests
}

// age gives files in work the time that means no job of this run wrote them.
func (e *engine) age(work string, files []string) error {
	for _, p := range files {
		if !inside(p, work) || !written(p) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && work == e.opt.Root {
			e.mu.Lock()
			e.oldTimes[p] = fi.ModTime()
			e.mu.Unlock()
		}
		if err := os.Chtimes(p, beforeRun, beforeRun); err != nil {
			return err
		}
	}
	return nil
}

// restoreTimes gives the files of a checkout that no job wrote the time they had.
func (e *engine) restoreTimes() {
	for p, at := range e.oldTimes {
		if !written(p) {
			_ = os.Chtimes(p, at, at)
		}
	}
}

// keepResults copies the coverage report and the model outputs a job wrote in its
// workspace to its output folder, where the coverage and golden checks look.
func (e *engine) keepResults(work, out string) error {
	keep := func(src, dst string) error {
		if !inside(src, work) || !written(src) || fileExists(dst) {
			return nil
		}
		_, err := copyFile(src, dst)
		return err
	}
	if c := e.cfg.Coverage; c != nil && c.Report != "" {
		if err := keep(filepath.Join(work, c.Report), filepath.Join(out, filepath.Base(c.Report))); err != nil {
			return err
		}
	}
	if g := e.cfg.AI.Goldens; g != nil && e.golds != nil {
		for name := range e.golds.want {
			if err := keep(filepath.Join(work, g.Outputs, name), filepath.Join(out, filepath.Base(g.Outputs), name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyTree copies src to dst, which must not exist, with modes, times and links.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		if ok, err := copyFile(p, to); err != nil || !ok || !d.Type().IsRegular() {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		return os.Chtimes(to, fi.ModTime(), fi.ModTime())
	})
}
