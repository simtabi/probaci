package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/notify"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
)

func cmdNotify(g *globals) *cobra.Command {
	var send bool
	c := &cobra.Command{
		Use:   "notify <hook> [path]",
		Short: "Show, or send, a test message of a webhook in the configuration",
		Long: `notify shows the message that a webhook under hooks would get, with made-up results.
With --send it goes to the hook's address, so you can see that it arrives before a run
depends on it. The address and the secrets are never printed.`,
		Example: "  probaci notify team-chat\n  probaci notify team-chat --send",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			cfg, root, err := app.Load(pathArg(args[1:]))
			if err != nil {
				return err
			}
			var hook *config.Hook
			var names []string
			for i, h := range cfg.Hooks {
				if h.Webhook != "" {
					names = append(names, h.Name)
				}
				if h.Name == args[0] {
					hook = &cfg.Hooks[i]
				}
			}
			if hook == nil || hook.Webhook == "" {
				return exitcode.New(exitcode.Usage, "%s has no webhook named %q; it has: %s", config.FileName, args[0], strings.Join(names, ", "))
			}
			ev := notify.New(notify.Test, *hook, &report.Record{ID: "test-" + time.Now().UTC().Format("20060102T150405Z"), Project: cfg.Project, Tier: "pre-push"}, nil)
			body, err := ev.Body(hook.Format)
			if err != nil {
				return err
			}
			if send {
				vals, err := (&secrets.Resolver{Root: root, Defs: cfg.Secrets}).Resolve(hook.SecretNames())
				if err != nil {
					return exitcode.New(exitcode.Environment, "%v", err)
				}
				address := hook.Webhook
				if name, ok := strings.CutPrefix(address, "secret:"); ok {
					address = strings.TrimSpace(vals[name])
				}
				if err := notify.Webhook(c.Context(), address, hook.Format, vals[hook.Sign], ev); err != nil {
					return exitcode.New(exitcode.Environment, "hook %s: %v", hook.Name, err)
				}
			}
			return printer(g).Emit(map[string]any{"hook": hook.Name, "sent": send, "message": json.RawMessage(body)}, func(w io.Writer) {
				fmt.Fprintf(w, "%s\n%s\n", map[bool]string{true: "sent to " + hook.Name, false: "would send to " + hook.Name + " (add --send)"}[send], body)
			})
		},
	}
	c.Flags().BoolVar(&send, "send", false, "send it")
	return c
}
