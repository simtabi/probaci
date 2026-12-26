package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/settings"
)

func programName() string {
	if runtime.GOOS == "windows" {
		return "probaci.exe"
	}
	return "probaci"
}

// programFolder is where install puts the program.
func programFolder(dir string, system bool) (string, error) {
	if dir != "" {
		return filepath.Abs(dir)
	}
	if runtime.GOOS == "windows" {
		if system {
			return filepath.Join(cmp.Or(os.Getenv("ProgramFiles"), `C:\Program Files`), "probaci"), nil
		}
		base := os.Getenv("LocalAppData")
		if base == "" {
			return "", errors.New("LocalAppData is not set; use --dir")
		}
		return filepath.Join(base, "Programs", "probaci"), nil
	}
	if system {
		return "/usr/local/bin", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin"), nil
}

func cmdInstall(g *globals) *cobra.Command {
	var dir string
	var system bool
	c := &cobra.Command{
		Use:   "install",
		Short: "Copy this program to a folder on your PATH",
		Long: `install copies the program that is running to ~/.local/bin
(%LocalAppData%\Programs\probaci on Windows), or with --system to /usr/local/bin
(%ProgramFiles%\probaci). It never asks for more rights: run it with those the
folder needs. A symbolic link of that name is left alone.`,
		Example: "  probaci install\n  probaci install --dir ~/bin",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			self, err := os.Executable()
			if err == nil {
				self, err = filepath.EvalSymlinks(self)
			}
			if err != nil {
				return exitcode.New(exitcode.Environment, "find this program: %v", err)
			}
			folder, err := programFolder(dir, system)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			to := filepath.Join(folder, programName())
			if err := installProgram(self, to); err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			onPath := slices.Contains(filepath.SplitList(os.Getenv("PATH")), folder)
			return printer(g).Emit(map[string]any{"installed": to, "on_path": onPath}, func(w io.Writer) {
				fmt.Fprintf(w, "installed %s\n", to)
				if !onPath {
					fmt.Fprintf(w, "%s is not on your PATH; add it to run probaci by name\n", folder)
				}
			})
		},
	}
	c.Flags().BoolVar(&system, "system", false, "for every user of this machine")
	c.Flags().StringVar(&dir, "dir", "", "this folder instead")
	return c
}

// installProgram copies from to to by way of a file beside it, so a program that is
// running is replaced and never half written.
func installProgram(from, to string) error {
	if fi, err := os.Lstat(to); err == nil {
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is a link or a folder that install did not make; remove it first, or use --dir", to)
		}
		if self, err := os.Stat(from); err == nil && os.SameFile(self, fi) {
			return nil // already there
		}
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(to), ".probaci-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if err = errors.Join(err, tmp.Close(), os.Chmod(tmp.Name(), 0o755)); err != nil {
		return err
	}
	if runtime.GOOS == "windows" { // a running program can be renamed, not replaced
		old := to + ".old"
		_ = os.Remove(old)
		if err := os.Rename(to, old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Rename(tmp.Name(), to)
}

// removeFile removes f. Windows does not remove a program that is running, as this one is
// when it removes itself, but lets it be moved, so it goes to the folder for temporary files.
func removeFile(f string) error {
	err := os.Remove(f)
	if err != nil && runtime.GOOS == "windows" {
		aside := filepath.Join(os.TempDir(), fmt.Sprintf("removed-%d-%s", os.Getpid(), filepath.Base(f)))
		if os.Rename(f, aside) == nil {
			return nil
		}
	}
	return err
}

func cmdUninstall(g *globals) *cobra.Command {
	var dir string
	var system, purge, dry bool
	c := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the program that install copied",
		Long: `uninstall removes the program from the folder install uses. --purge also removes
your own settings file with its copies, and probaci's log about itself. Your signing
key, the dependency caches ("probaci clean --caches") and everything in a project stay.`,
		Example: "  probaci uninstall --dry-run\n  probaci uninstall --purge",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			folder, err := programFolder(dir, system)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			files := []string{filepath.Join(folder, programName())}
			if m, err := serviceHere(); err == nil && !dry && m.Program() == files[0] {
				return exitcode.New(exitcode.Usage, "the service of your runners starts this program; run probaci runners service uninstall first")
			}
			if purge {
				if f, err := settings.UserFile(); err == nil {
					copies, _ := filepath.Glob(f + ".*.bak")
					files = append(append(files, f), copies...)
				}
				if d := diag.Dir(); d != "" {
					files = append(files, diag.Files(d)...)
				}
			}
			removed := []string{}
			var stayed error // one that cannot go does not keep the others
			for _, f := range files {
				fi, err := os.Lstat(f)
				if err != nil {
					continue
				}
				if f == files[0] && !fi.Mode().IsRegular() {
					stayed = errors.Join(stayed, fmt.Errorf("%s is a link or a folder that install did not make, so it stays", f))
					continue
				}
				if !dry {
					if err := removeFile(f); err != nil {
						stayed = errors.Join(stayed, err)
						continue
					}
				}
				removed = append(removed, f)
			}
			if stayed != nil {
				return exitcode.New(exitcode.Environment, "%v; removed: %s", stayed, cmp.Or(strings.Join(removed, ", "), "nothing"))
			}
			return printer(g).Emit(map[string]any{"dry_run": dry, "removed": removed}, func(w io.Writer) {
				verb := "removed"
				if dry {
					verb = "would remove"
				}
				for _, f := range removed {
					fmt.Fprintf(w, "%s %s\n", verb, f)
				}
				if len(removed) == 0 {
					fmt.Fprintf(w, "there is nothing at %s\n", files[0])
				}
			})
		},
	}
	c.Flags().BoolVar(&system, "system", false, "the copy for every user of this machine")
	c.Flags().StringVar(&dir, "dir", "", "this folder instead")
	c.Flags().BoolVar(&purge, "purge", false, "also remove your own settings and probaci's log about itself")
	c.Flags().BoolVar(&dry, "dry-run", false, "say what would be removed")
	return c
}
