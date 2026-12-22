package cli

import (
	"net"

	"github.com/spf13/cobra"

	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/relay"
)

// cmdReplayRelay runs inside a relay container (runner/relay.go). Its stdin and
// stdout carry the requests, so it prints nothing else.
func cmdReplayRelay() *cobra.Command {
	var listen string
	c := &cobra.Command{
		Use:    "replay-relay",
		Short:  "Pass AI replay requests from a job with no network to local-ci",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			if err := relay.Serve(ln, c.InOrStdin(), c.OutOrStdout()); err != nil {
				return exitcode.New(exitcode.Environment, "%v", err)
			}
			return nil
		},
	}
	c.Flags().StringVar(&listen, "listen", "127.0.0.1:4010", "listen address")
	return c
}
