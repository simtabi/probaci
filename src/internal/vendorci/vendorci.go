// Package vendorci runs the program a CI vendor ships for its own files: its linter,
// or the runner that imitates its service. local-ci has neither built in, and what
// they do is outside its sandbox and its records.
package vendorci

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/exitcode"
)

// Program is a vendor's command. A file is one argument at the end, or the input.
type Program struct {
	Args  []string
	Files bool // append the platform's files
	Stdin bool // give it the first file as input
	// Get says where the program comes from.
	Get string
}

const (
	getAct    = "https://github.com/nektos/act"
	getGitLab = "https://github.com/firecow/gitlab-ci-local"
	getCircle = "https://circleci.com/docs/local-cli/"
	getDrone  = "https://docs.drone.io/cli/install/"
	getWood   = "https://woodpecker-ci.org/docs/usage/cli"
)

// Linters check a platform's files. GitHub's, Gitea's and Forgejo's are checked by the
// workflow-lint jobs, which run actionlint; the others not named here have no linter.
var Linters = map[string]Program{
	"gitlab":     {Args: []string{"gitlab-ci-local", "--preview"}, Get: getGitLab},
	"circleci":   {Args: []string{"circleci", "config", "validate"}, Get: getCircle},
	"drone":      {Args: []string{"drone", "lint"}, Files: true, Get: getDrone},
	"woodpecker": {Args: []string{"woodpecker-cli", "lint"}, Files: true, Get: getWood},
	"jenkins":    {Args: []string{"jenkins-cli", "declarative-linter"}, Stdin: true, Get: "https://www.jenkins.io/doc/book/managing/cli/"},
	"travis":     {Args: []string{"travis", "lint", "--no-interactive"}, Files: true, Get: "https://github.com/travis-ci/travis.rb"},
}

// Runners run a platform's jobs on this machine.
var Runners = map[string]Program{
	"github":     {Args: []string{"act", "push"}, Get: getAct},
	"gitea":      {Args: []string{"act", "push", "-W", ".gitea/workflows"}, Get: getAct},
	"forgejo":    {Args: []string{"act", "push", "-W", ".forgejo/workflows"}, Get: getAct},
	"gitlab":     {Args: []string{"gitlab-ci-local"}, Get: getGitLab},
	"circleci":   {Args: []string{"circleci", "local", "execute"}, Get: getCircle},
	"drone":      {Args: []string{"drone", "exec"}, Get: getDrone},
	"woodpecker": {Args: []string{"woodpecker-cli", "exec"}, Get: getWood},
}

// Result is how one platform's program ended.
type Result struct {
	Platform string `json:"platform"`
	Command  string `json:"command"`
	Status   string `json:"status"` // pass | fail | missing | none
	ExitCode int    `json:"exit_code"`
	Reason   string `json:"reason,omitempty"`
}

// Run starts the program of each platform the project at root has files for, or of the
// one named only, and writes what they print to w.
func Run(ctx context.Context, root string, programs map[string]Program, only string, extra []string, w io.Writer) ([]Result, error) {
	det, err := detect.Run(root, detect.Options{})
	if err != nil {
		return nil, exitcode.New(exitcode.Usage, "%v", err)
	}
	var out []Result
	for _, ci := range det.CIPlatforms {
		if only != "" && ci.Name != only {
			continue
		}
		p, ok := programs[ci.Name]
		if !ok {
			out = append(out, Result{Platform: ci.Name, Status: "none", Reason: "its vendor has no program for this"})
			continue
		}
		out = append(out, p.run(ctx, det.Root, ci, extra, w))
	}
	if len(out) == 0 {
		if only != "" {
			return nil, exitcode.New(exitcode.Usage, "%s has no files for %q", det.Root, only)
		}
		return nil, exitcode.New(exitcode.Usage, "%s has no CI files", det.Root)
	}
	return out, nil
}

func (p Program) run(ctx context.Context, root string, ci detect.CIPlatform, extra []string, w io.Writer) Result {
	args := append([]string{}, p.Args[1:]...)
	args = append(args, extra...)
	if p.Files {
		args = append(args, ci.Files...)
	}
	res := Result{Platform: ci.Name, Command: strings.Join(append([]string{p.Args[0]}, args...), " ")}
	bin, err := exec.LookPath(p.Args[0])
	if err != nil {
		res.Status, res.Reason = "missing", fmt.Sprintf("%s is not installed; see %s", p.Args[0], p.Get)
		return res
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, w, w
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) } // lets it remove its containers
	cmd.WaitDelay = 20 * time.Second
	if p.Stdin {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(ci.Files[0])))
		if err != nil {
			res.Status, res.ExitCode, res.Reason = "fail", -1, err.Error()
			return res
		}
		defer f.Close()
		cmd.Stdin = f
	}
	err = cmd.Run()
	res.Status = "pass"
	if err != nil {
		res.Status, res.ExitCode = "fail", cmd.ProcessState.ExitCode()
		if res.ExitCode <= 0 {
			res.ExitCode, res.Reason = -1, err.Error()
		}
	}
	return res
}

// Code is the exit code for all of them together: a failure outranks a missing program.
func Code(all []Result) exitcode.Code {
	code := exitcode.Pass
	for _, r := range all {
		switch r.Status {
		case "fail":
			return exitcode.CheckFailed
		case "missing":
			code = exitcode.Environment
		}
	}
	return code
}
