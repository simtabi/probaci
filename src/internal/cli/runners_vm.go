package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
)

func runnersVM(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "vm", Short: "Get a VM of your own ready to be cloned for jobs", Example: "  probaci runners vm prepare my-ubuntu"}
	var show bool
	var choice *fleet.Choice
	prepare := &cobra.Command{
		Use: "prepare [vm]", Short: "Install the runners, Docker and tools in a VM that you made",
		Long: `prepare makes an Ubuntu or Debian VM of yours ready for pools with --backend vm. It starts
the VM, installs what probaci runners image build puts into its images, lets the VM's
account use sudo without a password, and shuts the VM down. Run it again after an update
of probaci; what is up to date stays.

The VM has to exist and be shut down. Without a VM of your own, use
probaci runners image build instead, which makes one.

It is only ever cloned: a job runs in a clone, which is deleted afterwards. Use a VM that
holds nothing of yours, since a job can read all that is in it.`,
		Example: "  probaci runners vm prepare my-ubuntu\n  probaci runners vm prepare my-ubuntu --only github\n  probaci runners vm prepare --show",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			name := fleet.BaseVM
			if len(args) == 1 {
				name = args[0]
			}
			if show {
				script, err := choice.Script()
				if err != nil {
					return exitcode.New(exitcode.Usage, "%v", err)
				}
				return printer(g).Emit(map[string]string{"vm": name, "script": script}, func(w io.Writer) { fmt.Fprint(w, script) })
			}
			ctx, stop, shop := workshop(cc)
			defer stop()
			made, err := shop.Prepare(ctx, name, *choice)
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"vm": name, "ready": true, "image": made}, func(w io.Writer) { imageReady(w, made) })
		},
	}
	prepare.Flags().BoolVar(&show, "show", false, "print what would run in the VM, and change nothing")
	choice = choiceFlags(prepare)
	c.AddCommand(prepare)
	return c
}
