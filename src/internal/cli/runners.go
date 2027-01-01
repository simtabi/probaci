package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
)

func cmdRunners(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use: "runners", Short: "Your own runners for GitHub, GitLab and other CI services: where they serve, their pools, and safe workflows",
		Example: "  probaci runners connect github acme/widgets\n  probaci runners pool add fast --on widgets --max 2\n  probaci runners up",
		Long: `runners keeps the places your own CI runners serve and the pools of runners for them,
starts them when jobs wait, and checks workflows for jobs a stranger could send to your
computer.

What it keeps is yours, not the project's: a cloned repository cannot change it.`,
	}
	c.AddCommand(runnersConnect(g), runnersConnections(g), runnersDisconnect(g), runnersPool(g), runnersPools(g), runnersImage(g), runnersVM(g), runnersImport(g), runnersPause(g), runnersResume(g), runnersScale(g), runnersUp(g), runnersDown(g), runnersService(g), runnersStatus(g), runnersList(g), runnersShow(g), runnersLogs(g), runnersEvents(g), runnersUsage(g), runnersDrain(g), runnersRemove(g), runnersClean(g), runnersCheck(g), runnersDoctor(g), runnersPins(g), runnersSnippet(g))
	return c
}

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// connectionName is what a place is called when nobody says: the last part of its name.
func connectionName(place string) string {
	return strings.Trim(notName.ReplaceAllString(strings.ToLower(place[strings.LastIndex(place, "/")+1:]), "-"), "-")
}

func runnersConnect(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "connect", Short: "Add a place that hands out jobs", Example: "  probaci runners connect github acme/widgets\n  probaci runners connect gitlab acme/widgets --token-from keychain:acme-runners"}
	c.AddCommand(connectGitHub(g), connectGitLab(g), connectForge(g, "gitea", "Gitea"), connectForge(g, "forgejo", "Forgejo"), connectWoodpecker(g), connectBuildkite(g), connectAzure(g), connectCircleCI(g))
	return c
}

func connectGitHub(g *globals) *cobra.Command {
	conn := fleet.Connection{Platform: "github"}
	var org, dry bool
	c := &cobra.Command{
		Use: "github <OWNER/NAME>", Short: "Add a private GitHub repository, or an organisation with --org",
		Long: `github adds a private repository, or an organisation, after asking GitHub whether the
token may manage its runners. A public repository is refused, because anyone could
run code on this computer with a pull request.

Only where the token is gets kept, never the token.`,
		Example: "  probaci runners connect github acme/widgets\n  probaci runners connect github acme --org --token-from keychain:acme-runners",
		Args:    cobra.ExactArgs(1),
		RunE:    func(cc *cobra.Command, args []string) error { return connect(cc, g, conn, args[0], org, dry) },
	}
	c.Flags().StringVar(&conn.Token, "token-from", "gh", "where the token is: gh, env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD")
	c.Flags().StringVar(&conn.Name, "name", "", "what to call it (default: the last part of its name)")
	c.Flags().StringVar(&conn.API, "api-url", "", "API address of a GitHub Enterprise server (https://HOST/api/v3)")
	c.Flags().BoolVar(&org, "org", false, "it is an organisation, not a repository")
	c.Flags().BoolVar(&dry, "dry-run", false, "ask GitHub, but keep nothing")
	return c
}

func connectGitLab(g *globals) *cobra.Command {
	conn := fleet.Connection{Platform: "gitlab"}
	var group, dry bool
	c := &cobra.Command{
		Use: "gitlab <GROUP/PROJECT>", Short: "Add a private GitLab project, or a group with --group",
		Long: `gitlab adds a private project, or a private group with all its projects, on gitlab.com or a
server of your own, after asking GitLab whether the token may manage its runners. A
place that is not private is refused, because people you did not invite could run
code on this computer.

The token needs the scopes create_runner, manage_runner and read_api, and the Owner role.
Only where it is gets kept, never the token.`,
		Example: "  probaci runners connect gitlab acme/widgets --token-from keychain:acme-runners\n  probaci runners connect gitlab acme/apps --group --token-from env:GITLAB_TOKEN --api-url https://git.example.com/api/v4",
		Args:    cobra.ExactArgs(1),
		RunE:    func(cc *cobra.Command, args []string) error { return connect(cc, g, conn, args[0], group, dry) },
	}
	c.Flags().StringVar(&conn.Token, "token-from", "", "where the token is: env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD")
	c.Flags().StringVar(&conn.Name, "name", "", "what to call it (default: the last part of its path)")
	c.Flags().StringVar(&conn.API, "api-url", "", "API address of a server of your own (https://HOST/api/v4)")
	c.Flags().BoolVar(&group, "group", false, "it is a group, not a project")
	c.Flags().BoolVar(&dry, "dry-run", false, "ask GitLab, but keep nothing")
	_ = c.MarkFlagRequired("token-from")
	return c
}

// connectForge is the command for Gitea and the one for Forgejo.
func connectForge(g *globals, platform, site string) *cobra.Command {
	conn := fleet.Connection{Platform: platform}
	var org, dry bool
	c := &cobra.Command{
		Use: platform + " <OWNER/NAME>", Short: "Add a private " + site + " repository, or an organisation with --org",
		Long: platform + ` adds a private repository, or a private organisation with all its repositories, after
asking the server whether the token may manage its runners. A place that is not private
is refused, because people you did not invite could run code on this computer.

The token needs the scope write:repository, or write:organization with --org, and has to
be of someone who may administer the place. Only where it is gets kept, never the token.`,
		Example: "  probaci runners connect " + platform + " acme/widgets --api-url https://git.example.com/api/v1 --token-from keychain:acme-runners\n  probaci runners connect " + platform + " acme --org --api-url https://git.example.com/api/v1 --token-from env:FORGE_TOKEN",
		Args:    cobra.ExactArgs(1),
		RunE:    func(cc *cobra.Command, args []string) error { return connect(cc, g, conn, args[0], org, dry) },
	}
	c.Flags().StringVar(&conn.Token, "token-from", "", "where the token is: env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD")
	c.Flags().StringVar(&conn.Name, "name", "", "what to call it (default: the last part of its name)")
	c.Flags().StringVar(&conn.API, "api-url", "", "API address of the server (https://HOST/api/v1)")
	c.Flags().BoolVar(&org, "org", false, "it is an organisation, not a repository")
	c.Flags().BoolVar(&dry, "dry-run", false, "ask "+site+", but keep nothing")
	_ = c.MarkFlagRequired("token-from")
	_ = c.MarkFlagRequired("api-url")
	return c
}

func connectWoodpecker(g *globals) *cobra.Command {
	conn := fleet.Connection{Platform: "woodpecker"}
	var org, dry bool
	c := &cobra.Command{
		Use: "woodpecker <OWNER/NAME>", Short: "Add a private repository of a Woodpecker server, or an organisation with --org",
		Long: `woodpecker adds a private repository, or an organisation whose repositories in Woodpecker
are all private, after asking the server. A place that is not private is refused,
because people you did not invite could run code on this computer.

The server has two addresses: that of its API, and the one where its agents ask for work,
which has to use TLS with a certificate that the VMs trust. The token has to be of an
admin of the server, because nobody else may see what waits. Only where it is gets kept,
never the token.`,
		Example: "  probaci runners connect woodpecker acme/widgets --api-url https://ci.example.com/api --agent-address grpc.example.com:443 --token-from keychain:acme-runners\n  probaci runners connect woodpecker acme --org --api-url https://ci.example.com/api --agent-address grpc.example.com:443 --token-from env:WOODPECKER_TOKEN",
		Args:    cobra.ExactArgs(1),
		RunE:    func(cc *cobra.Command, args []string) error { return connect(cc, g, conn, args[0], org, dry) },
	}
	c.Flags().StringVar(&conn.Token, "token-from", "", "where the token is: env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD")
	c.Flags().StringVar(&conn.Name, "name", "", "what to call it (default: the last part of its name)")
	c.Flags().StringVar(&conn.API, "api-url", "", "API address of the server (https://HOST/api)")
	c.Flags().StringVar(&conn.Agent, "agent-address", "", "where the server's agents ask for work (HOST:PORT)")
	c.Flags().BoolVar(&org, "org", false, "it is an organisation, not a repository")
	c.Flags().BoolVar(&dry, "dry-run", false, "ask Woodpecker, but keep nothing")
	for _, needed := range []string{"token-from", "api-url", "agent-address"} {
		_ = c.MarkFlagRequired(needed)
	}
	return c
}

func connectBuildkite(g *globals) *cobra.Command {
	return connectService(g, "buildkite", "https://api.buildkite.com/v2", &cobra.Command{
		Use: "buildkite <ORGANISATION/CLUSTER>", Short: "Add a cluster of Buildkite",
		Long: `buildkite adds a cluster, by its name or its ID, after asking Buildkite whether the token
may manage its agents. One with a pipeline that is public or builds pull requests from
forks is refused, because people you did not invite could run code on this computer.

The token is an API access token with the scopes read_agents, write_agents, read_clusters,
write_clusters, read_builds and read_pipelines, of someone who manages the cluster. Each
agent gets a token of its own, for one queue and one hour. Only where the API token is
gets kept, never the token.`,
		Example: "  probaci runners connect buildkite 'acme/Default cluster' --token-from keychain:acme-buildkite\n  probaci runners pool add fast --on default-cluster --labels queue=linux",
	})
}

func connectAzure(g *globals) *cobra.Command {
	return connectService(g, "azure", "https://dev.azure.com", &cobra.Command{
		Use: "azure <ORGANISATION/POOL>", Short: "Add an agent pool of Azure Pipelines",
		Long: `azure adds a self-hosted agent pool after asking Azure DevOps whether the token may manage
its agents. An organisation with a public project, or with a pipeline that builds pull
requests from forks, is refused, because people you did not invite could run code on
this computer.

The token is a personal access token with the scopes Agent Pools (read and manage),
Build (read) and Project and Team (read), of someone who administers the pool. Azure has
no token for one agent, so each VM gets this one to register with; it is gone from there
before the agent asks for a job. Only where it is gets kept, never the token.`,
		Example: "  probaci runners connect azure acme/office --token-from keychain:acme-azure\n  probaci runners connect azure tfs/office --api-url https://tfs.example.com --token-from env:AZURE_TOKEN",
	})
}

func connectCircleCI(g *globals) *cobra.Command {
	return connectService(g, "circleci", "https://runner.circleci.com/api/v3", &cobra.Command{
		Use: "circleci <NAMESPACE/CLASS>", Short: "Add a resource class of CircleCI",
		Long: `circleci adds a resource class for self-hosted runners after asking CircleCI for its
runners. Two tokens are needed: a personal API token, to see what waits, and the token of
the resource class, which its runners start with and CircleCI shows once, when you make
the class. Only where they are gets kept, never the tokens.

CircleCI gives self-hosted runners no job of a public project that builds pull requests
from forks. It says nothing about a class's projects, so probaci cannot check that itself.`,
		Example: "  probaci runners connect circleci acme/office --token-from keychain:acme-circleci --runner-token-from keychain:acme-office-class",
	})
}

// connectService finishes the command of a service that has organisations, and in them what
// its agents belong to.
func connectService(g *globals, platform, api string, c *cobra.Command) *cobra.Command {
	conn := fleet.Connection{Platform: platform}
	var dry bool
	c.Args = cobra.ExactArgs(1)
	c.RunE = func(cc *cobra.Command, args []string) error { return connect(cc, g, conn, args[0], true, dry) }
	c.Flags().StringVar(&conn.Token, "token-from", "", "where the token is: env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD")
	c.Flags().StringVar(&conn.Name, "name", "", "what to call it (default: the last part of its name)")
	c.Flags().StringVar(&conn.API, "api-url", api, "API address, for a server of your own")
	c.Flags().BoolVar(&dry, "dry-run", false, "ask the service, but keep nothing")
	_ = c.MarkFlagRequired("token-from")
	if platform == "circleci" {
		c.Flags().StringVar(&conn.Runner, "runner-token-from", "", "where the token of the resource class is, in the same way")
		_ = c.MarkFlagRequired("runner-token-from")
	}
	return c
}

// connect adds a place once its platform has said that the token will do.
func connect(cc *cobra.Command, g *globals, conn fleet.Connection, place string, whole, dry bool) error {
	if whole {
		conn.Org = place
	} else {
		conn.Repo = place
	}
	if conn.Name == "" {
		conn.Name = connectionName(place)
	}
	s, err := fleet.Load()
	if err != nil {
		return err
	}
	if err := s.Connect(conn); err != nil { // before anything is asked of the platform
		return exitcode.New(exitcode.Usage, "%v", err)
	}
	client, err := fleet.On(conn)
	if err != nil {
		return err
	}
	if err := client.Usable(cc.Context(), conn); err != nil {
		return err
	}
	if !dry {
		if err := fleet.Update(cc.Context(), func(s *fleet.Setup) error { return s.Connect(conn) }); err != nil {
			return err
		}
	}
	return printer(g).Emit(map[string]any{"connection": conn, "dry_run": dry}, func(w io.Writer) {
		fmt.Fprintf(w, "%s %s as %s; its token stays in %s\n", did(dry, "connect", "connected"), conn.Place(), conn.Name, conn.Token)
	})
}

func did(dry bool, would, done string) string {
	if dry {
		return "would " + would
	}
	return done
}

func columns(w io.Writer, rows func(io.Writer)) {
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	rows(t)
	_ = t.Flush()
}

func runnersConnections(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "connections", Short: "List the places, and whether each token still works",
		Example: "  probaci runners connections --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			type row struct {
				fleet.Connection
				Usable  bool   `json:"usable"`
				Problem string `json:"problem,omitempty"`
			}
			rows := []row{}
			for _, conn := range s.Connections {
				client, err := fleet.On(conn)
				if err == nil {
					err = client.Usable(c.Context(), conn)
				}
				one := row{Connection: conn, Usable: err == nil}
				if err != nil {
					one.Problem = err.Error()
				}
				rows = append(rows, one)
			}
			bad := 0
			err = printer(g).Emit(map[string]any{"connections": rows}, func(w io.Writer) {
				if len(rows) == 0 {
					fmt.Fprintln(w, "none yet; probaci runners connect github OWNER/NAME, or connect followed by another service, adds one")
				}
				columns(w, func(w io.Writer) {
					for _, r := range rows {
						state := "ok"
						if !r.Usable {
							state = r.Problem
						}
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.Site(), r.Place(), r.Token, state)
					}
				})
			})
			for _, r := range rows {
				if !r.Usable {
					bad++
				}
			}
			if err == nil && bad > 0 {
				return codeErr{code: exitcode.CheckFailed}
			}
			return err
		},
	}
}

func runnersDisconnect(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "disconnect <name>", Short: "Remove a place that has no pool; nothing changes at its server",
		Example: "  probaci runners disconnect widgets",
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if _, err := change(c, dry, func(s *fleet.Setup) error { return s.Disconnect(args[0]) }); err != nil {
				return err
			}
			return printer(g).Emit(map[string]any{"disconnected": args[0], "dry_run": dry}, func(w io.Writer) { fmt.Fprintln(w, did(dry, "disconnect", "disconnected"), args[0]) })
		},
	}
	dryRun(c, &dry)
	return c
}

func dryRun(c *cobra.Command, dry *bool) {
	c.Flags().BoolVar(dry, "dry-run", false, "say what would change, and change nothing")
}

// change changes the setup, or only tries to, and returns what became of it.
func change(c *cobra.Command, dry bool, f func(*fleet.Setup) error) (*fleet.Setup, error) {
	if dry {
		return fleet.Try(f)
	}
	if err := fleet.Update(c.Context(), f); err != nil {
		return nil, err
	}
	return fleet.Load()
}

// poolFlags are what a pool can be told, and copies those that were given to another.
type poolFlags struct {
	p          fleet.Pool
	server     fleet.Server
	hooks      fleet.Hooks
	understood bool
	flags      *pflag.FlagSet
}

func newPoolFlags(c *cobra.Command) *poolFlags {
	v := &poolFlags{flags: c.Flags()}
	f, p := c.Flags(), &v.p
	f.StringVar(&p.On, "on", "", "the connection it serves")
	f.StringVar(&p.Backend, "backend", "", "where jobs run: vm, container, server (rented at Hetzner for each job; it costs money) or host")
	f.StringSliceVar(&p.Labels, "labels", nil, "labels a job asks for, or tags in GitLab (at GitHub self-hosted is always one)")
	f.IntVar(&p.Min, "min", 0, "how many wait for work")
	f.IntVar(&p.Max, "max", 1, "how many run at once")
	f.IntVar(&p.CPUs, "cpus", 2, "processors for each")
	f.StringVar(&p.Memory, "memory", "8g", "memory for each")
	f.StringVar(&p.Image, "image", "", "container image with GitHub's runner, as NAME@sha256:… (default: GitHub's own)")
	f.StringVar(&p.VM, "vm", "", "the VM to clone for each job (default: "+fleet.BaseVM+")")
	f.StringVar(&v.server.Type, "server-type", "", "with --backend server: Hetzner's name of the size, such as cx33 (x64) or cax21 (arm64)")
	f.StringVar(&v.server.Region, "server-region", "", "with --backend server: where, such as nbg1 (default: Hetzner chooses)")
	f.StringVar(&v.server.Token, "server-token-from", "", "with --backend server: where Hetzner's token is kept: env:NAME, keychain:NAME or op://…")
	f.StringVar(&v.server.Image, "server-image", "", "with --backend server: Hetzner's image (default: "+fleet.ServerImage+")")
	f.StringVar(&p.Timeout, "timeout", "3h", "the longest a job may take")
	f.StringVar(&v.hooks.BeforeJob, "before-job", "", "with --backend vm: a script run in each clone before its runner starts; if it fails, the runner does not")
	f.StringVar(&v.hooks.AfterJob, "after-job", "", "with --backend vm: a script run in each clone after its job, unless the clone was stopped")
	f.StringVar(&v.hooks.OnStart, "on-start", "", "with --backend vm: a script run on this computer before each clone is made; if it fails, none is")
	f.StringVar(&v.hooks.OnEnd, "on-end", "", "with --backend vm: a script run on this computer after each clone, however it ended")
	f.BoolVar(&v.understood, "i-understand", false, "jobs may run directly on this computer (--backend host)")
	return v
}

func (v *poolFlags) check() error {
	if v.p.Backend == "host" && !v.understood {
		return exitcode.New(exitcode.Usage, "with --backend host a job runs as you, with your files and keys; add --i-understand if that is what you want")
	}
	// A script is kept by its whole path, and has to be there when it is named.
	for name, to := range v.scripts(&v.hooks) {
		if !v.flags.Changed(name) || *to[1] == "" {
			continue
		}
		file, err := filepath.Abs(*to[1])
		if err == nil {
			var fi os.FileInfo
			if fi, err = os.Stat(file); err == nil && !fi.Mode().IsRegular() {
				err = errors.New("it is not a file")
			}
		}
		if err != nil {
			return exitcode.New(exitcode.Usage, "--%s: %v", name, err)
		}
		*to[1] = file
	}
	return nil
}

// scripts pairs each flag of a script with where it goes in h and where it was read.
func (v *poolFlags) scripts(h *fleet.Hooks) map[string][2]*string {
	return map[string][2]*string{"before-job": {&h.BeforeJob, &v.hooks.BeforeJob}, "after-job": {&h.AfterJob, &v.hooks.AfterJob}, "on-start": {&h.OnStart, &v.hooks.OnStart}, "on-end": {&h.OnEnd, &v.hooks.OnEnd}}
}

// hooksOnto is the scripts of p after what was given; nil when it has none.
func (v *poolFlags) hooksOnto(p *fleet.Pool) {
	h := fleet.Hooks{}
	if p.Hooks != nil {
		h = *p.Hooks
	}
	for name, to := range v.scripts(&h) {
		if v.flags.Changed(name) {
			*to[0] = *to[1]
		}
	}
	p.Hooks = nil
	if h != (fleet.Hooks{}) {
		p.Hooks = &h
	}
}

// onto changes in p what was given.
func (v *poolFlags) onto(p *fleet.Pool) {
	given := func(name string) bool { return v.flags.Changed(name) }
	if p.Backend == "server" || given("backend") && v.p.Backend == "server" {
		s := fleet.Server{}
		if p.Server != nil {
			s = *p.Server
		}
		for name, to := range map[string][2]*string{"server-type": {&s.Type, &v.server.Type}, "server-region": {&s.Region, &v.server.Region}, "server-token-from": {&s.Token, &v.server.Token}, "server-image": {&s.Image, &v.server.Image}} {
			if given(name) {
				*to[0] = *to[1]
			}
		}
		p.Server = &s
	}
	if given("backend") && v.p.Backend != "server" {
		p.Server = nil
	}
	v.hooksOnto(p)
	for name, set := range map[string]func(){
		"on": func() { p.On = v.p.On }, "backend": func() { p.Backend = v.p.Backend }, "labels": func() { p.Labels = v.p.Labels },
		"min": func() { p.Min = v.p.Min }, "max": func() { p.Max, p.Limit = v.p.Max, 0 },
		"cpus": func() { p.CPUs = v.p.CPUs }, "memory": func() { p.Memory = v.p.Memory },
		"image": func() { p.Image = v.p.Image }, "vm": func() { p.VM = v.p.VM }, "timeout": func() { p.Timeout = v.p.Timeout },
	} {
		if v.flags.Changed(name) {
			set()
		}
	}
}

func describePool(w io.Writer, done string, p fleet.Pool) {
	if p.Server != nil {
		fmt.Fprintf(w, "%s %s: %d to %d rented servers of type %s for %s, labels %s; each costs money until its job ends\n", done, p.Name, p.Min, p.Max, p.Server.Type, p.On, strings.Join(p.Labels, ", "))
		return
	}
	scripts := ""
	if p.Hooks != nil {
		for _, h := range [][2]string{{"before-job", p.Hooks.BeforeJob}, {"after-job", p.Hooks.AfterJob}, {"on-start", p.Hooks.OnStart}, {"on-end", p.Hooks.OnEnd}} {
			if h[1] != "" {
				scripts += fmt.Sprintf("; %s %s", h[0], h[1])
			}
		}
	}
	fmt.Fprintf(w, "%s %s: %d to %d runners in a %s for %s, labels %s%s\n", done, p.Name, p.Min, p.Max, p.Backend, p.On, strings.Join(p.Labels, ", "), scripts)
}

func runnersPool(g *globals) *cobra.Command {
	c := &cobra.Command{Use: "pool", Short: "Add, change or remove a pool of runners", Example: "  probaci runners pool add fast --on widgets --max 2\n  probaci runners pool edit fast --memory 4g"}
	c.AddCommand(poolAdd(g), poolEdit(g), poolRemove(g))
	return c
}

func poolAdd(g *globals) *cobra.Command {
	var dry bool
	var v *poolFlags
	c := &cobra.Command{
		Use: "add <name>", Short: "Describe a pool: where jobs run, how many at once, and their limits",
		Long: `add describes a pool of equal runners. Each job gets a new VM or container; a VM keeps a
job further from this computer than a container does. Without --backend it is a VM
where vmpal is installed, else a container. Jobs of GitLab, Gitea and Forgejo
run in VMs only. A pool without labels takes the jobs without tags at GitLab; at Gitea
and Forgejo a pool needs a label.`,
		Example: "  probaci runners pool add fast --on widgets --max 2\n  probaci runners pool add big --on widgets --backend vm --cpus 4 --memory 16g --labels linux,arm64,big",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			v.p.Name = args[0]
			if v.p.Backend == "" {
				v.p.Backend = "container"
				if _, err := exec.LookPath("vmpal"); err == nil {
					v.p.Backend = "vm"
				}
			}
			if err := v.check(); err != nil {
				return err
			}
			if v.p.Backend == "server" || v.server != (fleet.Server{}) {
				v.p.Server = &v.server
			}
			v.hooksOnto(&v.p)
			s, err := change(cc, dry, func(s *fleet.Setup) error { return s.AddPool(v.p) })
			if err != nil {
				return err
			}
			made, _ := s.Pool(args[0])
			return printer(g).Emit(map[string]any{"pool": made, "dry_run": dry}, func(w io.Writer) { describePool(w, did(dry, "add", "added"), made) })
		},
	}
	v = newPoolFlags(c)
	dryRun(c, &dry)
	_ = c.MarkFlagRequired("on")
	return c
}

func poolEdit(g *globals) *cobra.Command {
	var dry bool
	var v *poolFlags
	c := &cobra.Command{
		Use: "edit <name>", Short: "Change what a pool is; only what you name changes",
		Long: `edit changes a pool. Runners that wait for a job are replaced by ones of the new kind;
running jobs finish as they are.`,
		Example: "  probaci runners pool edit fast --labels linux,arm64 --memory 4g\n  probaci runners pool edit fast --image '' --dry-run",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if err := v.check(); err != nil {
				return err
			}
			before, err := fleet.Load()
			if err != nil {
				return err
			}
			s, err := change(cc, dry, func(s *fleet.Setup) error { return s.EditPool(args[0], time.Now(), v.onto) })
			if err != nil {
				return err
			}
			p, _ := s.Pool(args[0])
			old, _ := before.Pool(args[0])
			if old.Changed = p.Changed; reflect.DeepEqual(old, p) {
				return exitcode.New(exitcode.Usage, "nothing about %s would change; name what should, such as --memory 4g", args[0])
			}
			return printer(g).Emit(map[string]any{"pool": p, "dry_run": dry}, func(w io.Writer) { describePool(w, did(dry, "change", "changed"), p) })
		},
	}
	v = newPoolFlags(c)
	dryRun(c, &dry)
	return c
}

func poolRemove(g *globals) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use: "remove <name>", Short: "Remove a pool; its running jobs finish",
		Long: `remove takes a pool away. A running probaci runners up then removes its idle runners and
lets its running jobs finish, within the pool's time limit.`,
		Example: "  probaci runners pool remove fast",
		Args:    cobra.ExactArgs(1),
		RunE: func(cc *cobra.Command, args []string) error {
			if _, err := change(cc, dry, func(s *fleet.Setup) error { return s.RemovePool(args[0]) }); err != nil {
				return err
			}
			last, err := fleet.Last()
			if err != nil {
				return err
			}
			left := 0
			for _, r := range last.Runners {
				if r.Pool == args[0] {
					left++
				}
			}
			return printer(g).Emit(map[string]any{"removed": args[0], "dry_run": dry, "runners": left}, func(w io.Writer) {
				fmt.Fprintln(w, did(dry, "remove", "removed"), args[0])
				switch {
				case left == 0:
				case last.Running():
					fmt.Fprintf(w, "its %d runner(s) go too, those with a job after it\n", left)
				default:
					fmt.Fprintf(w, "%d of its runners may be left; probaci runners clean removes them\n", left)
				}
			})
		},
	}
	dryRun(c, &dry)
	return c
}

func runnersPools(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "pools", Short: "List the pools",
		Example: "  probaci runners pools",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			pools := append([]fleet.Pool{}, s.Pools...)
			return printer(g).Emit(map[string]any{"pools": pools}, func(w io.Writer) {
				if len(pools) == 0 {
					fmt.Fprintln(w, "none yet; probaci runners pool add NAME --on CONNECTION adds one")
				}
				columns(w, func(w io.Writer) {
					for _, p := range pools {
						state := "on"
						if p.Paused {
							state = "paused"
						}
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d to %d\t%d cpus, %s, %s\t%s\n", p.Name, p.On, p.Backend, state, p.Min, p.Max, p.CPUs, p.Memory, p.Timeout, strings.Join(p.Labels, ","))
					}
				})
			})
		},
	}
}

func runnersList(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "list [connection]", Short: "List every runner registered at your places, probaci's and others",
		Example: "  probaci runners list widgets --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			from := s.Connections
			if len(args) == 1 {
				one, ok := s.Connection(args[0])
				if !ok {
					return exitcode.New(exitcode.Usage, "there is no connection %q", args[0])
				}
				from = []fleet.Connection{one}
			}
			type row struct {
				On string `json:"on"`
				fleet.Runner
			}
			rows := []row{}
			for _, conn := range from {
				client, err := fleet.On(conn)
				if err != nil {
					return err
				}
				got, err := client.Runners(c.Context(), conn)
				if err != nil {
					return err
				}
				for _, r := range got {
					rows = append(rows, row{On: conn.Name, Runner: r})
				}
			}
			return printer(g).Emit(map[string]any{"runners": rows}, func(w io.Writer) {
				if len(rows) == 0 {
					fmt.Fprintln(w, "no runners are registered")
				}
				columns(w, func(w io.Writer) {
					for _, r := range rows {
						state, whose := r.Status, "not probaci's"
						if r.Busy {
							state = "busy"
						}
						if r.Ours {
							whose = "probaci's"
						}
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.On, state, r.OS, whose, strings.Join(r.Labels, ","))
					}
				})
			})
		},
	}
}

func runnersCheck(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "check [path]", Short: "Check workflows for jobs a fork could send to your own runners",
		Long: `check reads .github/workflows, .gitea/workflows, .forgejo/workflows and .gitlab-ci.yml, with
the files of the project that the last one includes or starts, and reports, for
each job that can reach a runner of your own: no condition that keeps a fork's pull request away, labels no pool of yours has,
no time limit, and calls to workflows elsewhere. It knows the usual forms of the condition and reports any other.
The first two make it exit 1. At GitLab only a member can start the pipeline of a fork's merge
request in your project, so there the first is a warning.`,
		Example: "  probaci runners check\n  probaci runners check ../widgets --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			rep, err := s.Check(pathArg(args))
			if err != nil {
				return err
			}
			problems := 0
			for _, f := range rep.Findings {
				if f.Problem {
					problems++
				}
			}
			err = printer(g).Emit(rep, func(w io.Writer) {
				for _, f := range rep.Findings {
					word := "warning"
					if f.Problem {
						word = "PROBLEM"
					}
					fmt.Fprintf(w, "%s  %s:%d  job %s: %s\n", word, f.File, f.Line, f.Job, f.Text)
				}
				fmt.Fprintf(w, "read %d workflow file(s); %d job(s) can reach a runner of your own; %d problem(s)\n", rep.Files, rep.Jobs, problems)
			})
			if err == nil && problems > 0 {
				return codeErr{code: exitcode.CheckFailed}
			}
			return err
		},
	}
}

func runnersSnippet(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "snippet <pool>", Short: "Print a job that uses a pool and keeps forks away",
		Example: "  probaci runners snippet fast",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, err := fleet.Load()
			if err != nil {
				return err
			}
			for _, p := range s.Pools {
				if p.Name == args[0] {
					conn, _ := s.Connection(p.On)
					text := fleet.Snippet(p, conn)
					return printer(g).Emit(map[string]string{"workflow": text}, func(w io.Writer) { fmt.Fprint(w, text) })
				}
			}
			return exitcode.New(exitcode.Usage, "there is no pool %q", args[0])
		},
	}
}
