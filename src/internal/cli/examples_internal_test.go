package cli

import (
	"testing"

	"github.com/spf13/cobra"
)

// docs/tools/commands.md promises an example for every command.
func TestEveryCommandHasAnExample(t *testing.T) {
	seen := 0
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "help" || sub.Name() == "completion" {
				continue // only probaci calls it, or it is cobra's own
			}
			seen++
			if sub.Example == "" {
				t.Errorf("%s has none", sub.CommandPath())
			}
			walk(sub)
		}
	}
	walk(newRoot(&globals{}))
	if seen < 60 {
		t.Errorf("only %d commands were looked at", seen)
	}
}
