// Package exitcode is the process exit-code contract. The numbers are public API:
// agents branch on them, so a value is never reused or renumbered.
package exitcode

import (
	"errors"
	"fmt"
)

// Code is a documented process exit status.
type Code int

const (
	Pass        Code = 0  // every selected check passed
	CheckFailed Code = 1  // at least one check failed
	Usage       Code = 2  // bad flags or arguments
	ConfigError Code = 3  // .local-ci.yml missing, unreadable or invalid
	Environment Code = 4  // a runtime, tool, VM or disk problem outside the project
	Guardrail   Code = 5  // checks were weakened, protected files changed, or paid egress happened
	Timeout     Code = 6  // a job or the whole run exceeded its time budget
	Cancelled   Code = 7  // the run was interrupted (signal or MCP cancellation)
	Internal    Code = 70 // a bug in local-ci itself
)

// Name is the stable machine name printed in --json output.
func (c Code) Name() string {
	switch c {
	case Pass:
		return "pass"
	case CheckFailed:
		return "check_failed"
	case Usage:
		return "usage"
	case ConfigError:
		return "config_invalid"
	case Environment:
		return "environment"
	case Guardrail:
		return "guardrail_violation"
	case Timeout:
		return "timeout"
	case Cancelled:
		return "cancelled"
	case Internal:
		return "internal"
	}
	return fmt.Sprintf("unknown_%d", int(c))
}

// All lists every code, for docs and the explain command.
func All() []Code {
	return []Code{Pass, CheckFailed, Usage, ConfigError, Environment, Guardrail, Timeout, Cancelled, Internal}
}

// Describe is a one-line meaning of the code.
func (c Code) Describe() string {
	switch c {
	case Pass:
		return "every selected check passed"
	case CheckFailed:
		return "at least one check failed; run `local-ci failures`"
	case Usage:
		return "invalid command-line usage"
	case ConfigError:
		return ".local-ci.yml is missing or invalid; run `local-ci init` or fix the reported field"
	case Environment:
		return "the environment is not ready (container runtime, tool, VM, disk); run `local-ci doctor`"
	case Guardrail:
		return "a guardrail tripped: checks were weakened or protected files changed without approval"
	case Timeout:
		return "a job or the run exceeded its time budget"
	case Cancelled:
		return "the run was cancelled"
	case Internal:
		return "local-ci hit an internal error; please report it"
	}
	return "unknown"
}

// Error carries an exit code through ordinary error returns.
type Error struct {
	Code Code
	Err  error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return e.Code.Name()
	}
	return e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

// New wraps err with code.
func New(code Code, format string, args ...any) error {
	return &Error{Code: code, Err: fmt.Errorf(format, args...)}
}

// Of extracts the code from err; nil is Pass and an unclassified error is Internal.
func Of(err error) Code {
	if err == nil {
		return Pass
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return Internal
}

// Worst combines codes from several jobs. Guardrail outranks everything because a
// passing run with weakened checks must never read as a pass.
func Worst(codes ...Code) Code {
	rank := map[Code]int{Pass: 0, CheckFailed: 1, Timeout: 2, Environment: 3, ConfigError: 4, Usage: 5, Cancelled: 6, Internal: 7, Guardrail: 8}
	out := Pass
	for _, c := range codes {
		if rank[c] > rank[out] {
			out = c
		}
	}
	return out
}
