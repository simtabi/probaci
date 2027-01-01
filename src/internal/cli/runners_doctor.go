package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/fleet"
)

func runnersDoctor(g *globals) *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Check all that your own runners need, and say how to fix each",
		Long: `doctor checks the container runtime and the VMs to clone, the free space and the clock of
this computer, and whether GitHub still accepts the runner probaci uses. It asks each connection's server,
and looks at each pool and at probaci runners up. It changes nothing. It exits 4 when something fails.`,
		Example: "  probaci runners doctor --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			setup, err := fleet.Load()
			if err != nil {
				return err
			}
			rep := doctor.Report{Checks: checkRunners(c.Context(), setup, true)}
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

func spaceCheck(free uint64) doctor.Check {
	c := doctor.Check{Name: "disk", Status: "ok", Detail: fmt.Sprintf("%d GB free", free>>30)}
	if free < 10<<30 {
		c.Status, c.Fix = "warn", "free some space; an image, a clone and a job's files need several GB"
	}
	return c
}

// upstreamChecks reads the clock and the version of the runner off GitHub's answer.
func upstreamChecks(u fleet.Upstream, err error, now time.Time, ours bool) []doctor.Check {
	const again = "probaci runners pins --check"
	if err != nil {
		return []doctor.Check{{Name: "runner version", Status: "warn", Detail: err.Error(), Fix: again + " asks again"}}
	}
	clock := doctor.Check{Name: "clock", Status: "ok", Detail: "agrees with GitHub's"}
	if off := now.Sub(u.Clock).Abs().Round(time.Second); !u.Clock.IsZero() && off > time.Minute {
		clock.Status, clock.Detail, clock.Fix = "warn", fmt.Sprintf("%s away from GitHub's", off), "let this computer set its clock by itself"
		if off > 5*time.Minute { // GitHub then refuses what a runner signs
			clock.Status = "fail"
		}
	}
	version := doctor.Check{Name: "runner version", Status: "ok", Detail: "the newest"}
	if !ours {
		version.Detail = "not checked: every pool names an image of its own"
		return []doctor.Check{clock, version}
	}
	if u.Deadline.IsZero() && u.Latest != "" && u.Latest != fleet.Pins()[0].Version {
		version.Detail = u.Latest + " is newer; GitHub has not said until when this one gets jobs"
	}
	if !u.Deadline.IsZero() {
		version.Detail = fmt.Sprintf("%s is newer; GitHub gives this one jobs until %s", u.Latest, u.Deadline.Format(time.DateOnly))
		switch left := u.Deadline.Sub(now); {
		case left < 0:
			version.Status = "fail"
		case left < 14*24*time.Hour:
			version.Status = "warn"
		}
	}
	if len(u.Wrong) > 0 {
		version.Status, version.Detail = "fail", "the checksum differs from the released one of "+strings.Join(u.Wrong, ", ")
	}
	if version.Status != "ok" {
		version.Fix = "update probaci, then run probaci runners image refresh for each image; " + again + " shows more"
	}
	return []doctor.Check{clock, version}
}

// lastDay asks GitHub until when the runner gets jobs. Where it does not say, as an older
// GitHub Enterprise server, the estimate stays.
func lastDay(ctx context.Context, conn fleet.Connection, estimate time.Time) time.Time {
	token, err := conn.Secret()
	if err != nil {
		return estimate // the check of the connection reports it
	}
	day, err := fleet.GitHub{BaseURL: conn.API, Token: token}.LastDay(ctx, conn)
	if err != nil {
		return estimate
	}
	return day
}

// imageDoctor says what is known of a VM that can be cloned.
func imageDoctor(name string, images []fleet.ImageState) doctor.Check {
	c := doctor.Check{Name: "VM " + name, Status: "ok"}
	at := slices.IndexFunc(images, func(i fleet.ImageState) bool { return i.Name == name })
	switch {
	case at < 0:
		c.Status, c.Detail, c.Fix = "warn", "it can be cloned, but probaci has no note of what is in it", fmt.Sprintf("probaci runners vm prepare %q", name)
	case len(images[at].Newer) > 0:
		c.Status, c.Detail, c.Fix = "warn", "it can be cloned; this probaci has other versions: "+strings.Join(images[at].Newer, "; "), fmt.Sprintf("probaci runners image refresh %q", name)
		if !images[at].Made {
			c.Fix = fmt.Sprintf("probaci runners vm prepare %q", name)
		}
	default:
		c.Detail = "it can be cloned, and holds the runners " + versions(images[at].Of("runner"))
	}
	return c
}

// checkRunners looks at all that runners need. Only with ask does it send anything to
// GitHub or to the servers of the connections, which uses their tokens.
func checkRunners(ctx context.Context, setup *fleet.Setup, ask bool) []doctor.Check {
	var out []doctor.Check
	add := func(name, status, detail, fix string) {
		out = append(out, doctor.Check{Name: name, Status: status, Detail: detail, Fix: fix})
	}
	s, err := app.Supervisor(nil)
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
	vmpal, _ := fleet.VMProgram()
	images, err := fleet.States(ctx, "")
	if err != nil {
		add("images", "fail", err.Error(), "remove that file, then run probaci runners vm prepare for its VM")
	}
	checked := map[string]bool{}
	for _, p := range setup.Pools {
		conn, _ := setup.Connection(p.On)
		if p.Server != nil && ask {
			if price, err := p.Server.Price(ctx); err != nil {
				add("servers of "+p.Name, "fail", err.Error(), "probaci runners pool edit "+p.Name+" --server-type cx33 --server-token-from env:NAME")
			} else {
				add("servers of "+p.Name, "ok", fmt.Sprintf("a %s costs %s; at most %d run at once", p.Server.Type, price, p.Max), "")
			}
		}
		if p.Backend != "vm" || checked[conn.Platform+" "+p.Base()] {
			continue
		}
		again := slices.ContainsFunc([]string{"github", "gitlab", "gitea", "forgejo", "woodpecker", "buildkite", "azure", "circleci"}, func(at string) bool { return checked[at+" "+p.Base()] })
		checked[conn.Platform+" "+p.Base()] = true
		if err := fleet.CheckBase(ctx, vmpal, p.Base(), conn.Platform); err != nil {
			detail, fix := err.Error(), "probaci runners image --help"
			if errors.Is(err, fleet.ErrNoNote) {
				detail, fix = "probaci has no note of what is in it, so no job is cloned from it", fmt.Sprintf("probaci runners vm prepare %q", p.Base())
			}
			add("VM "+p.Base(), "fail", detail, fix)
			continue
		}
		if !again {
			out = append(out, imageDoctor(p.Base(), images))
		}
	}
	if err := setup.FitGuests(nil); err != nil {
		add("pools", "fail", err.Error(), "probaci runners pool edit NAME --max N --memory 4g")
	}
	if len(setup.Pools) > 0 {
		if home, err := os.UserHomeDir(); err == nil {
			if free, ok := doctor.FreeBytes(home); ok {
				out = append(out, spaceCheck(free))
			}
		}
	}
	if pools := setup.PoolsOn("github"); ask && len(pools) > 0 {
		u, err := fleet.Newest(ctx)
		ours := slices.ContainsFunc(pools, func(p fleet.Pool) bool { return p.Image == "" })
		if conn, ok := setup.Connection(pools[0].On); ok && ours && !u.Deadline.IsZero() {
			u.Deadline = lastDay(ctx, conn, u.Deadline)
		}
		out = append(out, upstreamChecks(u, err, time.Now(), ours)...)
	}
	if len(setup.Connections) == 0 {
		add("connections", "warn", "none yet", "probaci runners connect github OWNER/NAME, or connect followed by another service; probaci runners connect --help lists them")
	}
	last, unread := fleet.Last()
	for _, conn := range setup.Connections {
		if !ask {
			if why := last.Unread[conn.Name]; last.Running() && why != "" {
				add("connection "+conn.Name, "fail", why, "give the token what it needs, or disconnect and connect "+conn.Place()+" again")
			}
			continue
		}
		client, err := fleet.On(conn)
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
			add("connection "+conn.Name, "fail", err.Error(), "give the token the right to read what is private in "+conn.Place())
			continue
		}
		each, what := 2, "repositories" // GitHub is asked for the queued and for the running
		switch conn.Platform {
		case "gitlab":
			each, what = 1, "projects"
		case "gitea", "forgejo", "woodpecker":
			each = 0 // one answer has the jobs of all
		case "buildkite":
			each, what = 0, "pipelines"
		case "azure":
			each, what = 0, "projects"
		case "circleci":
			each, what = 0, "resource class"
		}
		every := fleet.Pace(1+each*len(repos), limit, len(setup.Connections)).Round(time.Second)
		add("connection "+conn.Name, "ok", fmt.Sprintf("the token may manage the runners of %s; its %d private %s are looked at every %s", conn.Place(), len(repos), what, every), "")
	}
	if len(setup.Connections) > 0 && len(setup.Pools) == 0 {
		add("pools", "warn", "none yet", "probaci runners pool add NAME --on "+setup.Connections[0].Name)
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
	switch {
	case unread != nil:
		add("supervisor", "fail", unread.Error(), "start probaci runners up again")
	case last.Quiet(time.Now()):
		add("supervisor", "warn", "running, but it has not looked since "+last.Time, "read its terminal")
	case last.Running():
		add("supervisor", "ok", "running since "+last.Started, "")
	case len(setup.Pools) > 0:
		add("supervisor", "warn", "not running, so no job is taken", "probaci runners up, or probaci runners service install to keep it running")
	}
	if len(setup.Pools) > 0 {
		if c, err := serviceCheck(ctx); err == nil { // else this system has none
			out = append(out, c)
		}
	}
	return out
}
