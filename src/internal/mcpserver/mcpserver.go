// Package mcpserver exposes local-ci over the Model Context Protocol (stdio), with
// the official Go SDK. Tool inputs and outputs are the same structs as the CLI's
// --json output, so schemas cannot drift between the two interfaces.
package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/doctor"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/runner"
	"github.com/simtabi/local-ci/src/internal/version"
)

// RunOutput adds the exit code to the compact report, so a client can branch on
// it exactly as a shell caller branches on the process status.
type RunOutput struct {
	report.AgentReport
}

// New builds the server. Exposed for in-memory tests.
func New() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "local-ci", Title: "local-ci", Version: version.Version}, &mcp.ServerOptions{
		Instructions: "Run the project's CI locally. Use run with tier pre-commit after edits and pre-push before claiming work is done. " +
			"Branch on exit_code (0 pass, 1 check failed, 3 config invalid, 4 environment, 5 guardrail violation, 6 timeout, 7 cancelled). " +
			"Fix failures, then run with only_failed. Use explain for any job or rule. Never weaken checks; guardrails detect it.",
	})

	mcp.AddTool(s, &mcp.Tool{Name: "detect", Description: "Detect a project's languages, package managers, test frameworks, linters, services and monorepo layout, plus how its GitHub workflows map to local jobs."},
		func(ctx context.Context, req *mcp.CallToolRequest, in app.DetectInput) (*mcp.CallToolResult, *app.DetectOutput, error) {
			out, err := app.Detect(in)
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "run", Description: "Run a tier (pre-commit, pre-push, full) in clean containers or VMs and return a compact failure report. Reports progress per job; cancelling the request stops the run."},
		func(ctx context.Context, req *mcp.CallToolRequest, in app.RunInput) (*mcp.CallToolResult, RunOutput, error) {
			tok := req.Params.GetProgressToken()
			progress := func(p runner.Event) {
				if p.Type != runner.EventFinish || tok == nil || req.Session == nil {
					return
				}
				_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: tok, Progress: float64(p.Done), Total: float64(p.Total), Message: fmt.Sprintf("%s: %s", p.Job, p.Status)})
			}
			rep, _, err := app.Run(ctx, in, progress)
			if err != nil {
				return nil, RunOutput{}, err
			}
			return nil, RunOutput{AgentReport: *rep}, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "failures", Description: "Re-read the last run's failures without re-running anything."},
		func(ctx context.Context, req *mcp.CallToolRequest, in app.FailuresInput) (*mcp.CallToolResult, RunOutput, error) {
			rep, _, err := app.Failures(in)
			if err != nil {
				return nil, RunOutput{}, err
			}
			return nil, RunOutput{AgentReport: *rep}, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "explain", Description: "Explain a job, check kind or guardrail rule: what it does, why it exists, how to satisfy it, and what not to do."},
		func(ctx context.Context, req *mcp.CallToolRequest, in app.ExplainInput) (*mcp.CallToolResult, app.ExplainOutput, error) {
			return nil, app.Explain(in), nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "status", Description: "Show whether the project is configured and the outcome of the last run."},
		func(ctx context.Context, req *mcp.CallToolRequest, in app.StatusInput) (*mcp.CallToolResult, *app.StatusOutput, error) {
			out, err := app.Status(in)
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "doctor", Description: "Check the container runtime, VM tools, disk, licences and required tools, with a fix for each problem."},
		func(ctx context.Context, req *mcp.CallToolRequest, in app.DoctorInput) (*mcp.CallToolResult, doctor.Report, error) {
			return nil, app.Doctor(in), nil
		})
	return s
}

// Serve runs the server on stdio until the client disconnects or ctx ends.
func Serve(ctx context.Context) error {
	return New().Run(ctx, &mcp.StdioTransport{})
}
