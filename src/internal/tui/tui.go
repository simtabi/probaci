// Package tui is the `tui` command: one run, shown full screen in a terminal. It
// follows the same events as the web UI and leaves the same record as
// `probaci run`.
package tui

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"

	"github.com/simtabi/probaci/src/internal/app"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/runner"
)

// maxLines is how much output is kept on screen. The job logs have it all.
const maxLines = 5000

// Available reports whether a person is at a terminal that can be drawn on.
func Available() bool {
	return os.Getenv("TERM") != "dumb" && term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}

// PlainMarks says whether this terminal may not show characters beyond ASCII.
func PlainMarks() bool { return plainMarks(os.Getenv, runtime.GOOS) }

// Look is how the screen is drawn; the zero value follows the terminal.
type Look struct {
	Theme     string // auto | mono | ascii
	RefreshHz int
}

func (l Look) options() []tea.ProgramOption {
	var out []tea.ProgramOption
	if l.RefreshHz > 0 {
		out = append(out, tea.WithFPS(l.RefreshHz))
	}
	if l.Theme == "mono" || l.Theme == "ascii" {
		out = append(out, tea.WithColorProfile(colorprofile.Ascii)) // bold stays, colours go
	}
	return out
}

// plainMarks says whether the terminal may not show characters beyond ASCII.
func plainMarks(getenv func(string) string, goos string) bool {
	if goos == "darwin" || goos == "windows" {
		return false
	}
	locale := strings.ToLower(cmp.Or(getenv("LC_ALL"), getenv("LC_CTYPE"), getenv("LANG")))
	return !strings.Contains(locale, "utf-8") && !strings.Contains(locale, "utf8")
}

// Result is how the run ended, as app.Run returns it.
type Result struct {
	Report *report.AgentReport
	Code   exitcode.Code
	Err    error
	Many   *app.MultiReport // of several projects, instead of Report
}

// summary is the line that says how it ended, or nothing when there is no report.
func (r Result) summary() string {
	switch {
	case r.Many != nil:
		return r.Many.Summary
	case r.Report != nil:
		return r.Report.Summary
	}
	return ""
}

// Run runs in on the screen until the person leaves. Leaving during the run
// cancels it, and waits until its record is written.
func Run(ctx context.Context, in app.RunInput, project string, look Look) (Result, error) {
	return show(ctx, look, filepath.Base(project), cmp.Or(in.Tier, "named jobs"), func(ctx context.Context, send func(runner.Event)) (r Result) {
		r.Report, r.Code, r.Err = app.Run(ctx, in, send)
		return r
	})
}

// RunMany is Run for several projects, parallel at a time, on one screen.
func RunMany(ctx context.Context, in app.RunInput, paths []string, parallel int, look Look) (Result, error) {
	names := app.Labels(paths)
	return show(ctx, look, fmt.Sprintf("%d projects", len(paths)), cmp.Or(in.Tier, "named jobs"), func(ctx context.Context, send func(runner.Event)) (r Result) {
		r.Many, r.Code = app.RunMany(ctx, paths, in, parallel, func(path string) func(runner.Event) {
			return func(ev runner.Event) { send(ev.In(names[path])) }
		})
		return r
	})
}

func show(ctx context.Context, look Look, title, tier string, run func(context.Context, func(runner.Event)) Result, terminal ...tea.ProgramOption) (Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := tea.NewProgram(model{project: title, tier: tier, cancel: cancel, started: time.Now(), ascii: look.Theme == "ascii" || PlainMarks()}, append(append(look.options(), terminal...), tea.WithoutSignalHandler())...)
	ended := make(chan Result, 1)
	go func() {
		r := run(ctx, func(ev runner.Event) { p.Send(ev) })
		ended <- r
		p.Send(r)
		<-ctx.Done() // a signal ends the finished screen too
		p.Quit()
	}()
	_, err := p.Run()
	cancel()
	return <-ended, err
}

type row struct{ name, status, reason string }

type line struct{ job, text string }

type model struct {
	project, tier string
	cancel        func()
	started       time.Time
	jobs          []row
	lines         []line
	chosen        int // 0 is every job, then jobs[chosen-1]
	back          int // how many lines the output is scrolled up
	leaving       bool
	result        *Result
	took          time.Duration
	tick          int
	w, h          int
	ascii         bool
}

type tickMsg struct{}

func nextTick() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m model) Init() tea.Cmd { return nextTick() }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		if m.result == nil {
			m.tick++
			return m, nextTick()
		}
	case runner.Event:
		m.observe(msg)
	case Result:
		m.result, m.took = &msg, time.Since(m.started)
		if m.leaving || msg.Code == exitcode.Cancelled { // by a key here, or by a signal
			return m, tea.Quit
		}
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			if m.result != nil {
				return m, tea.Quit
			}
			m.leaving = true
			m.cancel()
		case "down", "j", "tab":
			m.chosen, m.back = (m.chosen+1)%(len(m.jobs)+1), 0
		case "up", "k", "shift+tab":
			m.chosen, m.back = (m.chosen+len(m.jobs))%(len(m.jobs)+1), 0
		case "pgup":
			m.back = min(m.back+m.height(), max(len(m.shown())-m.height(), 0))
		case "pgdown":
			m.back = max(m.back-m.height(), 0)
		case "end":
			m.back = 0
		}
	}
	return m, nil
}

func (m *model) observe(ev runner.Event) {
	set := func(status, reason string) {
		if i := slices.IndexFunc(m.jobs, func(r row) bool { return r.name == ev.Job }); i >= 0 {
			m.jobs[i].status, m.jobs[i].reason = status, reason
		}
	}
	switch ev.Type {
	case runner.EventPlan:
		for _, j := range ev.Jobs {
			m.jobs = append(m.jobs, row{name: j, status: "pending"})
		}
	case runner.EventStart:
		set("running", "")
	case runner.EventLine:
		// A tab has no width of its own here and would push the text off its line.
		m.lines = append(m.lines, line{ev.Job, strings.ReplaceAll(ev.Text, "\t", "    ")})
		if m.back > 0 && (m.chosen == 0 || m.jobs[m.chosen-1].name == ev.Job) {
			m.back++ // someone is reading: keep their place
		}
		if len(m.lines) > maxLines {
			m.lines = slices.Delete(m.lines, 0, maxLines/10)
			m.back = min(m.back, max(len(m.shown())-m.height(), 0))
		}
	case runner.EventFinish:
		set(ev.Status, ev.Reason)
	}
}

// shown is the output of the chosen job, or all of it.
func (m model) shown() []string {
	var out []string
	for _, l := range m.lines {
		switch {
		case m.chosen == 0:
			out = append(out, bold.Render(l.job)+" "+l.text)
		case m.jobs[m.chosen-1].name == l.job:
			out = append(out, l.text)
		}
	}
	return out
}

// height is how many rows are left under the title and over the footer.
func (m model) height() int { return max(m.h-4, 1) }

var (
	bold  = lipgloss.NewStyle().Bold(true)
	dim   = lipgloss.NewStyle().Faint(true)
	good  = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	bad   = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)
	amber = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
)

// mark is a job's sign. The word beside it says the same, for a terminal without
// colour and for a person who does not see it.
func (m model) mark(status string) string {
	if m.ascii {
		switch status {
		case report.StatusPass:
			return good.Render("+")
		case "running":
			return amber.Render(string(`|/-\`[m.tick%4]))
		case "pending", report.StatusSkipped, report.StatusCancelled:
			return dim.Render("-")
		case report.StatusFlaky:
			return amber.Render("!")
		}
		return bad.Render("x")
	}
	switch status {
	case report.StatusPass:
		return good.Render("✓")
	case "running":
		return amber.Render(string([]rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[m.tick%10]))
	case "pending", report.StatusSkipped, report.StatusCancelled:
		return dim.Render("·")
	case report.StatusFlaky:
		return amber.Render("!")
	}
	return bad.Render("✗")
}

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "probaci " + m.project
	return v
}

// render draws the screen, never wider or taller than the terminal.
func (m model) render() string {
	if m.w == 0 {
		return ""
	}
	left := min(max(m.w/3, 16), 38)
	jobs := []string{m.choice(0, "  all output")}
	for i, j := range m.jobs {
		jobs = append(jobs, m.choice(i+1, m.mark(j.status)+" "+j.name+dim.Render(" "+j.status)))
	}
	if from := max(m.chosen-m.height()+1, 0); from > 0 {
		jobs = jobs[from:]
	}
	out := m.shown()
	end := max(len(out)-m.back, 0)
	out = out[max(end-m.height(), 0):end]
	if m.chosen > 0 && len(out) == 0 {
		out = []string{dim.Render(m.jobs[m.chosen-1].reason)}
	}
	pane := func(width int, rows []string) string {
		cut := lipgloss.NewStyle().MaxWidth(width).Inline(true)
		for i := range rows {
			rows[i] = cut.Render(rows[i])
		}
		return lipgloss.NewStyle().Width(width).Height(m.height()).MaxHeight(m.height()).Render(strings.Join(rows, "\n"))
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, pane(left, jobs), "  ", pane(max(m.w-left-2, 1), out))
	one := lipgloss.NewStyle().MaxWidth(m.w).Inline(true)
	return one.Render(bold.Render("probaci")+" "+m.project+dim.Render(" "+m.tier)) + "\n\n" + body + "\n" + one.Render(m.footer())
}

func (m model) choice(i int, text string) string {
	if i == m.chosen {
		return bold.Render(">") + text
	}
	return " " + text
}

func (m model) footer() string {
	arrows := "↑↓"
	if m.ascii {
		arrows = "Up/Down"
	}
	keys := dim.Render("  " + arrows + " job  PgUp/PgDn scroll  q quit")
	switch {
	case m.leaving:
		return amber.Render("cancelling") + dim.Render("  waiting for the jobs to stop")
	case m.result == nil:
		done := 0
		for _, j := range m.jobs {
			if j.status != "pending" && j.status != "running" {
				done++
			}
		}
		return fmt.Sprintf("%d of %d done, %s", done, len(m.jobs), time.Since(m.started).Round(time.Second)) + dim.Render("  "+arrows+" job  PgUp/PgDn scroll  q cancel")
	case m.result.summary() == "":
		return bad.Render("no result: "+report.Plain(fmt.Sprint(m.result.Err))) + keys
	case m.result.Code == exitcode.Pass:
		return good.Render(m.result.summary()) + dim.Render(" in "+m.took.Round(time.Second).String()) + keys
	}
	return bad.Render(m.result.summary()) + dim.Render(" in "+m.took.Round(time.Second).String()) + keys
}
