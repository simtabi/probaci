// Package privacy says what probaci keeps about a project, for how long, and what of it
// leaves this computer. It reads the configuration and the folders, and changes nothing.
package privacy

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/runner"
	"github.com/simtabi/probaci/src/internal/store"
)

// Kept is one place where probaci stores something.
type Kept struct {
	What   string `json:"what"`
	Where  string `json:"where"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
	Oldest string `json:"oldest,omitempty"`
}

// Sent is something that leaves this computer.
type Sent struct {
	By   string `json:"by"`
	To   string `json:"to"`
	What string `json:"what"`
}

// Finding is something to change, or to have a reason for.
type Finding struct {
	Text string `json:"text"`
	Fix  string `json:"fix"`
}

// Report is what Look found.
type Report struct {
	Kept     []Kept    `json:"kept"`
	Sent     []Sent    `json:"sent"`
	Findings []Finding `json:"findings"`
}

// Look examines a project. What is older than limit is a finding.
func Look(root string, cfg *config.Config, now time.Time, limit time.Duration) *Report {
	r := &Report{Kept: []Kept{}, Sent: []Sent{}, Findings: []Finding{}}
	r.kept(root, now, limit)
	r.jobs(cfg)
	r.hooks(cfg)
	return r
}

func (r *Report) find(fix, format string, a ...any) {
	r.Findings = append(r.Findings, Finding{Text: fmt.Sprintf(format, a...), Fix: fix})
}

func (r *Report) kept(root string, now time.Time, limit time.Duration) {
	runs := store.New(root).RunsDir()
	for _, k := range []struct{ what, where, fix string }{
		{"results and logs of this project's runs", runs, fmt.Sprintf("probaci clean --keep 0 --older-than %dh --baselines", int(limit.Hours()))},
		{"probaci's own log, and the logs of your runners", diag.Dir(), "delete the files you no longer need in that folder"},
		{"downloaded packages of every project", runner.CacheRoot(""), ""}, // no data of the project
	} {
		if k.where == "" {
			continue
		}
		files, bytes, oldest := measure(k.where)
		if files == 0 {
			continue
		}
		r.Kept = append(r.Kept, Kept{What: k.what, Where: k.where, Files: files, Bytes: bytes, Oldest: oldest.UTC().Format(time.RFC3339)})
		if k.fix != "" && now.Sub(oldest) > limit {
			r.find(k.fix, "%s holds files from %s, longer ago than the %d days they may be kept", k.where, oldest.Format(time.DateOnly), int(limit.Hours()/24))
		}
	}
	if fi, err := os.Stat(runs); err == nil && runtime.GOOS != "windows" {
		if entries, err := os.ReadDir(runs); err == nil {
			for _, e := range entries {
				if in, err := e.Info(); err == nil && e.IsDir() && in.Mode().Perm()&0o077 != 0 && fi.Mode().Perm()&0o077 != 0 {
					r.find("chmod 700 "+runs, "other users of this computer can read %s", filepath.Join(runs, e.Name()))
					break
				}
			}
		}
		if _, err := gitx.Run(root, "check-ignore", "-q", runs); err != nil && gitx.IsRepo(root) {
			r.find("add .probaci/runs/ to .gitignore", "git does not ignore %s, so a commit could take logs along", runs)
		}
	}
}

func measure(dir string) (files int, bytes int64, oldest time.Time) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		files, bytes = files+1, bytes+fi.Size()
		if oldest.IsZero() || fi.ModTime().Before(oldest) {
			oldest = fi.ModTime()
		}
		return nil
	})
	return files, bytes, oldest
}

func (r *Report) jobs(cfg *config.Config) {
	registry := 0
	for _, j := range cfg.Jobs {
		switch cfg.JobNetwork(j) {
		case "open":
			r.Sent = append(r.Sent, Sent{"job " + j.Name, "any address except those of paid APIs", "whatever its command sends"})
			r.find("network: registry, with the host in runner.registry_allowlist", "job %s can send to any address", j.Name)
		case "registry":
			registry++
		}
		if j.Install != "" && cfg.JobNetwork(j) == "none" {
			registry++
		}
	}
	if registry > 0 {
		r.Sent = append(r.Sent, Sent{fmt.Sprintf("%d jobs and their installs", registry), fmt.Sprintf("%d package registries on the list", len(cfg.Runner.Registry)), "the names of the packages they ask for, and whatever a package's own scripts send there"})
	}
	if cfg.Runner.Runtime == "host" {
		r.find("runner.runtime: auto", "jobs run directly on this computer, where nothing limits what they read or send")
	}
	if cfg.AI.Mode == "live" {
		r.Sent = append(r.Sent, Sent{"tests that ask a model", strings.Join(cfg.AI.PaidHosts, ", "), "the prompts, with what is in them"})
		r.find("ai: {mode: offline} replays recordings instead", "tests send prompts to a company's model")
	}
}

func (r *Report) hooks(cfg *config.Config) {
	for _, h := range cfg.Hooks {
		if !h.Sends() {
			if h.Network == "registry" {
				r.Sent = append(r.Sent, Sent{"hook " + h.Name, "the package registries on the list", "whatever its command sends"})
			}
			continue
		}
		what := "names of the project and its jobs, the commit, times and results"
		if h.Details {
			what += ", and the files, tests and messages of failures"
		}
		to := map[string]string{"status": "the server of your repository", "comment": "the pull request, for all who can read it", "sange": "sange, on this computer"}[h.Report]
		if h.Webhook != "" {
			to = "the address in the secret " + strings.TrimPrefix(h.Webhook, "secret:")
			if u, err := url.Parse(h.Webhook); err == nil && u.Host != "" {
				to = u.Host
			}
		}
		r.Sent = append(r.Sent, Sent{"hook " + h.Name, to, what})
		if h.Details && h.Report != "sange" {
			r.find("details: false", "hook %s sends the messages of failed tests, which can hold data from the tests", h.Name)
		}
		if h.Webhook != "" && h.Sign == "" && (h.Format == "" || h.Format == "json") {
			r.find("sign: NAME_OF_A_SECRET", "hook %s is not signed, so its receiver cannot tell that a message is yours", h.Name)
		}
	}
}
