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
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/output"
	"github.com/simtabi/probaci/src/internal/settings"
	"github.com/simtabi/probaci/src/internal/tui"
	"github.com/simtabi/probaci/src/internal/version"
)

type globals struct {
	json     bool
	verbose  bool
	out      io.Writer // where a document goes, when not to standard output
	settings settings.Settings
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
	var log io.Closer = io.NopCloser(nil)
	root.PersistentPreRunE = func(c *cobra.Command, _ []string) error {
		if c.CommandPath() != "probaci uninstall" { // which may remove the log, and Windows keeps a file that is open
			log = diag.Open(diag.Dir(), g.verbose, time.Now())
		}
		diag.Log().Info("command", "name", c.CommandPath(), "flags", flagNames(c), "folder", here(), "version", version.Version)
		if c.HasParent() && c.Parent().Name() == "config" && c.Name() != "show" {
			return nil // some of these repair a settings file that cannot be read
		}
		if c.CommandPath() == "probaci replay-relay" {
			// It runs in a job's container as the person's own user, which may not
			// read the image's home, and has no settings of its own.
			return nil
		}
		mine, err := app.UseMachineSettings()
		switch {
		case err == nil:
			g.settings = *mine
		case !slices.Contains([]string{"version", "docs", "licenses", "schema", "install", "uninstall", "doctor", "help"}, c.Name()):
			return err // the commands named here need no settings, and doctor says what is wrong
		}
		return nil
	}
	err := root.ExecuteContext(ctx)
	defer func() {
		_ = log.Close()
	}()
	diag.Log().Info("end", "exit", int(codeOf(err)))
	if err == nil {
		return 0
	}
	var ce codeErr
	if errors.As(err, &ce) {
		return int(ce.code)
	}
	code := codeOf(err)
	if g.json || slices.Contains(os.Args[1:], "--json") { // a bad flag stops parsing before --json is read
		b, _ := json.Marshal(map[string]any{"error": err.Error(), "exit_code": int(code), "exit_name": code.Name()})
		fmt.Fprintln(os.Stdout, string(b))
	} else {
		fmt.Fprintln(os.Stderr, "probaci: "+err.Error())
	}
	return int(code)
}

// codeOf is the exit code for what a command returned.
func codeOf(err error) exitcode.Code {
	if err == nil {
		return exitcode.Pass
	}
	var ce codeErr
	if errors.As(err, &ce) {
		return ce.code
	}
	code := exitcode.Of(err)
	if code == exitcode.Internal && isUsage(err) {
		code = exitcode.Usage
	}
	return code
}

// isUsage recognises cobra's own argument and flag errors.
func isUsage(err error) bool {
	msg := err.Error()
	for _, p := range []string{"unknown flag", "unknown command", "unknown shorthand", "accepts ", "requires at least", "requires exactly", "invalid argument", "flag needs an argument", "required flag", "at least one of the flags", "if any flags in the group"} {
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
		Example: "  probaci version --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			doc := map[string]string{"version": version.Version, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH}
			return printer(g).Emit(doc, func(w io.Writer) {
				fmt.Fprintf(w, "probaci %s (%s/%s, %s)\n", version.Version, runtime.GOOS, runtime.GOARCH, runtime.Version())
			})
		},
	}
}

func newRoot(g *globals) *cobra.Command {
	root := &cobra.Command{
		Use:   "probaci",
		Short: "Run a project's full CI locally, in clean containers and VMs, before anything is pushed",
		Long: `probaci detects a project's stack, runs its CI pipeline locally in fresh containers
(and Parallels/VMware/Vagrant VMs when needed), and reports failures in a compact form
built for AI coding agents. Guardrails fail the run when checks are weakened.

Exit codes: 0 pass, 1 check failed, 2 usage, 3 config invalid, 4 environment,
5 guardrail violation, 6 timeout, 7 cancelled, 70 internal.`,
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVarP(&g.verbose, "verbose", "v", false, "put more in probaci's log about itself (probaci logs --self)")
	root.PersistentFlags().BoolVar(&g.json, "json", false, "print one JSON document on stdout")
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error { return exitcode.New(exitcode.Usage, "%v", err) })
	root.CompletionOptions.HiddenDefaultCmd = true
	root.AddCommand(
		cmdDetect(g), cmdSetup(g), cmdInit(g), cmdRun(g), cmdFailures(g), cmdExplain(g), cmdHooks(g), cmdStatus(g), cmdVM(g),
		cmdMCP(g), cmdAgentDocs(g), cmdDoctor(g), cmdClean(g), cmdConfig(g), cmdSchema(g), cmdLicenses(g), cmdRemote(g), cmdServe(g), cmdTUI(g), cmdVersion(g), cmdHook(g), cmdVerify(g), cmdEgressProxy(g), cmdReplayRelay(),
		cmdDocs(g), cmdLogs(g), cmdInstall(g), cmdUninstall(g), cmdVendor(g), cmdRunners(g), cmdNotify(g), cmdPrivacy(g),
	)
	for _, c := range root.Commands() {
		refuseUnknown(c)
	}
	root.RunE = func(c *cobra.Command, _ []string) error {
		if g.json {
			return exitcode.New(exitcode.Usage, "probaci needs a command; --help lists them")
		}
		if showBanner(os.Getenv, stdoutIsTerminal(), g.settings.Banner) {
			fmt.Fprint(c.OutOrStdout(), banner(tui.PlainMarks()))
		}
		return c.Help()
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

func printer(g *globals) *output.Printer {
	p := output.New(g.json)
	if g.out != nil {
		p.Out = g.out
	}
	return p
}

func pathArg(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return "."
}
