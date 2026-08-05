package output

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Responsive width breakpoints. Views consult these instead of embedding their
// own literals, so the header, query table, forms, and reports reflow together
// rather than each at its own arbitrary threshold.
const (
	// WidthStackedHeader is the width below which the logo stacks above the
	// runtime grid instead of sitting beside it.
	WidthStackedHeader = 34
	// WidthInlineField is the narrowest width where a form label and its value
	// fit on one line.
	WidthInlineField = 42
	// WidthLatency is the narrowest width that also shows query latency.
	WidthLatency = 62
	// WidthClient additionally shows the requesting client address.
	WidthClient = 86
	// WidthFullLogo is the narrowest width where the full ASCII logo fits
	// beside the runtime information grid.
	WidthFullLogo = 92
	// WidthDetailed additionally shows request and response payload sizes.
	WidthDetailed = 124
	// WidthTrace additionally shows where each answer came from: the blocklist
	// rule that matched, the cache, or the upstream resolver.
	WidthTrace = 150

	// GridColumnGap is the shared horizontal rhythm for tabular and
	// information-dense UI. Keeping it in one place prevents individual views
	// from drifting into arbitrary one-, two-, and three-space separators.
	GridColumnGap = 2
)

// GridPreset describes one information grid's rhythm: how narrow a cell may get
// before columns are dropped, how many columns to attempt, and how much room the
// labels reserve. Naming the combinations keeps callers from passing bare
// numeric tuples that are impossible to read at the call site.
type GridPreset struct {
	MinColumnWidth int
	MaxColumns     int
	LabelWidth     int
}

var (
	// HeaderGrid is the paired status fields inside the header card.
	HeaderGrid = GridPreset{MinColumnWidth: 19, MaxColumns: 2, LabelWidth: 10}
	// HeaderRowGrid is a single full-width header row such as the endpoint.
	HeaderRowGrid = GridPreset{MinColumnWidth: 19, MaxColumns: 1, LabelWidth: 10}
	// DetailGrid is the runtime strip above the live query log.
	DetailGrid = GridPreset{MinColumnWidth: 20, MaxColumns: 3, LabelWidth: 10}
	// RuntimeGrid is the wider runtime section of the /status report.
	RuntimeGrid = GridPreset{MinColumnWidth: 34, MaxColumns: 2, LabelWidth: 17}
	// UsageGrid is the dense counter section of the /status report.
	UsageGrid = GridPreset{MinColumnWidth: 25, MaxColumns: 4, LabelWidth: 17}
)

// HeaderColumns sizes the logo from its content instead of reserving a fixed
// fraction of the terminal. The information panel receives every remaining
// column and begins immediately after the logo.
func HeaderColumns(width int, logoContent string) (logoWidth, infoWidth int, stacked bool) {
	width = max(0, width)
	if width < WidthStackedHeader {
		return width, width, true
	}
	logoWidth = max(0, lipgloss.Width(logoContent))
	if logoWidth > width {
		logoWidth = width
	}
	infoWidth = max(0, width-logoWidth-GridColumnGap)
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
	width = max(0, width)
	available := max(0, width-GridColumnGap*(count-1))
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
	available := max(0, width-style.GetHorizontalBorderSize())
	return style.Copy().Width(available)
}

// ContentWidth returns the usable text width inside a style's padding and
// border for a requested outer width.
func ContentWidth(style lipgloss.Style, width int) int {
	return max(0, width-style.GetHorizontalFrameSize())
}
