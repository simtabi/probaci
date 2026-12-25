package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/fleet"
)

func runnersVM(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "vm", Short: "Get a VM ready to be cloned for jobs", Example: "  probaci runners vm prepare"}
	var show bool
	prepare := &cobra.Command{
		Use: "prepare [vm]", Short: "Install GitHub's runner, git and Docker in a VM of VMPal's",
		Long: `prepare makes an Ubuntu VM ready for pools with --backend vm. It starts the VM, installs
GitHub's runner, git, Docker and build tools as root, lets the VM's account use sudo
without a password, and shuts the VM down. Run it again after an update of probaci.

The VM has to exist and be shut down. Make one with VMPal first:

  vmpal create download:ubuntu --name ` + fleet.BaseVM + ` --cpus 4 --memory 8 --terminal-only --wait
  vmpal stop ` + fleet.BaseVM + `

It is only ever cloned: a job runs in a clone, which is deleted afterwards. Use a VM that
holds nothing of yours, since a job can read all that is in it.`,
		Example: "  probaci runners vm prepare\n  probaci runners vm prepare my-ubuntu\n  probaci runners vm prepare --show",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			name := fleet.BaseVM
			if len(args) == 1 {
				name = args[0]
			}
			if show {
				return printer(g).Emit(map[string]string{"vm": name, "script": fleet.PrepareScript()}, func(w io.Writer) { fmt.Fprint(w, fleet.PrepareScript()) })
			}
			bin, _ := exec.LookPath("vmpal")
			ctx, stop := signal.NotifyContext(cc.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := fleet.Prepare(ctx, bin, name, func(text string) { fmt.Fprintln(cc.ErrOrStderr(), text) }); err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"vm": name, "ready": true}, func(w io.Writer) {
				fmt.Fprintf(w, "%s is ready; probaci runners pool add NAME --on CONNECTION --backend vm --vm %q uses it\n", name, name)
			})
		},
	}
	prepare.Flags().BoolVar(&show, "show", false, "print what would run in the VM, and change nothing")
	c.AddCommand(prepare)
	return c
}
