package output

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

const (
	stackedHeaderWidth = 34

	// GridColumnGap is the shared horizontal rhythm for tabular and
	// information-dense UI. Keeping it in one place prevents individual views
	// from drifting into arbitrary one-, two-, and three-space separators.
	GridColumnGap = 2
)

// HeaderColumns sizes the logo from its content instead of reserving a fixed
// fraction of the terminal. The information panel receives every remaining
// column and begins immediately after the logo.
func HeaderColumns(width int, logoContent string) (logoWidth, infoWidth int, stacked bool) {
	width = nonNegative(width)
	if width < stackedHeaderWidth {
		return width, width, true
	}
	logoWidth = nonNegative(lipgloss.Width(logoContent))
	if logoWidth > width {
		logoWidth = width
	}
	infoWidth = nonNegative(width - logoWidth - GridColumnGap)
	return logoWidth, infoWidth, false
}

// RenderHeader joins logo and information content horizontally on wide
// terminals and vertically on compact terminals.
func RenderHeader(width int, logoContent, infoContent string) string {
	contentWidth := ContentWidth(HeaderCardStyle, width)
	logoWidth, infoWidth, stacked := HeaderColumns(contentWidth, logoContent)
	logo := Logo(logoWidth).Render(logoContent)
	info := InfoPanel(infoWidth).Align(lipgloss.Left).Render(infoContent)

	var content string
	if stacked {
		content = lipgloss.JoinVertical(lipgloss.Left, logo, info)
	} else {
		content = lipgloss.JoinHorizontal(lipgloss.Top, logo, GridSeparator(), info)
	}
	return HeaderCard(width).Render(content)
}

// GridSeparator returns the shared gap between adjacent text-grid columns.
func GridSeparator() string {
	return strings.Repeat(" ", GridColumnGap)
}

// GridColumns distributes width evenly across count columns while reserving
// the shared gap between them. Any remainder is assigned from left to right so
// every rendered row has the same total width.
func GridColumns(width, count int) []int {
	if count <= 0 {
		return nil
	}
	width = nonNegative(width)
	available := nonNegative(width - GridColumnGap*(count-1))
	base := available / count
	remainder := available % count
	columns := make([]int, count)
	for index := range columns {
		columns[index] = base
		if index < remainder {
			columns[index]++
		}
	}
	return columns
}

// ResponsiveGridColumns returns the largest equal-column grid whose cells
// meet minColumnWidth, up to maxColumns. It always returns at least one column.
func ResponsiveGridColumns(width, minColumnWidth, maxColumns int) []int {
	if maxColumns < 1 {
		maxColumns = 1
	}
	if minColumnWidth < 1 {
		minColumnWidth = 1
	}
	for count := maxColumns; count > 1; count-- {
		columns := GridColumns(width, count)
		if len(columns) > 0 && columns[len(columns)-1] >= minColumnWidth {
			return columns
		}
	}
	return GridColumns(width, 1)
}

// JoinGridColumns joins already-sized cells with the shared grid gap.
func JoinGridColumns(columns ...string) string {
	return strings.Join(columns, GridSeparator())
}

func outerWidth(style lipgloss.Style, width int) lipgloss.Style {
	// Lip Gloss v0.9 treats padding as part of Width but adds borders outside
	// it, so only the border size is removed from the requested outer width.
	available := nonNegative(width - style.GetHorizontalBorderSize())
	return style.Copy().Width(available)
}

// ContentWidth returns the usable text width inside a style's padding and
// border for a requested outer width.
func ContentWidth(style lipgloss.Style, width int) int {
	return nonNegative(width - style.GetHorizontalFrameSize())
}

func nonNegative(value int) int {
	if value < 0 {
		return 0
	}
	return value
}
