// Package localci runs a project's checks from another Go program, as the local-ci
// command does: the same .local-ci.yml, the same sandbox, records and guardrails.
//
//	rep, err := localci.Run(ctx, localci.Options{Path: "../shop", Tier: "pre-commit"})
//	if err != nil { ... }          // it could not run
//	if rep.ExitCode != 0 { ... }   // a check failed; rep.Failures says which
package localci

import (
	"context"
	"sync"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/settings"
)

// Options choose what runs, as the flags of `local-ci run` do. What a check demands is
// only in the project's configuration.
type Options struct {
	Path        string   // the project; the current directory when empty
	Tier        string   // pre-commit | pre-push | full; pre-push when empty
	Jobs        []string // only these jobs, besides the guardrails
	Skip        []string // not these; the run is then partial and cannot be posted
	ChangedOnly bool
	OnlyFailed  bool
	Staged      bool
	Committed   bool

	// These change a run from outside the reviewed configuration. All but Pull, where the
	// project does not set it, make it partial.
	ConfigFile  string // instead of the project's own
	Detect      bool   // without a configuration, run what `local-ci init` would write
	NoContainer bool
	Pull        string // missing | always | never
	// Events, when set, is called as jobs start, print and end.
	Events func(Event)
}

type (
	// Report is the compact report `local-ci run --json` prints.
	Report = report.AgentReport
	// Failure is one failed check of a Report.
	Failure = report.Failure
	// Event is one step of a run.
	Event = runner.Event
)

// machine reads this person's settings once: where runs are kept, among others.
var machine = sync.OnceValue(func() error {
	_, err := app.UseMachineSettings()
	return err
})

// Run runs the checks. The error is for a run that could not start; a check that
// failed is in the Report, whose ExitCode is the command's.
func Run(ctx context.Context, o Options) (*Report, error) {
	if err := machine(); err != nil {
		return nil, err
	}
	rep, _, err := app.Run(ctx, app.RunInput{
		Path: o.Path, Tier: o.Tier, Jobs: o.Jobs, Skip: o.Skip, ChangedOnly: o.ChangedOnly, OnlyFailed: o.OnlyFailed, Staged: o.Staged, Committed: o.Committed,
		ConfigFile: o.ConfigFile, Detect: o.Detect, Overrides: settings.Overrides{NoContainer: o.NoContainer, Pull: o.Pull},
	}, o.Events)
	return rep, err
}

// ExitCode is the command's exit code for an error Run returned: 2 for wrong
// options, 3 for a configuration that is not valid, 4 for this machine.
func ExitCode(err error) int { return int(exitcode.Of(err)) }
