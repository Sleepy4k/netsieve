package output

import "github.com/charmbracelet/lipgloss"

const (
	stackedHeaderWidth = 34
	headerGap          = 2
)

// HeaderColumns sizes the logo from its content instead of reserving a fixed
// fraction of the terminal. The information panel receives every remaining
// column and is aligned to the right edge.
func HeaderColumns(width int, logoContent string) (logoWidth, infoWidth int, stacked bool) {
	width = nonNegative(width)
	if width < stackedHeaderWidth {
		return width, width, true
	}
	logoWidth = nonNegative(lipgloss.Width(logoContent))
	if logoWidth > width {
		logoWidth = width
	}
	infoWidth = nonNegative(width - logoWidth - headerGap)
	return logoWidth, infoWidth, false
}

// RenderHeader joins logo and information content horizontally on wide
// terminals and vertically on compact terminals.
func RenderHeader(width int, logoContent, infoContent string) string {
	contentWidth := innerWidth(HeaderCardStyle, width)
	logoWidth, infoWidth, stacked := HeaderColumns(contentWidth, logoContent)
	logo := Logo(logoWidth).Render(logoContent)
	info := InfoPanel(infoWidth).Align(lipgloss.Right).Render(infoContent)

	var content string
	if stacked {
		info = InfoPanel(infoWidth).Align(lipgloss.Left).Render(infoContent)
		content = lipgloss.JoinVertical(lipgloss.Left, logo, info)
	} else {
		content = lipgloss.JoinHorizontal(lipgloss.Top, logo, "  ", info)
	}
	return HeaderCard(width).Render(content)
}

func outerWidth(style lipgloss.Style, width int) lipgloss.Style {
	// Lip Gloss v0.9 treats padding as part of Width but adds borders outside
	// it, so only the border size is removed from the requested outer width.
	available := nonNegative(width - style.GetHorizontalBorderSize())
	return style.Copy().Width(available)
}

func innerWidth(style lipgloss.Style, width int) int {
	return nonNegative(width - style.GetHorizontalFrameSize())
}

func nonNegative(value int) int {
	if value < 0 {
		return 0
	}
	return value
}
