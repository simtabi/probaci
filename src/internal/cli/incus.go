package cli

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/incus"
)

func cmdVMIncus(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "incus", Short: "Find a VMPal Linux VM to serve as an Incus and Docker engine, and set it up", Example: "  probaci vm incus find\n  probaci vm incus setup --vm ubuntu"}
	var vmName, user, alias, keyPath string
	var start, dryRun bool

	find := &cobra.Command{
		Use:   "find",
		Short: "Probe VMPal's Linux VMs and rank them as an Incus and Docker engine",
		Long: `find lists VMPal's Linux VMs, reads what each running one has (Incus, Docker,
SSH, the account's groups) as root through VMPal, and ranks them. It changes nothing in
any VM; only --start, with --vm, starts that VM when it is off.
A VM that already runs Incus and Docker ranks first; a name containing "incus" breaks ties.`,
		Example: "  probaci vm incus find --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !incus.Available() {
				return exitcode.New(exitcode.Environment, "vmpal not found on PATH; install VMPal (its CLI is /usr/local/bin/vmpal)")
			}
			ctx, cancel := context.WithTimeout(c.Context(), 10*time.Minute)
			defer cancel()
			cands, err := incus.Runner{}.Find(ctx, vmName, user, "", start)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			best, pickErr := incus.Pick(cands)
			doc := map[string]any{"candidates": cands}
			if best != nil {
				doc["best"] = best.VM.Name
			}
			if pickErr != nil {
				doc["note"] = pickErr.Error()
			}
			return printer(g).Emit(doc, func(w io.Writer) {
				for _, cd := range cands {
					if cd.Probe == nil {
						fmt.Fprintf(w, "%-30s skipped: %s\n", cd.VM.Name, cd.Reason)
						continue
					}
					fmt.Fprintf(w, "%-30s score %d: %s\n", cd.VM.Name, cd.Score, strings.Join(cd.Why, ", "))
				}
				if best != nil {
					fmt.Fprintln(w, "best: "+best.VM.Name)
				}
				if pickErr != nil {
					fmt.Fprintln(w, "note: "+pickErr.Error())
				}
			})
		},
	}

	setup := &cobra.Command{
		Use:   "setup",
		Short: "Set up the best (or the named) VM as an Incus and Docker engine reachable over SSH",
		Long: `setup finds the VM as find does (or takes --vm), then, as root through VMPal:
installs openssh-server, docker.io and incus when missing (Debian and Ubuntu guests),
turns on ssh and docker, runs incus admin init --minimal when Incus has no storage
pool, adds the account to the docker and incus-admin groups (both root-equivalent),
and authorizes the public key of the SSH host --alias names.

On this machine it then checks that ssh --alias works, creates the Docker context
ssh://<alias> when it is missing, and reads both engines' versions. It does not write
~/.ssh: when the SSH host is missing or its host-key pin is stale, the report gives
the command that fixes it (authama's when authama is installed) and the exit status
is 4. --dry-run prints the plan and changes nothing: it never starts a VM, even with
--start. Running setup twice changes
nothing the second time.`,
		Example: "  probaci vm incus setup --alias incus\n  probaci vm incus setup --vm 'Incus Test (Ubuntu)' --start --dry-run --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !incus.Available() {
				return exitcode.New(exitcode.Environment, "vmpal not found on PATH; install VMPal (its CLI is /usr/local/bin/vmpal)")
			}
			ctx, cancel := context.WithTimeout(c.Context(), 45*time.Minute)
			defer cancel()
			r := incus.Runner{}
			defined, identities, err := r.ResolveHost(ctx, alias)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			pubkey, keyNote := "", ""
			switch {
			case keyPath != "":
				if pubkey, err = incus.PublicKey(strings.TrimSuffix(keyPath, ".pub")); err != nil {
					return exitcode.New(exitcode.Usage, "--key: %v", err)
				}
			case defined:
				var keyErr error
				if pubkey, _, keyErr = incus.FirstPublicKey(identities); keyErr != nil {
					keyNote = "no key to authorize: " + keyErr.Error() // the rest of the guest is still set up
				}
			}
			cands, err := r.Find(ctx, vmName, user, pubkey, start && !dryRun) // a dry run starts nothing
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			best, err := incus.Pick(cands)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			steps, err := incus.Plan(best.Probe, pubkey)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			doc := map[string]any{"vm": best.VM, "user": best.Probe.User, "alias": alias, "steps": steps, "dry_run": dryRun}
			if !dryRun {
				if err := r.Apply(ctx, best.VM, best.Probe.User, pubkey, steps); err != nil {
					return exitcode.New(exitcode.Environment, "%s: %v", best.VM.Name, err)
				}
				if len(steps) > 0 {
					if p, err := r.Probe(ctx, best.VM, best.Probe.User, pubkey); err == nil {
						best.Probe = p
					}
				}
			}
			doc["probe"] = best.Probe
			if keyNote != "" {
				doc["key_note"] = keyNote
			}
			var host incus.HostCheck
			if !dryRun {
				_, dockerErr := exec.LookPath("docker")
				host = r.CheckHost(ctx, alias, defined, dockerErr == nil)
				_, authamaErr := exec.LookPath("authama")
				host.Fixes = incus.Fixes(host, best.VM, best.Probe, authamaErr == nil)
				if keyNote != "" {
					host.Fixes = append(host.Fixes, keyNote)
				}
				doc["host"] = host
			}
			if err := printer(g).Emit(doc, func(w io.Writer) {
				fmt.Fprintf(w, "vm: %s (%s, user %s)\n", best.VM.Name, best.VM.System, best.Probe.User)
				if len(steps) == 0 {
					fmt.Fprintln(w, "guest: nothing to change")
				}
				for _, s := range steps {
					verb := "done"
					if dryRun {
						verb = "would"
					}
					fmt.Fprintf(w, "guest: %s %s (%s)\n", verb, s.Name, s.Why)
				}
				if dryRun {
					return
				}
				fmt.Fprintf(w, "ssh %s: %s\n", alias, host.SSH)
				fmt.Fprintf(w, "docker context %s: %s %s\n", alias, host.Context, host.DockerVersion)
				fmt.Fprintf(w, "incus over ssh: %s\n", orDash(host.IncusVersion))
				for _, f := range host.Fixes {
					fmt.Fprintln(w, "fix: "+f)
				}
			}); err != nil {
				return err
			}
			if !dryRun && len(host.Fixes) > 0 {
				return codeErr{exitcode.Environment}
			}
			return nil
		},
	}
	for _, cmd := range []*cobra.Command{find, setup} {
		cmd.Flags().StringVar(&vmName, "vm", "", "the VMPal VM's name or ID (default: the best fit among running Linux VMs)")
		cmd.Flags().StringVar(&user, "user", "", "the guest account (default: the one VMPal signs in as)")
		cmd.Flags().BoolVar(&start, "start", false, "start the --vm VM when it is not running")
	}
	setup.Flags().StringVar(&alias, "alias", "incus", "the SSH host this machine reaches the engine as; also the Docker context's name")
	setup.Flags().StringVar(&keyPath, "key", "", "the public key to authorize (default: the SSH host's IdentityFile plus .pub)")
	setup.Flags().BoolVar(&dryRun, "dry-run", false, "print the plan and change nothing")
	c.AddCommand(find, setup)
	return c
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
