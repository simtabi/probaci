package tui

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// once draws one red word and ends.
type once struct{}

func (once) Init() tea.Cmd                         { return tea.Quit }
func (m once) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (once) View() tea.View {
	return tea.NewView(lipgloss.NewStyle().Foreground(lipgloss.Color("#ff0000")).Render("word"))
}

func TestTheThemeDecidesAboutColour(t *testing.T) {
	for theme, want := range map[string]bool{"": true, "auto": true, "mono": false, "ascii": false} {
		var out bytes.Buffer
		look := Look{Theme: theme, RefreshHz: 60}
		// A terminal with every colour, so that only the theme can take it away.
		opts := append([]tea.ProgramOption{
			tea.WithInput(nil), tea.WithOutput(&out), tea.WithWindowSize(40, 5), tea.WithoutSignalHandler(),
			tea.WithEnvironment([]string{"TERM=xterm-256color", "COLORTERM=truecolor", "CLICOLOR_FORCE=1"}),
		}, look.options()...)
		if _, err := tea.NewProgram(once{}, opts...).Run(); err != nil {
			t.Fatal(err)
		}
		if s := out.String(); !strings.Contains(s, "word") || strings.Contains(s, "\x1b[38;") != want {
			t.Errorf("theme %q: colour wanted %v in %q", theme, want, s)
		}
	}
}
