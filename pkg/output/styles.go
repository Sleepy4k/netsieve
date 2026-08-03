// Package output provides reusable styling and responsive layout helpers for
// Netsieve's terminal user interface.
package output

import "github.com/charmbracelet/lipgloss"

const (
	colorPrimary   = lipgloss.Color("#C15F3C") // Crail
	colorSecondary = lipgloss.Color("#B1ADA1") // Cloudy
	colorText      = lipgloss.Color("#F4F3EE") // Pampas
	colorMuted     = lipgloss.Color("#B1ADA1") // Cloudy
	colorBorder    = lipgloss.Color("#B1ADA1") // Cloudy
	colorSuccess   = lipgloss.Color("#C15F3C") // Crail
	colorError     = lipgloss.Color("#C15F3C") // Crail
	colorWarning   = lipgloss.Color("#B1ADA1") // Cloudy
)

var (
	HeaderCardStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Foreground(colorText).
			Padding(0, 1)

	LogoStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary).
			Align(lipgloss.Left)

	InfoLabelStyle = lipgloss.NewStyle().
			Foreground(colorMuted)

	InfoValueStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorText)

	SectionTitleStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorPrimary)

	ConnectedBadgeStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#FFFFFF")).
				Background(colorSuccess).
				Padding(0, 1)

	DisconnectedBadgeStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#FFFFFF")).
				Background(colorSecondary).
				Padding(0, 1)

	LogHeaderStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary).
			BorderBottom(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(colorBorder).
			Padding(0, 1)

	LogRowStyle = lipgloss.NewStyle().
			Foreground(colorText).
			Padding(0, 1)

	DetailBarStyle = lipgloss.NewStyle().
			Foreground(colorMuted).
			BorderBottom(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(colorBorder).
			Padding(0, 1)

	SelectedLogRowStyle = LogRowStyle.Copy().
				Bold(true).
				Foreground(lipgloss.Color("#FFFFFF")).
				Background(colorPrimary)

	CommandBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Foreground(colorText).
			Padding(0, 1)

	CommandPromptStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorPrimary)

	FooterStyle = lipgloss.NewStyle().
			Foreground(colorMuted).
			Padding(0, 1)

	NotificationStyle = lipgloss.NewStyle().
				Foreground(colorMuted).
				Align(lipgloss.Left).
				Padding(0, 1)

	HelpStyle = lipgloss.NewStyle().
			Foreground(colorMuted).
			Faint(true)

	ErrorStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorError)

	SuccessStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorSuccess)

	WarningStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorWarning)

	ModalStyle = lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(colorSecondary).
			Foreground(colorText).
			Padding(1, 2)

	SettingsStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorSecondary).
			Foreground(colorText).
			Padding(0, 1)

	MutedStyle = lipgloss.NewStyle().Foreground(colorMuted)

	SuggestionStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorPrimary).
			Foreground(colorText).
			Padding(0, 1)
)

// HeaderCard returns the full-width style used for the sticky status card.
func HeaderCard(width int) lipgloss.Style {
	return outerWidth(HeaderCardStyle, width)
}

// Logo returns a width-constrained logo column style.
func Logo(width int) lipgloss.Style {
	return LogoStyle.Copy().Width(nonNegative(width))
}

// InfoPanel returns a width-constrained status information column style.
func InfoPanel(width int) lipgloss.Style {
	return lipgloss.NewStyle().Width(nonNegative(width)).Foreground(colorText)
}

// StatusBadge returns the connected or disconnected status badge style.
func StatusBadge(connected bool) lipgloss.Style {
	if connected {
		return ConnectedBadgeStyle.Copy()
	}
	return DisconnectedBadgeStyle.Copy()
}

// LogHeader returns a full-width query-log header style.
func LogHeader(width int) lipgloss.Style {
	return outerWidth(LogHeaderStyle, width)
}

// LogRow returns a full-width query row style.
func LogRow(width int, selected bool) lipgloss.Style {
	if selected {
		return outerWidth(SelectedLogRowStyle, width)
	}
	return outerWidth(LogRowStyle, width)
}

// DetailBar returns the full-width runtime detail strip above the live rows.
func DetailBar(width int) lipgloss.Style {
	return outerWidth(DetailBarStyle, width)
}

// CommandBox returns a full-width command input style. A focused command box
// uses the primary accent to make input mode apparent.
func CommandBox(width int, focused bool) lipgloss.Style {
	style := CommandBoxStyle.Copy()
	if focused {
		style = style.BorderForeground(colorPrimary)
	}
	return outerWidth(style, width)
}

// Footer returns a full-width keyboard-help style.
func Footer(width int) lipgloss.Style {
	return outerWidth(FooterStyle, width)
}

// Notification returns the right-aligned line immediately above the command
// input.
func Notification(width int) lipgloss.Style {
	return outerWidth(NotificationStyle, width)
}

// Modal returns a centered modal style bounded by the available width.
func Modal(width int) lipgloss.Style {
	return outerWidth(ModalStyle, width).Align(lipgloss.Left)
}

// SettingsPanel returns a responsive style for the settings form.
func SettingsPanel(width int) lipgloss.Style {
	return outerWidth(SettingsStyle, width)
}

// StatusPanel returns the full-width report container used by /status.
func StatusPanel(width int) lipgloss.Style {
	return outerWidth(SettingsStyle, width)
}

// Suggestion returns the inline slash-command recommendation card style.
func Suggestion(width int) lipgloss.Style {
	return outerWidth(SuggestionStyle, width)
}
