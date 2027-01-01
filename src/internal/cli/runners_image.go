package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/output"
)

func runnersImage(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use: "image", Short: "Make and renew the VMs that jobs get a clone of, with every runner in them",
		Example: "  probaci runners image build\n  probaci runners image list\n  probaci runners image refresh probaci-base",
		Long: `image makes VMs of Linux, Windows or macOS that hold the runners of every CI service
probaci knows and the tools jobs call. Each download is checked against the checksum its
makers published, and each runner is started once. A job then gets a clone of the VM,
where all of it is ready as soon as the clone has started.

This needs a Mac with VMPal and its vmpal command, or Linux with Incus.`,
	}
	c.AddCommand(imageBuild(g), imageList(g), imageShow(g), imageCheck(g), imageRefresh(g), imageRemove(g))
	return c
}

func choiceFlags(c *cobra.Command) *fleet.Choice {
	v := &fleet.Choice{}
	c.Flags().StringSliceVar(&v.Only, "only", nil, "only these runners, for example github,gitlab (default: all)")
	c.Flags().BoolVar(&v.Languages, "languages", false, "also Go and Node.js, and in Linux PHP with Composer and pip")
	return v
}

// workshop works on images and says each step on the error stream, until Ctrl-C.
func workshop(cc *cobra.Command) (context.Context, context.CancelFunc, fleet.Workshop) {
	bin, _ := fleet.VMProgram()
	ctx, stop := signal.NotifyContext(cc.Context(), os.Interrupt, syscall.SIGTERM)
	return ctx, stop, fleet.Workshop{VMPal: bin, Say: func(text string) { fmt.Fprintln(cc.ErrOrStderr(), text) }}
}

func versions(parts []fleet.Part) string {
	var out []string
	for _, p := range parts {
		out = append(out, p.ID+" "+p.Version)
	}
	return strings.Join(out, ", ")
}

func imageReady(w io.Writer, i fleet.VMImage) {
	fmt.Fprintf(w, "%s is ready, with the runners %s\n", i.Name, versions(i.Of("runner")))
	if i.Has("github") {
		fmt.Fprintf(w, "probaci runners pool add NAME --on CONNECTION --backend vm --vm %q --labels %s,%s uses it\n", i.Name, i.Runs(), i.Processor)
	}
}

func imageBuild(g *globals) *cobra.Command {
	var system, processor string
	var dry bool
	var choice *fleet.Choice
	c := &cobra.Command{
		Use: "build [name]", Short: "Make an image: a new VM with the runners and tools in it",
		Long: `build makes a new VM, installs all runners for its system in it, starts each of
them once, and shuts the VM down. The first image of a system takes longest, because the
system is downloaded. When something fails, or on Ctrl-C, the VM is deleted again.

An image for x64 also runs on a Mac with Apple silicon, where its processor is emulated,
so its jobs are slower. macOS is for arm64 only, and a Mac runs two such VMs at once.
Docker is in Linux images only. Windows needs a licence of yours.

On Linux the VM is made with Incus, of ubuntu or centos, for this computer's own processor.
That needs /dev/kvm. Where there is none, vm prepare readies a container of Incus instead,
whose jobs share this computer's kernel.`,
		Example: "  probaci runners image build\n  probaci runners image build ubuntu-x64 --processor x64\n  probaci runners image build --system windows\n  probaci runners image build --system centos\n  probaci runners image build small --only github --dry-run",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			name := fleet.BaseVM
			if system != "ubuntu" {
				name += "-" + system
			}
			if processor != fleet.HostProcessor() {
				name += "-" + processor
			}
			if len(args) == 1 {
				name = args[0]
			}
			if dry {
				if err := fleet.Possible(name, system, processor, *choice); err != nil {
					return err
				}
				problem := ""
				if err := fleet.Room(system, processor); err != nil {
					problem = err.Error()
				}
				guest := fleet.GuestOf(system)
				items := choice.Items(guest, processor)
				return printer(g).Emit(map[string]any{"problem": problem, "image": name, "system": system, "processor": processor, "items": items, "dry_run": true}, func(w io.Writer) {
					fmt.Fprintf(w, "would make %s with %s for %s, and in it:\n", name, system, processor)
					columns(w, func(w io.Writer) {
						for _, it := range items {
							fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", it.Name, it.Version, it.Kind, it.Files[guest+"-"+processor].URL)
						}
					})
					if problem != "" {
						fmt.Fprintln(w, "it would fail now: "+problem)
					}
				})
			}
			ctx, stop, shop := workshop(cc)
			defer stop()
			made, err := shop.Build(ctx, name, system, processor, *choice)
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"image": made, "dry_run": false}, func(w io.Writer) { imageReady(w, made) })
		},
	}
	c.Flags().StringVar(&system, "system", "ubuntu", "the system in it: ubuntu, centos, windows or macos")
	c.Flags().StringVar(&processor, "processor", fleet.HostProcessor(), "arm64 or x64")
	choice = choiceFlags(c)
	dryRun(c, &dry)
	return c
}

// imageStates lists the images, or the one that is named.
func imageStates(cc *cobra.Command, args []string) ([]fleet.ImageState, error) {
	bin, _ := fleet.VMProgram()
	all, err := fleet.States(cc.Context(), bin)
	if err != nil || len(args) == 0 {
		return all, err
	}
	for _, i := range all {
		if i.Name == args[0] {
			return []fleet.ImageState{i}, nil
		}
	}
	return nil, exitcode.New(exitcode.Usage, "probaci knows no image %q; probaci runners image list shows those it does", args[0])
}

func imageList(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List the images, what is in them, and the pools that use them",
		Example: "  probaci runners image list --json",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			all, err := imageStates(cc, nil)
			if err != nil {
				return err
			}
			last, err := fleet.LastWork()
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"images": all, "working": last.Running(), "work": last}, func(w io.Writer) {
				if len(all) == 0 {
					fmt.Fprintln(w, "none yet; probaci runners image build makes one")
				}
				columns(w, func(w io.Writer) {
					for _, i := range all {
						fmt.Fprintf(w, "%s\t%s\t%s\t%d runners\tbuilt %s\tpools: %s\n", i.Name, cmp.Or(i.System, i.Runs())+" "+i.Processor, cmp.Or(i.State, "not asked"), len(i.Of("runner")), i.Built, cmp.Or(strings.Join(i.Pools, ", "), "none"))
					}
				})
				if last.Running() && len(last.Steps) > 0 {
					fmt.Fprintf(w, "now, %s of %s: %s\n", last.Doing, last.Image, last.Steps[len(last.Steps)-1])
				}
			})
		},
	}
}

func imageShow(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "show <name>", Short: "Show one image: its system, runners, tools and their versions",
		Example: "  probaci runners image show probaci-base --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			one, err := imageStates(cc, args)
			if err != nil {
				return err
			}
			i := one[0]
			return printer(g).Emit(i, func(w io.Writer) {
				columns(w, func(w io.Writer) {
					for _, f := range [][2]string{
						{"image", i.Name}, {"state", i.State}, {"system", cmp.Or(i.System, i.Runs()) + " " + i.Processor},
						{"runners", versions(i.Of("runner"))}, {"tools", versions(i.Of("tool"))}, {"languages", versions(i.Of("language"))}, {"packages", versions(i.Of("package"))},
						{"built", i.Built + " by probaci " + i.By}, {"pools", strings.Join(i.Pools, ", ")}, {"newer now", strings.Join(i.Newer, "; ")},
					} {
						if f[1] != "" {
							fmt.Fprintf(w, "%s\t%s\n", f[0], f[1])
						}
					}
				})
			})
		},
	}
}

func imageCheck(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "check [name]", Short: "Check that images are there, shut down and up to date",
		Long: `check compares each image with its VM and with the versions this probaci installs. It
starts no VM and changes nothing. It exits 1 when jobs cannot run in clones of an image,
or when it holds other versions; probaci runners image refresh renews it then.`,
		Example: "  probaci runners image check\n  probaci runners image check probaci-base --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if _, err := fleet.VMProgram(); err != nil {
				return exitcode.New(exitcode.Environment, fleet.NoVMs)
			}
			all, err := imageStates(cc, args)
			if err != nil {
				return err
			}
			good := true
			for _, i := range all {
				good = good && i.State == "ready"
			}
			err = printer(g).Emit(map[string]any{"images": all, "ok": good}, func(w io.Writer) {
				if len(all) == 0 {
					fmt.Fprintln(w, "there is no image to check")
				}
				for _, i := range all {
					fmt.Fprintf(w, "%s: %s\n", i.Name, imageWhy(i))
				}
			})
			if err == nil && !good {
				return exitWith(exitcode.CheckFailed)
			}
			return err
		},
	}
}

// imageWhy says how an image is, and what to do.
func imageWhy(i fleet.ImageState) string {
	switch i.State {
	case "gone":
		return "there is no such VM any more"
	case "replaced":
		return "the VM of this name is not the one that was readied; probaci runners vm prepare readies it"
	case "busy":
		return "not shut down, so it cannot be cloned"
	case "outdated":
		return "works, but this probaci has other versions: " + strings.Join(i.Newer, "; ")
	}
	return "ready"
}

// itemList writes what would be put into a VM.
func itemList(w io.Writer, items []fleet.Item) {
	columns(w, func(w io.Writer) {
		for _, it := range items {
			fmt.Fprintf(w, "  %s\t%s\t%s\n", it.Name, it.Version, it.Kind)
		}
	})
}

func imageRefresh(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "refresh <name>", Short: "Make an image anew, and put it in the place of the old one",
		Long: `refresh makes a second image beside the old one, with the same choice of runners in the
versions of this probaci, and takes the old one's place with it. Jobs go on meanwhile,
and a failure leaves the old one as it is. The old one is then deleted for good.

It works on images that probaci made. For a VM of yours, use probaci runners vm prepare.`,
		Example: "  probaci runners image refresh probaci-base",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			ctx, stop, shop := workshop(cc)
			defer stop()
			if dry {
				was, err := shop.Refreshable(ctx, args[0])
				if err != nil {
					return err
				}
				problem := ""
				if err := fleet.Room(was.System, was.Processor); err != nil {
					problem = err.Error()
				}
				items := was.Choice.Items(fleet.GuestOf(was.System), was.Processor)
				return printer(g).Emit(map[string]any{"image": args[0], "items": items, "problem": problem, "dry_run": true}, func(w io.Writer) {
					fmt.Fprintf(w, "would make %s anew beside the old one, put it in its place and delete the old one, with:\n", args[0])
					itemList(w, items)
					if problem != "" {
						fmt.Fprintln(w, "it would fail now: "+problem)
					}
				})
			}
			made, err := shop.Refresh(ctx, args[0])
			if err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"image": made, "dry_run": false}, func(w io.Writer) { imageReady(w, made) })
		},
	}
	dryRun(c, &dry)
	return c
}

func imageRemove(g *globals) *cobra.Command {
	var yes, dry bool
	c := &cobra.Command{
		Use: "remove <name>", Short: "Remove an image that probaci made",
		Long: `remove moves an image to the Trash, from which VMPal can bring it back; Incus has no
Trash, so there it is deleted for good. It asks first; --yes answers for you. An image that a pool uses stays, and so does a VM that probaci did
not make.`,
		Example: "  probaci runners image remove probaci-base-x64",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if dry {
				ctx, stop, shop := workshop(cc)
				defer stop()
				if err := shop.Removable(ctx, args[0]); err != nil {
					return err
				}
				return printer(g).Emit(map[string]any{"image": args[0], "removed": false, "dry_run": true}, func(w io.Writer) { fmt.Fprintf(w, "would: %s\n", removal(args[0])) })
			}
			if !yes {
				if g.json || !output.IsTerminal(os.Stdin) {
					return exitcode.New(exitcode.Usage, "removing an image needs an answer from a person at a terminal, or --yes")
				}
				if err := ask(cc.InOrStdin(), os.Stderr, []question{{removal(args[0]), &yes}}); err != nil {
					return err
				}
				if !yes {
					return exitcode.New(exitcode.Cancelled, "nothing was removed")
				}
			}
			ctx, stop, shop := workshop(cc)
			defer stop()
			if err := shop.Remove(ctx, args[0]); err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"image": args[0], "removed": true, "dry_run": false}, func(w io.Writer) { fmt.Fprintf(w, "%s is removed\n", args[0]) })
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "do not ask")
	dryRun(c, &dry)
	return c
}

func removal(image string) string {
	if fleet.KeepsRemoved() {
		return "Move the image " + image + " to the Trash"
	}
	return "Delete the image " + image + " for good"
}
