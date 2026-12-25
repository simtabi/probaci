package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/output"
	"github.com/simtabi/probaci/src/internal/settings"
	"github.com/simtabi/probaci/src/internal/store"
)

// personalTemplate is a settings file in which every line is a comment.
const personalTemplate = `# probaci on this machine: how fast runs are and how the terminal looks.
# What is checked is in each project's .probaci.yml, which wins where both say something.
# Remove the # of a line to set it. "probaci docs configuration" explains each one.

# runtime: auto            # docker | podman | nerdctl
# oci_runtime: runsc       # gVisor; kata-runtime for Kata
# pull: missing            # always | never
# cpus: "4"
# memory: 8g
# parallel: 4
# state_dir: ~/ci-runs     # keep runs here instead of in each project's .probaci/
# vcs: git                 # look for this version-control system only
# banner: false
# tui:
#   theme: auto            # mono | ascii
#   refresh_hz: 30
`

// personalCommands are the commands for the person's own settings file.
func personalCommands(g *globals) []*cobra.Command {
	done := func(did, file, copied string) error {
		doc := map[string]string{"path": file, "result": did}
		if copied != "" {
			doc["backup"] = copied
		}
		return printer(g).Emit(doc, func(w io.Writer) {
			if copied != "" {
				fmt.Fprintf(w, "copied the old one to %s\n", copied)
			}
			fmt.Fprintf(w, "%s %s\n", did, file)
		})
	}
	var force bool
	create := &cobra.Command{
		Use: "init", Short: "Write your own settings file for this machine, every line a comment",
		Long: `init writes this person's settings: which container runtime to use, how much of the
machine a job gets, how the terminal looks. It does not touch the project;
"probaci init" writes its .probaci.yml.`,
		Example: "  probaci config init",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			file, err := settings.UserFile()
			if err != nil {
				return err
			}
			if _, err := os.Lstat(file); err == nil && !force {
				return exitcode.New(exitcode.Usage, "%s exists; --force replaces it and keeps a copy", file)
			}
			copied, err := replacePersonal(file, []byte(personalTemplate))
			if err != nil {
				return err
			}
			return done("wrote", file, copied)
		},
	}
	create.Flags().BoolVar(&force, "force", false, "replace the file that is there, after copying it")
	edit := &cobra.Command{
		Use: "edit", Short: "Open your own settings file in $VISUAL or $EDITOR and check it afterwards",
		Example: "  probaci config edit",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			file, err := settings.UserFile()
			if err != nil {
				return err
			}
			editor := editorCommand(os.Getenv, runtime.GOOS)
			if g.json || !output.IsTerminal(os.Stdin) {
				return exitcode.New(exitcode.Usage, "edit needs a person at a terminal; the file is %s", file)
			}
			if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
				if _, err := replacePersonal(file, []byte(personalTemplate)); err != nil {
					return err
				}
			}
			if _, err := keepPersonal(file); err != nil {
				return err
			}
			cmd := exec.CommandContext(c.Context(), editor[0], append(editor[1:], file)...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return exitcode.New(exitcode.Environment, "%s: %v", editor[0], err)
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			if err := settings.Check(raw); err != nil {
				return exitcode.New(exitcode.ConfigError, "%s: %v; edit it again, or `probaci config restore`", file, err)
			}
			return done("saved", file, "")
		},
	}
	reset := &cobra.Command{
		Use: "reset", Short: "Put your own settings file back to its first state, keeping a copy",
		Example: "  probaci config reset",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			file, err := settings.UserFile()
			if err != nil {
				return err
			}
			copied, err := replacePersonal(file, []byte(personalTemplate))
			if err != nil {
				return err
			}
			return done("reset", file, copied)
		},
	}
	restore := &cobra.Command{
		Use: "restore", Short: "Bring back the newest copy of your own settings file",
		Example: "  probaci config restore",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			file, err := settings.UserFile()
			if err != nil {
				return err
			}
			if real, err := filepath.EvalSymlinks(file); err == nil {
				file = real // the copies are beside the file itself, not beside a link to it
			}
			now, _ := os.ReadFile(file)
			copies, _ := filepath.Glob(file + ".*.bak")
			slices.Sort(copies)
			for _, c := range slices.Backward(copies) {
				raw, err := os.ReadFile(c)
				if err != nil || bytes.Equal(raw, now) || settings.Check(raw) != nil {
					continue
				}
				copied, err := replacePersonal(file, raw)
				if err != nil {
					return err
				}
				return done("restored "+filepath.Base(c)+" to", file, copied)
			}
			return exitcode.New(exitcode.Usage, "there is no earlier valid copy of %s", file)
		},
	}
	return []*cobra.Command{create, edit, reset, restore}
}

// keepPersonal copies the file beside itself, unless it is not there.
func keepPersonal(file string) (string, error) {
	old, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err == nil {
		to := file + "." + time.Now().UTC().Format("20060102T150405.000000000Z") + ".bak"
		if err = os.WriteFile(to, old, 0o600); err == nil {
			return to, nil
		}
	}
	return "", exitcode.New(exitcode.Environment, "keep a copy of %s: %v", file, err)
}

func replacePersonal(file string, raw []byte) (copied string, err error) {
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real // a link, as dotfile managers make, stays one
	}
	if copied, err = keepPersonal(file); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", exitcode.New(exitcode.Environment, "%v", err)
	}
	if err := store.WriteFileAtomic(file, raw); err != nil {
		return "", exitcode.New(exitcode.Environment, "%v", err)
	}
	return copied, nil
}

// editorCommand is the person's editor with its arguments, as in "code --wait".
func editorCommand(getenv func(string) string, goos string) []string {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(getenv(k)); len(f) > 0 {
			return f
		}
	}
	if goos == "windows" {
		return []string{"notepad"}
	}
	return []string{"vi"}
}
