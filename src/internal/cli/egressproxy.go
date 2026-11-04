package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/egress"
	"github.com/simtabi/local-ci/src/internal/exitcode"
)

// cmdEgressProxy is the sandbox's only route out: bin/local-ci-sandbox runs it in
// a sidecar attached to both an internal network (the agent's) and the outside.
func cmdEgressProxy(g *globals) *cobra.Command {
	var listen string
	var allow []string
	c := &cobra.Command{
		Use:    "egress-proxy",
		Short:  "Run the allowlisting egress proxy used by the agent sandbox",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			list := append(append([]string{}, config.DefaultRegistries...), allow...)
			p, err := egress.Start(listen)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			p.Default = &egress.Policy{Allow: list}
			fmt.Fprintf(os.Stderr, "local-ci egress proxy on %s; allowing %d hosts: %s\n", p.Addr(), len(list), strings.Join(allow, ", "))
			<-c.Context().Done()
			for _, e := range p.Events("") {
				if !e.Allowed {
					fmt.Fprintf(os.Stderr, "blocked %s\n", e.Host)
				}
			}
			return p.Close()
		},
	}
	c.Flags().StringVar(&listen, "listen", "0.0.0.0:3128", "listen address")
	c.Flags().StringArrayVar(&allow, "allow", nil, "extra allowed host (repeatable), e.g. the agent's own API host")
	return c
}
