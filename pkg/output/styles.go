// Package output provides reusable styling and responsive layout helpers for
// Netsieve's terminal user interface.
package output

import "github.com/charmbracelet/lipgloss"

// Brand tokens. Crail, Cloudy, Pampas, and White are the documented NetSieve
// palette; the state colors below are derived from them so semantic meaning is
// carried by hue rather than by weight alone.
const (
	crail       = "#C15F3C"
	crailDeep   = "#8C3F26" // Crail darkened for legibility on light terminals
	cloudy      = "#B1ADA1"
	cloudyDeep  = "#6F6C64" // Cloudy darkened for legibility on light terminals
	pampas      = "#F4F3EE"
	ink         = "#2B2A27" // Pampas inverted, used as light-terminal body text
	white       = "#FFFFFF"
	successLeaf = "#5F8C3F"
	successDeep = "#3F6127"
	warningGold = "#C1913C"
	warningDeep = "#8C6526"
)

// Every color is adaptive: a fixed light foreground such as Pampas is invisible
// on a light-background terminal, which made whole sections of the interface
// unreadable. Lip Gloss picks the Dark or Light variant from the detected
// terminal background.
var (
	colorPrimary   = lipgloss.AdaptiveColor{Dark: crail, Light: crailDeep}
	colorSecondary = lipgloss.AdaptiveColor{Dark: cloudy, Light: cloudyDeep}
	colorText      = lipgloss.AdaptiveColor{Dark: pampas, Light: ink}
	colorMuted     = lipgloss.AdaptiveColor{Dark: cloudy, Light: cloudyDeep}
	colorBorder    = lipgloss.AdaptiveColor{Dark: cloudy, Light: cloudyDeep}
	colorInverse   = lipgloss.AdaptiveColor{Dark: white, Light: white}
	colorSuccess   = lipgloss.AdaptiveColor{Dark: successLeaf, Light: successDeep}
	colorError     = lipgloss.AdaptiveColor{Dark: crail, Light: crailDeep}
	colorWarning   = lipgloss.AdaptiveColor{Dark: warningGold, Light: warningDeep}
)

// Shared styles. They are rebuilt by Apply so a detected terminal theme can
// change the border set without every view having to ask about it.
var (
	HeaderCardStyle        lipgloss.Style
	LogoStyle              lipgloss.Style
	InfoLabelStyle         lipgloss.Style
	InfoValueStyle         lipgloss.Style
	SectionTitleStyle      lipgloss.Style
	ConnectedBadgeStyle    lipgloss.Style
	DisconnectedBadgeStyle lipgloss.Style
	LogHeaderStyle         lipgloss.Style
	LogRowStyle            lipgloss.Style
	DetailBarStyle         lipgloss.Style
	SelectedLogRowStyle    lipgloss.Style
	CommandBoxStyle        lipgloss.Style
	CommandPromptStyle     lipgloss.Style
	FooterStyle            lipgloss.Style
	NotificationStyle      lipgloss.Style
	HelpStyle              lipgloss.Style
	ErrorStyle             lipgloss.Style
	SuccessStyle           lipgloss.Style
	WarningStyle           lipgloss.Style
	ModalStyle             lipgloss.Style
	SettingsStyle          lipgloss.Style
	MutedStyle             lipgloss.Style
	SuggestionStyle        lipgloss.Style
)

// buildStyles constructs every shared style from one border set.
func buildStyles(set borders) {
	HeaderCardStyle = lipgloss.NewStyle().
		Border(set.card).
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
		Foreground(colorInverse).
		Background(colorSuccess).
		Padding(0, 1)

	DisconnectedBadgeStyle = lipgloss.NewStyle().
		Bold(true).
		Foreground(colorInverse).
		Background(colorSecondary).
		Padding(0, 1)

	LogHeaderStyle = lipgloss.NewStyle().
		Bold(true).
		Foreground(colorPrimary).
		BorderBottom(true).
		BorderStyle(set.rule).
		BorderForeground(colorBorder).
		Padding(0, 1)

	LogRowStyle = lipgloss.NewStyle().
		Foreground(colorText).
		Padding(0, 1)

	DetailBarStyle = lipgloss.NewStyle().
		Foreground(colorMuted).
		BorderBottom(true).
		BorderStyle(set.rule).
		BorderForeground(colorBorder).
		Padding(0, 1)

	SelectedLogRowStyle = LogRowStyle.Copy().
		Bold(true).
		Foreground(colorInverse).
		Background(colorPrimary)

	CommandBoxStyle = lipgloss.NewStyle().
		Border(set.card).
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
		Border(set.emphasis).
		BorderForeground(colorSecondary).
		Foreground(colorText).
		Padding(1, 2)

	SettingsStyle = lipgloss.NewStyle().
		Border(set.card).
		BorderForeground(colorSecondary).
		Foreground(colorText).
		Padding(0, 1)

	MutedStyle = lipgloss.NewStyle().Foreground(colorMuted)

	SuggestionStyle = lipgloss.NewStyle().
		Border(set.card).
		BorderForeground(colorPrimary).
		Foreground(colorText).
		Padding(0, 1)
}

// HeaderCard returns the full-width style used for the sticky status card.
func HeaderCard(width int) lipgloss.Style {
	return outerWidth(HeaderCardStyle, width)
}

// Logo returns a width-constrained logo column style.
func Logo(width int) lipgloss.Style {
	return LogoStyle.Copy().Width(max(0, width))
}

// InfoPanel returns a width-constrained status information column style.
func InfoPanel(width int) lipgloss.Style {
	return lipgloss.NewStyle().Width(max(0, width)).Foreground(colorText)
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
