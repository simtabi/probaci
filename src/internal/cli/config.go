package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/simtabi/local-ci/src/internal/app"
	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/secrets"
)

func cmdConfig(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Find, print or check .local-ci.yml"}
	path := &cobra.Command{
		Use: "path [path]", Short: "Print which .local-ci.yml applies",
		Example: "  local-ci config path",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			file, root, err := config.Find(pathArg(args))
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]string{"path": file, "root": root}, func(w io.Writer) { fmt.Fprintln(w, file) })
		},
	}
	show := &cobra.Command{
		Use: "show [path]", Short: "Print the configuration a run uses, defaults included, and its hash",
		Example: "  local-ci config show --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			cfg, _, err := app.Load(pathArg(args))
			if err != nil {
				return err
			}
			// A literal credential in the file must not reach a terminal or a log.
			var mask secrets.Masker
			b, err := json.Marshal(cfg)
			if err != nil {
				return exitcode.New(exitcode.Internal, "%v", err)
			}
			doc := map[string]any{"config_hash": cfg.Hash(), "config": json.RawMessage(mask.String(string(b)))}
			y, err := config.Marshal(cfg)
			if err != nil {
				return exitcode.New(exitcode.Internal, "%v", err)
			}
			return printer(g).Emit(doc, func(w io.Writer) { fmt.Fprintf(w, "# %s\n%s", cfg.Hash(), mask.String(string(y))) })
		},
	}
	validate := &cobra.Command{
		Use: "validate [path]", Short: "Check .local-ci.yml against the schema; exit 3 when it is not valid",
		Example: "  local-ci config validate --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			file, _, err := config.Find(pathArg(args))
			if err != nil {
				return err
			}
			cfg, err := config.Load(file)
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"valid": true, "path": file, "config_hash": cfg.Hash(), "jobs": len(cfg.Jobs)}, func(w io.Writer) {
				fmt.Fprintf(w, "%s is valid: %d jobs, %s\n", file, len(cfg.Jobs), cfg.Hash())
			})
		},
	}
	c.AddCommand(path, show, validate)
	return c
}
