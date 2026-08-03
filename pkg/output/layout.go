package output

import "github.com/charmbracelet/lipgloss"

const (
	compactHeaderWidth = 64
	minimumLogoWidth   = 14
	headerGap          = 2
)

// SplitHeader calculates the logo and information widths inside a header.
// Wide terminals reserve roughly one quarter for the logo; compact terminals
// stack the sections and therefore return the full width for both.
func SplitHeader(width int) (logoWidth, infoWidth int) {
	width = nonNegative(width)
	if width < compactHeaderWidth {
		return width, width
	}
	logoWidth = width / 4
	if logoWidth < minimumLogoWidth {
		logoWidth = minimumLogoWidth
	}
	infoWidth = width - logoWidth - headerGap
	if infoWidth < 0 {
		infoWidth = 0
	}
	return logoWidth, infoWidth
}

// RenderHeader joins logo and information content horizontally on wide
// terminals and vertically on compact terminals.
func RenderHeader(width int, logoContent, infoContent string) string {
	contentWidth := innerWidth(HeaderCardStyle, width)
	logoWidth, infoWidth := SplitHeader(contentWidth)
	logo := Logo(logoWidth).Render(logoContent)
	info := InfoPanel(infoWidth).Render(infoContent)

	var content string
	if contentWidth < compactHeaderWidth {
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
