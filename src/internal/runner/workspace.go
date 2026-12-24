package runner

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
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

// ageReports marks what the first attempt of j reported in work, so that a retry is
// judged by its own reports. It returns those without a failure, for keepPassed.
func (e *engine) ageReports(work string, j config.Job) ([]string, error) {
	dir := filepath.Join(work, j.Dir)
	var passed []string
	for _, p := range report.ExpandReports(dir, []string{j.JUnit}) {
		if r := report.Parse("", report.ParseInput{JUnit: []string{p}}, false); written(p) && len(r.Unread)+len(failedTests(r)) == 0 {
			passed = append(passed, p)
		}
	}
	return passed, e.age(work, report.ExpandReports(dir, []string{j.JUnit, j.SARIF}))
}

// keepPassed lets reports of the first attempt count again when the retry wrote others
// but not these: a build tool does not repeat the part that had passed.
func keepPassed(dir string, j config.Job, passed []string) error {
	if len(passed) == 0 || !slices.ContainsFunc(report.ExpandReports(dir, []string{j.JUnit}), written) {
		return nil
	}
	now := time.Now()
	for _, p := range passed {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().Equal(beforeRun) {
			if err := os.Chtimes(p, now, now); err != nil {
				return err
			}
		}
	}
	return nil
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
