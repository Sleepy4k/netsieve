package tui

import "github.com/charmbracelet/lipgloss"

var (
	TitleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#00FFAA")).
			MarginBottom(1)
	StatusConnected = lipgloss.NewStyle().
			Bold(true).
			Background(lipgloss.Color("#00875F")).
			Foreground(lipgloss.Color("#FFFFFF")).
			Padding(0, 1)
	StatusDisconnected = lipgloss.NewStyle().
				Bold(true).
				Background(lipgloss.Color("#D7005F")).
				Foreground(lipgloss.Color("#FFFFFF")).
				Padding(0, 1)
	BoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			Padding(1, 2).
			BorderForeground(lipgloss.Color("#5F5FD7"))
	ErrorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FF5F5F")).
			Bold(true)
	SubtleStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#8A8A8A"))
	ActiveChoiceStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#00FFFF")).
				Bold(true)
	HelpStyle = lipgloss.NewStyle().Faint(true)
)
