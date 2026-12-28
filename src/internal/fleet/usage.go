package fleet

import (
	"cmp"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/diag"
)

// Done is one job that a runner did.
type Done struct {
	Runner    string `json:"runner"`
	Pool      string `json:"pool"`
	Site      string `json:"site"` // GitHub, GitLab, Gitea, Forgejo or Woodpecker
	Place     string `json:"place"`
	Hosted    bool   `json:"hosted"` // at github.com, where GitHub's own runners could have done it
	System    string `json:"system,omitempty"`
	Processor string `json:"processor,omitempty"`
	Job       string `json:"job,omitempty"`
	Result    string `json:"result,omitempty"` // "" where the runner does not say
	Began     string `json:"began"`
	Ended     string `json:"ended"`
	Waited    *int   `json:"waited_seconds,omitempty"` // for a runner; nil is not known
}

// Took is how long the job ran.
func (d Done) Took() time.Duration {
	began, err := time.Parse(time.RFC3339, d.Began)
	ended, bad := time.Parse(time.RFC3339, d.Ended)
	if err != nil || bad != nil {
		return 0
	}
	return max(ended.Sub(began), 0)
}

// Wait is how long it waited for a runner, or 0 where that is not known.
func (d Done) Wait() time.Duration {
	if d.Waited == nil {
		return 0
	}
	return time.Duration(*d.Waited) * time.Second
}

// Failed reports whether the runner said that the job did not succeed.
func (d Done) Failed() bool { return d.Result != "" && d.Result != "Succeeded" }

var (
	forgejoJobRe = regexp.MustCompile(`(?m)^time="[^"]+" level=info msg="task \d+ repo is `)
	// GitHub's runner writes the first form, those of Gitea and Forgejo the second, and
	// Woodpecker's agent the third.
	jobBeganRe = regexp.MustCompile(`(?m)^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\dZ): Running job: |^time="([^"]+)" level=info msg="(?:task started"|task \d+ repo is )|^\{.*"time":"([^"]+)".*"message":"received execution"`)
	jobEndedRe = regexp.MustCompile(`(?m)^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\dZ): Job .+ completed with result: |^time="([^"]+)" |^\{.*"time":"([^"]+)".*"message":"workflow finished"`)
)

// stampIn is the time in the last match of re, or the zero time.
func stampIn(re *regexp.Regexp, log string) time.Time {
	all := re.FindAllStringSubmatch(log, -1)
	if len(all) == 0 {
		return time.Time{}
	}
	m := all[len(all)-1]
	if at, err := time.Parse("2006-01-02 15:04:05Z", m[1]); err == nil {
		return at
	}
	at, _ := time.Parse(time.RFC3339, cmp.Or(m[2], m[3]))
	return at
}

// did writes down the job of a runner that has ended, if it had one. The times are those
// of its log, or where that has none, of the looks that saw it begin and end.
func (s *Supervisor) did(c Connection, m machine, log string) {
	busy := s.busy[m.name]
	job, result := JobIn(log)
	if job == "" && busy.IsZero() && !forgejoJobRe.MatchString(log) {
		return
	}
	now := s.Now()
	within := func(at time.Time) bool {
		return !at.Before(m.started.Add(-time.Minute)) && !at.After(now.Add(time.Minute))
	}
	began, ended := stampIn(jobBeganRe, log), stampIn(jobEndedRe, log)
	if !within(began) {
		if began = busy; began.IsZero() {
			began = m.started
		}
	}
	if !within(ended) || ended.Before(began) {
		ended = now
	}
	d := Done{Runner: m.name, Pool: m.pool, Site: c.Site(), Place: c.Place(), Hosted: c.Platform == "github" && c.API == "", Job: clean(job), Result: result,
		Began: began.UTC().Format(time.RFC3339), Ended: ended.UTC().Format(time.RFC3339)}
	if waited, ok := s.waited[m.name]; ok {
		seconds := int(waited.Round(time.Second).Seconds())
		d.Waited = &seconds
	}
	if d.System, d.Processor = "linux", runtime.GOARCH; m.vm {
		d.System, d.Processor = "", ""
		if setup, err := Load(); err == nil {
			if p, ok := setup.Pool(m.pool); ok {
				if i, ok, err := FindImage(p.Base()); err == nil && ok {
					d.System, d.Processor = i.Runs(), i.Processor
				}
			}
		}
	}
	if m.rent != "" {
		d.Processor = ""
		if setup, err := Load(); err == nil {
			if p, ok := setup.Pool(m.pool); ok && p.Server != nil {
				d.Processor = p.Server.processor()
			}
		}
	}
	dir, err := Dir()
	if err == nil {
		err = keep(filepath.Join(dir, "jobs.jsonl"), d)
	}
	if err != nil {
		diag.Log().Warn("runners", "job", err)
	}
}

// Jobs lists the jobs that are written down, the oldest first.
func Jobs() ([]Done, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	before, err := readLines[Done](filepath.Join(dir, "jobs.jsonl.old"))
	now, bad := readLines[Done](filepath.Join(dir, "jobs.jsonl"))
	return append(before, now...), errors.Join(err, bad)
}

// RatesOf is the day on which GitHub's prices were read, at
// docs.github.com/en/billing/reference/actions-runner-pricing.
const RatesOf = "2026-12-26"

// rate is what a minute on GitHub's own standard runner costs, in thousandths of a dollar.
func (d Done) rate() int {
	switch {
	case !d.Hosted:
		return 0
	case d.System == "macos":
		return 62
	case d.System == "windows":
		return 10
	case d.System == "linux" && d.Processor == "arm64":
		return 5
	case d.System == "linux":
		return 6
	}
	return 0
}

// Sum is what some jobs come to.
type Sum struct {
	Name    string `json:"name,omitempty"` // of the pool or the day
	Jobs    int    `json:"jobs"`
	Failed  int    `json:"failed"`
	Unsaid  int    `json:"result_unknown"`
	Seconds int    `json:"seconds"`
	Mills   int    `json:"hosted_price_mills"` // thousandths of a dollar
	Priced  int    `json:"priced_jobs"`
	Timed   int    `json:"wait_known"` // jobs of which it is known how long they waited
	Waited  int    `json:"waited_seconds"`
	Longest int    `json:"longest_wait_seconds"`
}

// MeanWait is how long a job waited for a runner on average, of those where that is known.
func (s Sum) MeanWait() time.Duration {
	if s.Timed == 0 {
		return 0
	}
	return (time.Duration(s.Waited) * time.Second / time.Duration(s.Timed)).Round(time.Second)
}

// LongestWait is the longest of them.
func (s Sum) LongestWait() time.Duration { return time.Duration(s.Longest) * time.Second }

// Minutes is the time of the jobs, to the nearest minute.
func (s Sum) Minutes() int { return int(math.Round(float64(s.Seconds) / 60)) }

// Dollars is what GitHub's own runners would have cost.
func (s Sum) Dollars() float64 { return float64(s.Mills) / 1000 }

func (s *Sum) add(d Done) {
	s.Jobs++
	if d.Failed() {
		s.Failed++
	}
	if d.Result == "" {
		s.Unsaid++
	}
	if d.Waited != nil {
		s.Timed++
		s.Waited += *d.Waited
		s.Longest = max(s.Longest, *d.Waited)
	}
	took := d.Took()
	s.Seconds += int(took.Seconds())
	if r := d.rate(); r > 0 {
		s.Priced++
		s.Mills += r * max(int(math.Ceil(took.Minutes())), 1) // GitHub counts whole minutes
	}
}

// Usage is what the runners did in some days.
type Usage struct {
	Days    int    `json:"days"`
	Total   Sum    `json:"total"`
	Pools   []Sum  `json:"pools"`  // the busiest first
	ByDay   []Sum  `json:"by_day"` // the days with a job, the newest first
	Jobs    []Done `json:"jobs"`   // the newest first
	RatesOf string `json:"rates_of"`
}

// UsageOf adds up the jobs that ended in the last days, today included.
func UsageOf(all []Done, days int, now time.Time) Usage {
	u := Usage{Days: days, Pools: []Sum{}, ByDay: []Sum{}, Jobs: []Done{}, RatesOf: RatesOf}
	y, m, d := now.Date()
	from := time.Date(y, m, d-days+1, 0, 0, 0, 0, now.Location())
	add := func(to *[]Sum, name string, one Done) {
		i := slices.IndexFunc(*to, func(s Sum) bool { return s.Name == name })
		if i < 0 {
			i = len(*to)
			*to = append(*to, Sum{Name: name})
		}
		(*to)[i].add(one)
	}
	for _, one := range all {
		ended, err := time.Parse(time.RFC3339, one.Ended)
		if err != nil || ended.Before(from) {
			continue
		}
		u.Total.add(one)
		add(&u.Pools, one.Pool, one)
		add(&u.ByDay, ended.In(now.Location()).Format(time.DateOnly), one)
		u.Jobs = append(u.Jobs, one)
	}
	slices.SortStableFunc(u.Pools, func(a, b Sum) int { return cmp.Or(b.Seconds-a.Seconds, strings.Compare(a.Name, b.Name)) })
	slices.SortFunc(u.ByDay, func(a, b Sum) int { return strings.Compare(b.Name, a.Name) })
	slices.Reverse(u.Jobs)
	return u
}
