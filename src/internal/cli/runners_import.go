package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
)

func runnersImport(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "import", Short: "Take over the settings of another runner tool", Example: "  probaci runners import ci-vm --repo acme/widgets --dry-run"}
	var repo, org, on, token string
	var dry bool
	civm := &cobra.Command{
		Use: "ci-vm", Short: "Make the connection and pool that ci-vm served",
		Long: `ci-vm reads ci-vm's settings file and makes a pool called ci-vm with the same VM, labels,
size and time limit; ready that VM once with probaci runners vm prepare. ci-vm does not keep which place it serves, so name it with --repo or
--org, or name a connection you have with --on.

It changes nothing of ci-vm's. Stop ci-vm before probaci runners up, or both take the jobs.`,
		Example: "  probaci runners import ci-vm --repo acme/widgets --dry-run\n  probaci runners import ci-vm --on widgets",
		Args:    cobra.NoArgs,
		RunE: func(cc *cobra.Command, _ []string) error {
			file, err := fleet.CIVMFile()
			if err != nil {
				return err
			}
			pool, notes, err := fleet.FromCIVM(file)
			if err != nil {
				return err
			}
			setup, err := fleet.Load()
			if err != nil {
				return err
			}
			var made *fleet.Connection
			pool.On = on
			if on == "" {
				conn := fleet.Connection{Name: connectionName(repo + org), Platform: "github", Repo: repo, Org: org, Token: token}
				made, pool.On = &conn, conn.Name
			}
			change := func(s *fleet.Setup) error {
				if made != nil {
					if err := s.Connect(*made); err != nil {
						return err
					}
				}
				return s.AddPool(pool)
			}
			if err := change(setup); err != nil { // before anything is asked of GitHub
				return exitcode.New(exitcode.Usage, "%v", err)
			}
			if made != nil {
				client, err := fleet.On(*made)
				if err != nil {
					return err
				}
				if err := client.Usable(cc.Context(), *made); err != nil {
					return err
				}
			}
			if !dry {
				if err := fleet.Update(cc.Context(), change); err != nil {
					return err
				}
			}
			pool = setup.Pools[len(setup.Pools)-1]
			notes = append(notes,
				fmt.Sprintf("only a VM that is shut down can be cloned: vmpal stop %q", pool.VM),
				"stop ci-vm first, or both take the jobs: ci-vm service uninstall, with the --repo or --org it was installed with")
			return printer(g).Emit(map[string]any{"connection": made, "pool": pool, "notes": notes, "dry_run": dry}, func(w io.Writer) {
				if made != nil {
					fmt.Fprintf(w, "%s %s as %s\n", did(dry, "connect", "connected"), made.Place(), made.Name)
				}
				fmt.Fprintf(w, "%s pool %s: clones of %s with %d processors and %s of memory, %s at most\n", did(dry, "add", "added"), pool.Name, pool.VM, pool.CPUs, pool.Memory, pool.Timeout)
				for _, n := range notes {
					fmt.Fprintln(w, "-", n)
				}
			})
		},
	}
	f := civm.Flags()
	f.StringVar(&repo, "repo", "", "the private repository ci-vm serves (OWNER/NAME)")
	f.StringVar(&org, "org", "", "the organisation ci-vm serves")
	f.StringVar(&on, "on", "", "a connection you already have")
	f.StringVar(&token, "token-from", "gh", "where the token is: gh, env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD")
	f.BoolVar(&dry, "dry-run", false, "say what would be made, and keep nothing")
	civm.MarkFlagsMutuallyExclusive("repo", "org", "on")
	civm.MarkFlagsOneRequired("repo", "org", "on")
	c.AddCommand(civm)
	return c
}
