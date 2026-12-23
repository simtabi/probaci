// Package cli is the command tree. Every command is non-interactive: nothing
// prompts, nothing pages, and --json prints exactly one JSON document on stdout.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/output"
	"github.com/simtabi/local-ci/src/internal/version"
)

type globals struct {
	json bool
}

// codeErr lets a command finish normally (its output already printed) while still
// setting a non-zero exit status.
type codeErr struct{ code exitcode.Code }

func (c codeErr) Error() string { return c.code.Name() }

func exitWith(c exitcode.Code) error {
	if c == exitcode.Pass {
		return nil
	}
	return codeErr{c}
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	g := &globals{}
	root := newRoot(g)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	var ce codeErr
	if errors.As(err, &ce) {
		return int(ce.code)
	}
	code := exitcode.Of(err)
	if code == exitcode.Internal && isUsage(err) {
		code = exitcode.Usage
	}
	if g.json || slices.Contains(os.Args[1:], "--json") { // a bad flag stops parsing before --json is read
		b, _ := json.Marshal(map[string]any{"error": err.Error(), "exit_code": int(code), "exit_name": code.Name()})
		fmt.Fprintln(os.Stdout, string(b))
	} else {
		fmt.Fprintln(os.Stderr, "local-ci: "+err.Error())
	}
	return int(code)
}

// isUsage recognises cobra's own argument and flag errors.
func isUsage(err error) bool {
	msg := err.Error()
	for _, p := range []string{"unknown flag", "unknown command", "unknown shorthand", "accepts ", "requires at least", "requires exactly", "invalid argument", "flag needs an argument", "required flag"} {
		if len(msg) >= len(p) && contains(msg, p) {
			return true
		}
	}
	return false
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func cmdVersion(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:     "version",
		Short:   "Print the version and what it was built for",
		Example: "  local-ci version --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			doc := map[string]string{"version": version.Version, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH}
			return printer(g).Emit(doc, func(w io.Writer) {
				fmt.Fprintf(w, "local-ci %s (%s/%s, %s)\n", version.Version, runtime.GOOS, runtime.GOARCH, runtime.Version())
			})
		},
	}
}

func newRoot(g *globals) *cobra.Command {
	root := &cobra.Command{
		Use:   "local-ci",
		Short: "Run a project's full CI locally, in clean containers and VMs, before anything is pushed",
		Long: `local-ci detects a project's stack, runs its CI pipeline locally in fresh containers
(and Parallels/VMware/Vagrant VMs when needed), and reports failures in a compact form
built for AI coding agents. Guardrails fail the run when checks are weakened.

Exit codes: 0 pass, 1 check failed, 2 usage, 3 config invalid, 4 environment,
5 guardrail violation, 6 timeout, 7 cancelled, 70 internal.`,
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&g.json, "json", false, "print one JSON document on stdout")
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error { return exitcode.New(exitcode.Usage, "%v", err) })
	root.CompletionOptions.HiddenDefaultCmd = true
	root.AddCommand(
		cmdDetect(g), cmdInit(g), cmdRun(g), cmdFailures(g), cmdExplain(g), cmdHooks(g), cmdStatus(g), cmdVM(g),
		cmdMCP(g), cmdAgentDocs(g), cmdDoctor(g), cmdClean(g), cmdConfig(g), cmdSchema(g), cmdLicenses(g), cmdRemote(g), cmdServe(g), cmdTUI(g), cmdVersion(g), cmdHook(g), cmdVerify(g), cmdEgressProxy(g), cmdReplayRelay(),
	)
	for _, c := range root.Commands() {
		refuseUnknown(c)
	}
	return root
}

// refuseUnknown makes a group of commands fail on a name it does not have. Cobra
// prints the help and succeeds.
func refuseUnknown(c *cobra.Command) {
	for _, sub := range c.Commands() {
		refuseUnknown(sub)
	}
	if !c.HasSubCommands() || c.Runnable() {
		return
	}
	c.RunE = func(c *cobra.Command, args []string) error {
		if len(args) > 0 {
			return exitcode.New(exitcode.Usage, "%s has no command %q", c.CommandPath(), args[0])
		}
		if asJSON, _ := c.Flags().GetBool("json"); asJSON {
			return exitcode.New(exitcode.Usage, "%s needs a command; --help lists them", c.CommandPath())
		}
		return c.Help()
	}
}

func printer(g *globals) *output.Printer { return output.New(g.json) }

func pathArg(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return "."
}
