package cli

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
)

func runnersDoctor(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check all that your own runners need, and say how to fix each",
		Long: `doctor checks the container runtime and the VMs to clone, asks GitHub about each connection, and looks at each
pool and at probaci runners up. It changes nothing. It exits 4 when something fails.`,
		Example: "  probaci runners doctor --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			setup, err := fleet.Load()
			if err != nil {
				return err
			}
			rep := doctor.Report{Checks: checkRunners(c.Context(), setup)}
			rep.OK = !slices.ContainsFunc(rep.Checks, func(ch doctor.Check) bool { return ch.Status == "fail" })
			if err := showChecks(g, rep); err != nil {
				return err
			}
			if !rep.OK {
				return exitWith(exitcode.Environment)
			}
			return nil
		},
	}
}

func checkRunners(ctx context.Context, setup *fleet.Setup) []doctor.Check {
	var out []doctor.Check
	add := func(name, status, detail, fix string) {
		out = append(out, doctor.Check{Name: name, Status: status, Detail: detail, Fix: fix})
	}
	s, err := supervisor(nil)
	switch {
	case err != nil:
		add("container runtime", "fail", err.Error(), "install Docker or Podman")
	case !setup.OnlyVMs():
		if said, err := doctor.Probe(s.Bin, "ps", "-q"); err != nil {
			add("container runtime", "fail", fmt.Sprintf("%s does not answer: %s", s.Bin, said), "start it")
		} else {
			add("container runtime", "ok", s.Bin+" answers", "")
		}
	}
	vmpal, _ := exec.LookPath("vmpal")
	checked := map[string]bool{}
	for _, p := range setup.Pools {
		if p.Backend != "vm" || checked[p.Base()] {
			continue
		}
		checked[p.Base()] = true
		if err := fleet.CheckBase(ctx, vmpal, p.Base()); err != nil {
			add("VM "+p.Base(), "fail", err.Error(), "probaci runners vm prepare --help")
			continue
		}
		add("VM "+p.Base(), "ok", "shut down, so it can be cloned; whether it was prepared shows only when a job runs", "")
	}
	if len(setup.Connections) == 0 {
		add("connections", "warn", "none yet", "probaci runners connect github OWNER/NAME")
	}
	for _, conn := range setup.Connections {
		client, err := fleet.OnGitHub(conn)
		if err == nil {
			err = client.Usable(ctx, conn)
		}
		if err != nil {
			add("connection "+conn.Name, "fail", err.Error(), "give the token what it needs, or disconnect and connect "+conn.Place()+" again")
			continue
		}
		if conn.Org == "" {
			add("connection "+conn.Name, "ok", conn.Place()+" is private and its token may manage runners", "")
			continue
		}
		repos, err := client.Repos(ctx, conn)
		limit := 0
		if err == nil {
			limit, err = client.Limit(ctx)
		}
		if err != nil {
			add("connection "+conn.Name, "fail", err.Error(), "give the token the right to read the organisation's private repositories")
			continue
		}
		every := fleet.Pace(1+2*len(repos), limit, len(setup.Connections)).Round(time.Second)
		add("connection "+conn.Name, "ok", fmt.Sprintf("the token may manage the runners of %s; its %d private repositories are looked at every %s", conn.Place(), len(repos), every), "")
	}
	if len(setup.Connections) > 0 && len(setup.Pools) == 0 {
		add("pools", "warn", "none yet", "probaci runners pool add NAME --on "+setup.Connections[0].Name+" --backend container")
	}
	for _, p := range setup.Pools {
		switch why := setup.Obstacle(p); {
		case why != "":
			add("pool "+p.Name, "fail", why, "change it, or remove it with probaci runners pool remove "+p.Name)
		case p.Paused:
			add("pool "+p.Name, "warn", "paused", "probaci runners resume "+p.Name)
		default:
			add("pool "+p.Name, "ok", fmt.Sprintf("%d to %d runners", p.Min, p.Max), "")
		}
	}
	last, err := fleet.Last()
	switch {
	case err != nil:
		add("supervisor", "fail", err.Error(), "start probaci runners up again")
	case last.Quiet(time.Now()):
		add("supervisor", "warn", "running, but it has not looked since "+last.Time, "read its terminal")
	case last.Running():
		add("supervisor", "ok", "running since "+last.Started, "")
	case len(setup.Pools) > 0:
		add("supervisor", "warn", "not running, so no job is taken", "probaci runners up")
	}
	return out
}
