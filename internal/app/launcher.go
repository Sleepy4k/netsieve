package app

import (
	"fmt"
	"io"
	"strings"

	"netsieve/internal/config"
	"netsieve/internal/tray"
	"netsieve/pkg/version"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type launchChoice struct {
	label      string
	listenAddr string
	useTray    bool
}

func buildChoices() []launchChoice {
	choices := []launchChoice{
		{
			label:      "Terminal UI (localhost only)",
			listenAddr: config.DefaultListenAddr,
			useTray:    false,
		},
		{
			label:      "Terminal UI (0.0.0.0:53 — all interfaces, required for mobile)",
			listenAddr: "0.0.0.0:53",
			useTray:    false,
		},
	}
	if tray.Supported() {
		choices = append(choices,
			launchChoice{
				label:      "Hide to Tray (localhost only)",
				listenAddr: config.DefaultListenAddr,
				useTray:    true,
			},
			launchChoice{
				label:      "Hide to Tray (0.0.0.0:53 — all interfaces, required for mobile)",
				listenAddr: "0.0.0.0:53",
				useTray:    true,
			},
		)
	}
	choices = append(choices, launchChoice{label: "Exit"})
	return choices
}

type launcherModel struct {
	choices  []launchChoice
	cursor   int
	selected *launchChoice
}

var (
	launcherBorderStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("208"))
	launcherTitleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255"))
	launcherSubStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	launcherCursorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	launcherItemStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).PaddingLeft(4)
	launcherHintStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("208"))
)

func (m launcherModel) Init() tea.Cmd { return nil }

func (m launcherModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.choices)-1 {
				m.cursor++
			}
		case "enter", " ":
			choice := m.choices[m.cursor]
			if choice.label == "Exit" {
				return m, tea.Quit
			}
			m.selected = &choice
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m launcherModel) View() string {
	ver := version.String()
	width := 44
	border := strings.Repeat("=", width)

	header := launcherBorderStyle.Render(border) + "\n"
	header += "  " + launcherTitleStyle.Render(fmt.Sprintf("NetSieve  (%s)", ver)) + "\n"
	header += "  " + launcherSubStyle.Render("DNS Proxy — choose how to start") + "\n"
	header += launcherBorderStyle.Render(border) + "\n"

	s := header + "\n"
	for i, choice := range m.choices {
		if i == m.cursor {
			s += launcherCursorStyle.Render(" > ") + launcherTitleStyle.Render(choice.label) + "\n"
		} else {
			s += launcherItemStyle.Render(choice.label) + "\n"
		}
	}
	s += "\n" + launcherHintStyle.Render("  ↑/↓ to move   Enter to select   Ctrl+C to quit")
	return s
}

// runLauncher shows a startup selection prompt and returns the chosen options.
// If the user quits without selecting, it returns false.
func runLauncher(stdout io.Writer) (listenAddr string, useTray bool, ok bool) {
	m := launcherModel{choices: buildChoices()}
	p := tea.NewProgram(m, tea.WithOutput(stdout))
	result, err := p.Run()
	if err != nil {
		fmt.Fprintf(stdout, "launcher error: %v\n", err)
		return "", false, false
	}
	final, _ := result.(launcherModel)
	if final.selected == nil {
		return "", false, false
	}
	return final.selected.listenAddr, final.selected.useTray, true
}
