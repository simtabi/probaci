package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/migrate"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/store"
)

func cmdConfig(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Find, print, check or migrate to .probaci.yml, and manage your own settings", Example: "  probaci config show\n  probaci config validate"}
	path := &cobra.Command{
		Use: "path [path]", Short: "Print which .probaci.yml applies",
		Example: "  probaci config path",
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
		Example: "  probaci config show --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			shown, err := app.ShowConfig(pathArg(args))
			if err != nil {
				return err
			}
			doc := map[string]any{"config_hash": shown.Hash, "config": json.RawMessage(shown.JSON)}
			return printer(g).Emit(doc, func(w io.Writer) { fmt.Fprintf(w, "# %s\n%s", shown.Hash, shown.YAML) })
		},
	}
	validate := &cobra.Command{
		Use: "validate [path]", Short: "Check .probaci.yml against the schema; exit 3 when it is not valid",
		Example: "  probaci config validate --json",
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
	var force bool
	mig := &cobra.Command{
		Use: "migrate [file]", Short: "Write .probaci.yml from the file of probaci 0.1 (probaci.json), ci-local or FlowForge",
		Long: `migrate detects the project as init does, applies what the old file says and writes
.probaci.yml beside it. The old file is only read. Every setting without an
equivalent is listed with what to do about it.`,
		Example: "  probaci config migrate\n  probaci config migrate ../api/probaci.json --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			file := pathArg(args)
			if fi, err := os.Stat(file); err != nil {
				return exitcode.New(exitcode.Usage, "%v", err)
			} else if fi.IsDir() {
				if file = migrate.Find(file); file == "" {
					return exitcode.New(exitcode.Usage, "none of %s is in %s", strings.Join(migrate.Files, ", "), pathArg(args))
				}
			}
			root := filepath.Dir(file)
			target := filepath.Join(root, config.FileName)
			if _, err := os.Lstat(target); err == nil && !force {
				return exitcode.New(exitcode.Usage, "%s exists; --force replaces it", target)
			}
			det, err := app.Detect(app.DetectInput{Path: root})
			if err != nil {
				return err
			}
			cfg := app.Propose(det)
			unmapped, err := migrate.Apply(file, det.Result, cfg)
			if err != nil {
				return exitcode.New(exitcode.ConfigError, "%v", err)
			}
			raw, err := config.Marshal(cfg)
			if err != nil {
				return exitcode.New(exitcode.Internal, "%v", err)
			}
			if _, err := config.Parse(raw, config.FileName); err != nil {
				return exitcode.New(exitcode.ConfigError, "the settings in %s do not make a valid config: %v", file, err)
			}
			kept, err := backup(root, config.FileName, raw)
			if err != nil {
				return exitcode.New(exitcode.Environment, "keep a copy of %s: %v", target, err)
			}
			if err := store.WriteIn(root, target, raw, 0o644); err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			if _, err := ensureGitignore(root); err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			if unmapped == nil {
				unmapped = []migrate.Unmapped{}
			}
			doc := map[string]any{"from": file, "written": target, "jobs": len(cfg.Jobs), "unmapped": unmapped, "next": []string{"review " + config.FileName, "probaci doctor", "probaci run --tier pre-push"}}
			if kept != "" {
				doc["backups"] = []string{kept}
			}
			return printer(g).Emit(doc, func(w io.Writer) {
				if kept != "" {
					fmt.Fprintf(w, "copied the old one to %s\n", kept)
				}
				fmt.Fprintf(w, "wrote %s with %d jobs from %s\n", target, len(cfg.Jobs), file)
				for _, u := range unmapped {
					fmt.Fprintf(w, "  not carried over: %s: %s\n", report.Plain(u.Key), u.Reason)
				}
				fmt.Fprintln(w, "next: review it, then probaci doctor and probaci run --tier pre-push")
			})
		},
	}
	mig.Flags().BoolVar(&force, "force", false, "replace an existing .probaci.yml")
	c.AddCommand(path, show, validate, mig)
	c.AddCommand(personalCommands(g)...)
	return c
}
