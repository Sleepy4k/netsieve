package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"netsieve/internal/blocklist"
	"netsieve/internal/dns"
	"netsieve/internal/proxy"
	"netsieve/pkg/output"
	"netsieve/pkg/platform"
	"netsieve/pkg/version"

	"github.com/charmbracelet/lipgloss"
)

const (
	maximumSuggestions = 5

	// Fallbacks for the frames rendered before the first tea.WindowSizeMsg.
	defaultTerminalWidth  = 80
	defaultTerminalHeight = 24

	// The status report renders inside a bordered panel, so two of its rows are
	// chrome rather than content.
	statusPanelChromeRows = 2
)

// frame holds one screen's measured chrome. Rendering and scrolling both read it
// so they always agree on how many rows are actually visible; deriving the
// viewport from a hardcoded chrome height silently mismeasured whenever the
// header stacked on a narrow terminal.
type frame struct {
	width      int
	height     int
	header     string
	bottom     string
	mainHeight int
}

// measureFrame renders the fixed chrome and reports the space left for the main
// area. The bottom block is measured twice when the command bar is focused
// because the suggestion card is only shown if it fits above the minimum main
// area, and its own height depends on how many rows are left.
func (model *Model) measureFrame() frame {
	width := model.contentWidth()
	height := model.contentHeight()

	header := model.header(width)
	bottom := model.bottomView(width, 0)
	if model.mode == modeCommand {
		const minimumMainHeight = 3
		extraHeight := height - lipgloss.Height(header) - lipgloss.Height(bottom) - minimumMainHeight
		if extraHeight >= 4 {
			bottom = model.bottomView(width, min(maximumSuggestions, extraHeight-3))
		}
	}
	return frame{
		width:      width,
		height:     height,
		header:     header,
		bottom:     bottom,
		mainHeight: max(1, height-lipgloss.Height(header)-lipgloss.Height(bottom)),
	}
}

// logRowCapacity is the number of query rows that fit below the runtime detail
// strip and the table heading.
func (model *Model) logRowCapacity(view frame) int {
	chrome := lipgloss.Height(model.runtimeDetailView(view.width)) +
		lipgloss.Height(output.LogHeader(view.width).Render(model.logHeader(view.width)))
	return max(1, view.mainHeight-chrome)
}

// statusRowCapacity is the number of report lines visible inside the /status
// panel.
func (model *Model) statusRowCapacity(view frame) int {
	return max(1, view.mainHeight-statusPanelChromeRows)
}

const fullLogo = ` _   _      _   ____  _
| \ | | ___| |_/ ___|(_) _____   _____
|  \| |/ _ \ __\___ \| |/ _ \ \ / / _ \
| |\  |  __/ |_ ___) | |  __/\ V /  __/
|_| \_|\___|\__|____/|_|\___| \_/ \___|`

const compactLogo = ` _  _ ___
| \| / __|
| .` + "`" + ` \__ \
|_|\_|___/`

type informationItem struct {
	label       string
	value       string
	renderValue func(string) string
}

func (model *Model) View() string {
	screen := model.measureFrame()
	view := strings.Join([]string{
		screen.header,
		model.mainView(screen),
		screen.bottom,
	}, "\n")
	if lipgloss.Height(view) > screen.height {
		view = trimScreenMiddle(view, screen.height,
			lipgloss.Height(screen.header), lipgloss.Height(screen.bottom))
	}
	return view
}

func (model *Model) bottomView(width, suggestionLimit int) string {
	parts := make([]string, 0, 4)
	if suggestions := model.suggestionView(width, suggestionLimit); suggestions != "" {
		parts = append(parts, suggestions)
	}
	parts = append(parts,
		model.notificationView(width),
		model.commandInputView(width),
		model.helpView(width),
	)
	return strings.Join(parts, "\n")
}

func (model *Model) header(width int) string {
	snapshot := model.snapshot
	state, connectedBadge := connectionState(snapshot)
	latency := model.latencyLabel()
	queries := model.displayedQueryTotal()

	logo := compactLogo
	if width >= output.WidthFullLogo {
		logo = fullLogo
	}
	contentWidth := max(1, output.ContentWidth(output.HeaderCardStyle, width))
	_, infoWidth, _ := output.HeaderColumns(contentWidth, logo)
	infoWidth = max(1, infoWidth)

	network := fmt.Sprintf("%s @ %s", valueOr(snapshot.Adapter, "unknown"), valueOr(snapshot.ListenAddr, "not bound"))
	probe := snapshot.Settings.LatencyCheckDomain + snapshot.Settings.LatencyCheckPath
	lines := []string{
		renderInformationCell(informationItem{label: "Endpoint", value: snapshot.Endpoint}, infoWidth, output.HeaderRowGrid.LabelWidth),
		renderInformationCell(informationItem{label: "Network", value: network}, infoWidth, output.HeaderRowGrid.LabelWidth),
		renderInformationCell(informationItem{label: "Probe", value: probe}, infoWidth, output.HeaderRowGrid.LabelWidth),
	}
	lines = append(lines, renderInformationGrid([]informationItem{
		{
			label: "Status",
			value: state,
			renderValue: func(value string) string {
				return output.StatusBadge(connectedBadge).Padding(0).Render(value)
			},
		},
		{label: "Queries", value: fmt.Sprintf("%d", queries)},
	}, infoWidth, output.HeaderGrid)...)
	lines = append(lines, renderInformationGrid([]informationItem{
		{label: "Latency", value: latency},
		{label: "DNS route", value: snapshot.DNSState.String()},
	}, infoWidth, output.HeaderGrid)...)
	info := strings.Join(lines, "\n")
	return output.RenderHeader(width, logo, info)
}

func connectionState(snapshot proxy.Snapshot) (string, bool) {
	if snapshot.Connected {
		return "ACTIVE", true
	}
	if snapshot.DNSState != proxy.StateOriginal {
		return "RESTORING", false
	}
	if snapshot.Running {
		return "IDLE", false
	}
	return "DISCONNECTED", false
}

func (model *Model) latencyLabel() string {
	snapshot := model.snapshot
	if model.checking {
		return "checking..."
	}
	if snapshot.LatencyErr != nil || snapshot.Latency < 0 {
		return "unreachable"
	}
	if snapshot.Latency > 0 {
		return fmt.Sprintf("%d ms", snapshot.Latency.Milliseconds())
	}
	return "-"
}

func (model *Model) mainView(screen frame) string {
	width, height := screen.width, screen.mainHeight
	displayMode := model.mode
	if displayMode == modeCommand {
		displayMode = model.commandReturn
	}
	if model.mode == modeConfirmExit {
		return fitBlock(output.Modal(width).Render(
			"Are you sure you want to exit? (y/N)\n\n"+
				"System DNS will be restored before the proxy stops.\n"+
				"Press y to confirm, or n / Esc / Enter to cancel.",
		), width, height)
	}
	if displayMode == modeSettings {
		return fitBlock(model.settingsView(width), width, height)
	}
	if model.helpOpen {
		return fitBlock(model.helpModalView(screen), width, height)
	}
	if displayMode == modeStatus {
		return model.statusView(screen)
	}

	details := model.runtimeDetailView(width)
	header := output.LogHeader(width).Render(model.logHeader(width))
	lines := []string{details, header}
	start, end := model.visibleRange(model.logRowCapacity(screen))
	if start == end {
		lines = append(lines, output.MutedStyle.Render("No DNS queries yet - connect and the live log will appear here."))
	} else {
		for index := start; index < end; index++ {
			selected := index == model.selected
			lines = append(lines, output.LogRow(width, selected).Render(model.logRow(width, model.logs[index])))
		}
	}
	return fitBlock(strings.Join(lines, "\n"), width, height)
}

func (model *Model) runtimeDetailView(width int) string {
	snapshot := model.snapshot
	details := []informationItem{
		{label: "Adapter", value: valueOr(snapshot.Adapter, "unknown")},
		{label: "Listener", value: valueOr(snapshot.ListenAddr, "not bound")},
		{label: "DNS route", value: snapshot.DNSState.String()},
		{label: "Proxy", value: runningLabel(snapshot.Running)},
		{label: "Probe", value: snapshot.Settings.LatencyCheckDomain + snapshot.Settings.LatencyCheckPath},
		{label: "Interval", value: intervalLabel(snapshot.Settings.LatencyInterval)},
	}
	innerWidth := max(1, output.ContentWidth(output.DetailBarStyle, width))
	lines := renderInformationGrid(details, innerWidth, output.DetailGrid)
	return output.DetailBar(width).Render(strings.Join(lines, "\n"))
}

func (model *Model) notificationView(width int) string {
	message := model.status
	style := output.MutedStyle
	if model.err != nil {
		message = "Error - " + model.err.Error()
		style = output.ErrorStyle
	}
	if strings.TrimSpace(message) == "" {
		message = " "
	}
	message = clip(message, max(1, width-2))
	return output.Notification(width).Render(style.Render(message))
}

func (model *Model) commandInputView(width int) string {
	var value string
	focused := model.mode == modeCommand
	if focused {
		value = renderBuffer(model.command, max(1, width-6))
	} else if model.busy {
		value = model.operation + "..."
	} else {
		value = "Type / for commands"
	}
	content := output.CommandPromptStyle.Render("> ") + value
	return output.CommandBox(width, focused).Render(content)
}

func (model *Model) suggestionView(width, limit int) string {
	if model.mode != modeCommand || limit < 1 {
		return ""
	}
	matches := model.commandMatches()
	if len(matches) == 0 {
		return ""
	}
	input := strings.TrimSpace(model.command.String())
	if len(matches) == 1 && input == matches[0].name {
		return ""
	}
	if limit > len(matches) {
		limit = len(matches)
	}
	selected := model.suggestion
	if selected < 0 || selected >= len(matches) {
		selected = 0
	}
	start := 0
	if selected >= limit {
		start = selected - limit + 1
	}
	if start+limit > len(matches) {
		start = len(matches) - limit
	}
	end := start + limit
	innerWidth := max(1, output.ContentWidth(output.SuggestionStyle, width))
	rows := make([]string, 0, limit)
	nameWidth := 0
	for _, option := range matches {
		nameWidth = max(nameWidth, lipgloss.Width(option.display()))
	}
	nameWidth = min(nameWidth, max(4, innerWidth/4))
	counterWidth := len(fmt.Sprintf("[%d/%d]", len(matches), len(matches)))
	for index := start; index < end; index++ {
		option := matches[index]
		marker := " "
		if index == selected {
			marker = ">"
		}
		counter := fmt.Sprintf("[%d/%d]", index+1, len(matches))
		descriptionWidth := innerWidth - 1 - nameWidth - counterWidth - output.GridColumnGap*3
		if descriptionWidth < 1 {
			compactWidth := max(1, innerWidth-1-counterWidth-output.GridColumnGap*2)
			name := fit(option.display(), compactWidth)
			if index == selected {
				name = output.CommandPromptStyle.Render(name)
			}
			rows = append(rows, output.JoinGridColumns(
				marker,
				name,
				fitRight(counter, counterWidth),
			))
			continue
		}

		name := fit(option.display(), nameWidth)
		if index == selected {
			name = output.CommandPromptStyle.Render(name)
		}
		rows = append(rows, output.JoinGridColumns(
			marker,
			name,
			output.MutedStyle.Render(fit(option.description, descriptionWidth)),
			output.MutedStyle.Render(fitRight(counter, counterWidth)),
		))
	}
	return output.Suggestion(width).Render(strings.Join(rows, "\n"))
}

func (model *Model) helpView(width int) string {
	segments := []string{"[j/k] Scroll Log", "[/] Commands", "[?] Help", "[q] Quit", "NetSieve " + version.Version}
	switch model.mode {
	case modeCommand:
		segments = []string{"Tab / Enter complete", "Up / Down choose and scroll", "Enter again executes", "Esc cancel"}
	case modeSettings:
		segments = []string{"Tab / Shift+Tab switch field", "Ctrl+S save", "Esc cancel"}
	case modeStatus:
		segments = []string{"j/k or arrows scroll report", "/ commands", "Esc logs", "q quit"}
	case modeConfirmExit:
		segments = []string{"y confirm exit", "n / Esc / Enter cancel"}
	}
	text := strings.Join(segments, output.GridSeparator())
	return output.Footer(width).Render(output.HelpStyle.Render(clip(text, max(1, width-2))))
}

func (model *Model) settingsView(width int) string {
	innerWidth := max(1, output.ContentWidth(output.SettingsStyle, width))
	lines := []string{output.SectionTitleStyle.Render("SETTINGS"), ""}
	for index, field := range settingsFields {
		if index >= len(model.settings.values) {
			break
		}
		lines = append(lines, renderSettingsField(
			field.label, model.settings.values[index],
			index == model.settings.active, innerWidth)...)
	}
	lines = append(lines, "", output.MutedStyle.Render(clip(
		"Values are validated before they reach the running proxy.", innerWidth,
	)))
	return output.SettingsPanel(width).Render(strings.Join(lines, "\n"))
}

func renderSettingsField(label string, value textBuffer, active bool, width int) []string {
	width = max(1, width)
	marker := " "
	if active {
		marker = output.CommandPromptStyle.Render(">")
	}

	if width < output.WidthInlineField {
		indentWidth := min(width, 1+output.GridColumnGap)
		labelWidth := max(1, width-indentWidth)
		labelLine := output.JoinGridColumns(marker, fit(label+":", labelWidth))
		labelLine = fit(labelLine, width)

		valueWidth := max(1, width-indentWidth)
		fieldValue := value.String()
		if active {
			fieldValue = renderBuffer(value, valueWidth)
		} else {
			fieldValue = clip(fieldValue, valueWidth)
		}
		valueLine := strings.Repeat(" ", indentWidth) + fit(fieldValue, valueWidth)
		return []string{fit(labelLine, width), fit(valueLine, width)}
	}

	fieldWidth := max(1, width-1-output.GridColumnGap)
	labelWidth := min(22, max(14, fieldWidth/3))
	valueWidth := max(1, fieldWidth-labelWidth-output.GridColumnGap)
	fieldValue := value.String()
	if active {
		fieldValue = renderBuffer(value, valueWidth)
	} else {
		fieldValue = clip(fieldValue, valueWidth)
	}
	return []string{output.JoinGridColumns(
		marker,
		fit(label+":", labelWidth),
		fit(fieldValue, valueWidth),
	)}
}

// helpModalView renders the same command table the suggestion bar completes
// from, so a new command cannot appear in one and be missing from the other.
//
// The modal has no scrollbar, so on a short terminal it sheds its explanatory
// note and then its spacing rather than letting the command list be clipped:
// a hidden command is worse than a cramped one.
func (model *Model) helpModalView(screen frame) string {
	style := output.Modal(screen.width)
	innerWidth := max(1, output.ContentWidth(output.ModalStyle, screen.width))
	budget := max(1, screen.mainHeight-style.GetVerticalFrameSize())

	// One heading row is always present, so the command grid gets what is left.
	cells := output.ResponsiveGridColumns(innerWidth, helpMinimumCellWidth,
		helpColumnCount(len(commandOptions), budget-1))
	commands := renderHelpGrid(commandOptions, cells)

	lines := append([]string{output.SectionTitleStyle.Render("COMMANDS"), ""}, commands...)
	note := output.MutedStyle.Render(clip(
		"Filtering works at the DNS layer: a blocked domain is never resolved. "+
			"Hiding page elements and pop-ups needs a browser extension.", innerWidth))

	switch {
	case len(lines)+2 <= budget:
		lines = append(lines, "", note)
	case len(lines) > budget:
		// Drop the spacer under the heading before losing a command.
		lines = append(lines[:1], commands...)
	}
	if len(lines) > budget {
		style = style.Padding(0, 2)
	}
	return style.Render(strings.Join(lines, "\n"))
}

// helpMinimumCellWidth is the narrowest a command cell may become before the
// grid falls back to fewer columns.
const helpMinimumCellWidth = 30

// helpColumnCount is the fewest columns whose rows fit the available height.
// The modal cannot scroll, so a short terminal gets a denser grid rather than a
// list with its last commands cut off.
func helpColumnCount(commands, budget int) int {
	const maximumColumns = 3
	for columns := 1; columns < maximumColumns; columns++ {
		if (commands+columns-1)/columns <= budget {
			return columns
		}
	}
	return maximumColumns
}

func renderHelpGrid(options []commandOption, cells []int) []string {
	if len(cells) == 0 {
		return nil
	}
	nameWidth := 0
	for _, option := range options {
		nameWidth = max(nameWidth, lipgloss.Width(option.display()))
	}
	nameWidth = min(nameWidth, max(1, cells[0]/2))

	rows := make([]string, 0, (len(options)+len(cells)-1)/len(cells))
	for start := 0; start < len(options); start += len(cells) {
		row := make([]string, len(cells))
		for column, cellWidth := range cells {
			index := start + column
			if index >= len(options) {
				row[column] = strings.Repeat(" ", cellWidth)
				continue
			}
			descriptionWidth := max(1, cellWidth-nameWidth-output.GridColumnGap)
			row[column] = output.JoinGridColumns(
				fit(options[index].display(), nameWidth),
				fit(options[index].description, descriptionWidth),
			)
		}
		rows = append(rows, output.JoinGridColumns(row...))
	}
	return rows
}

// logColumn is one query-log column. Exactly one column is flexible and
// absorbs whatever width the fixed columns leave.
type logColumn struct {
	heading  string
	width    int
	flexible bool
}

type logLayout struct {
	columns []logColumn
	widths  []int
}

// queryLogLayout reveals more of each query as the terminal grows: latency at
// WidthLatency, the client address at WidthClient, and payload sizes at
// WidthDetailed. Below WidthLatency the remaining columns tighten so the domain
// keeps as much room as possible.
func queryLogLayout(width int) logLayout {
	columns := []logColumn{
		{heading: "TIME", width: 8},
		{heading: "TYPE", width: 7},
		{heading: "DOMAIN", flexible: true},
		{heading: "STATUS", width: 9},
	}
	switch {
	case width >= output.WidthTrace:
		columns = append(columns,
			logColumn{heading: "LATENCY", width: 8},
			logColumn{heading: "CLIENT", width: 20},
			logColumn{heading: "REQ/RESP", width: 13},
			logColumn{heading: "SOURCE", width: 22})
	case width >= output.WidthDetailed:
		columns = append(columns,
			logColumn{heading: "LATENCY", width: 8},
			logColumn{heading: "CLIENT", width: 20},
			logColumn{heading: "REQ/RESP", width: 13})
	case width >= output.WidthClient:
		columns = append(columns,
			logColumn{heading: "LATENCY", width: 8},
			logColumn{heading: "CLIENT", width: 18})
	case width >= output.WidthLatency:
		columns = append(columns, logColumn{heading: "LATENCY", width: 8})
	default:
		columns[1].width = 6
		columns[3].width = 8
	}

	contentWidth := max(1, output.ContentWidth(output.LogRowStyle, width))
	fixed := output.GridColumnGap * (len(columns) - 1)
	for _, column := range columns {
		fixed += column.width
	}
	widths := make([]int, len(columns))
	for index, column := range columns {
		widths[index] = column.width
		if column.flexible {
			widths[index] = max(1, contentWidth-fixed)
		}
	}
	return logLayout{columns: columns, widths: widths}
}

func (layout logLayout) headings() []string {
	headings := make([]string, len(layout.columns))
	for index, column := range layout.columns {
		headings[index] = column.heading
	}
	return headings
}

func (model *Model) logHeader(width int) string {
	layout := queryLogLayout(width)
	return formatColumns(layout.headings(), layout.widths)
}

func (model *Model) logRow(width int, event dns.QueryEvent) string {
	layout := queryLogLayout(width)
	values := make([]string, 0, len(layout.columns))
	for _, column := range layout.columns {
		values = append(values, logCellValue(column.heading, event))
	}
	return formatColumns(values, layout.widths)
}

// logCellValue keeps the rendered value tied to its heading, so adding or
// reordering a column cannot silently shift the data under the headings.
func logCellValue(heading string, event dns.QueryEvent) string {
	switch heading {
	case "TIME":
		return event.Time.Local().Format("15:04:05")
	case "TYPE":
		return event.Type
	case "DOMAIN":
		return event.Domain
	case "STATUS":
		return string(event.Outcome())
	case "LATENCY":
		// A locally answered query has no meaningful round trip, so the cell
		// says where the answer came from instead of reporting a near-zero time.
		switch {
		case event.Status == dns.QueryBlocked:
			return "rule"
		case event.Cached:
			return "cache"
		case event.Duration <= 0:
			return "-"
		default:
			return fmt.Sprintf("%dms", event.Duration.Milliseconds())
		}
	case "CLIENT":
		return event.Client
	case "REQ/RESP":
		return fmt.Sprintf("%s/%s",
			formatBytes(uint64(max(0, event.RequestSize)), true),
			formatBytes(uint64(max(0, event.ResponseSize)), true))
	case "SOURCE":
		switch {
		case event.Rule != "":
			return event.Rule
		case event.Cached:
			return "cache"
		case event.Status == dns.QuerySuccess:
			return "upstream"
		default:
			return ""
		}
	default:
		return ""
	}
}

func formatColumns(values []string, widths []int) string {
	columns := make([]string, 0, len(widths))
	for index, width := range widths {
		value := ""
		if index < len(values) {
			value = values[index]
		}
		columns = append(columns, fit(value, width))
	}
	return output.JoinGridColumns(columns...)
}

func (model *Model) statusView(screen frame) string {
	lines := model.statusLines(screen.width)
	if screen.mainHeight < 3 {
		return fitBlock(strings.Join(lines, "\n"), screen.width, screen.mainHeight)
	}
	visibleRows := model.statusRowCapacity(screen)
	start := min(model.statusScroll, max(0, len(lines)-visibleRows))
	end := min(len(lines), start+visibleRows)
	visible := append([]string(nil), lines[start:end]...)
	for len(visible) < visibleRows {
		visible = append(visible, "")
	}
	return output.StatusPanel(screen.width).Render(strings.Join(visible, "\n"))
}

func (model *Model) statusLines(width int) []string {
	snapshot := model.snapshot
	stats := model.displayedStats()
	queries := model.displayedQueryTotal()
	if stats.Received < queries {
		stats.Received = queries
	}
	// Upstream blocks arrive as successful exchanges carrying NXDOMAIN, so they
	// are carved out of Succeeded; local rule blocks have their own counter.
	upstreamBlocked := min(model.usage.blockedUpstream, stats.Succeeded)
	blocked := stats.Blocked + upstreamBlocked
	passed := stats.Succeeded - upstreamBlocked
	completed := stats.Succeeded + stats.Blocked + stats.Failed + stats.Dropped
	pending := subtractUint64(stats.Received, completed)
	completionRate := percentage(completed, stats.Received)
	avgLatency := time.Duration(0)
	if model.usage.latencyCount > 0 {
		avgLatency = model.usage.latencyTotal / time.Duration(model.usage.latencyCount)
	}
	startedAt := model.usage.startedAt
	if startedAt.IsZero() {
		startedAt = time.Now()
	}
	state, _ := connectionState(snapshot)
	innerWidth := max(1, output.ContentWidth(output.SettingsStyle, width))
	lines := []string{output.SectionTitleStyle.Render("NETSIEVE STATUS")}

	runtimeItems := []informationItem{
		{label: "Connection", value: state},
		{label: "Proxy", value: runningLabel(snapshot.Running)},
		{label: "DNS route", value: snapshot.DNSState.String()},
		{label: "Endpoint latency", value: model.latencyLabel()},
		{label: "Adapter", value: valueOr(snapshot.Adapter, "unknown")},
		{label: "Listener", value: valueOr(snapshot.ListenAddr, "not bound")},
		{label: "Endpoint", value: snapshot.Endpoint},
		{label: "Health probe", value: snapshot.Settings.LatencyCheckDomain + snapshot.Settings.LatencyCheckPath},
		{label: "Interval", value: intervalLabel(snapshot.Settings.LatencyInterval)},
		{label: "Report window", value: compactDuration(time.Since(startedAt))},
		{label: "Runtime", value: platform.CurrentOS() + "/" + platform.CurrentArch()},
		{label: "Shell", value: platform.CurrentShell()},
		{label: "Build", value: version.String()},
	}
	lines = appendStatusSection(lines, "RUNTIME", renderInformationGrid(runtimeItems, innerWidth, output.RuntimeGrid))

	usageItems := []informationItem{
		{label: "Queries", value: fmt.Sprintf("%d", stats.Received)},
		{label: "Completed", value: fmt.Sprintf("%d", completed)},
		{label: "Pending", value: fmt.Sprintf("%d", pending)},
		{label: "Completion", value: fmt.Sprintf("%.1f%%", completionRate)},
		{label: "PASSED", value: fmt.Sprintf("%d", passed)},
		{label: "BLOCKED", value: fmt.Sprintf("%d", blocked)},
		{label: "FAILED", value: fmt.Sprintf("%d", stats.Failed)},
		{label: "DROPPED", value: fmt.Sprintf("%d", stats.Dropped)},
		{label: "Request traffic", value: formatBytes(model.usage.requestBytes, false)},
		{label: "Response traffic", value: formatBytes(model.usage.responseBytes, false)},
		{label: "Total traffic", value: formatBytes(model.usage.requestBytes+model.usage.responseBytes, false)},
		{label: "Average latency", value: durationOrDash(avgLatency)},
		{label: "Detailed events", value: fmt.Sprintf("%d", model.usage.queries)},
	}
	lines = appendStatusSection(lines, "USAGE SINCE LAST CLEAR", renderInformationGrid(usageItems, innerWidth, output.UsageGrid))

	lines = appendStatusSection(lines, "FILTERING",
		renderInformationGrid(model.blockingItems(stats), innerWidth, output.RuntimeGrid))
	if sources := model.blocklistSourceLines(innerWidth); len(sources) > 0 {
		lines = appendStatusSection(lines, "BLOCKLIST SOURCES", sources)
	}

	typeMetrics := metricsFromMap(model.usage.byType, 0)
	lines = appendStatusSection(lines, "QUERY TYPES", chartBodyLines(typeMetrics, innerWidth))
	outcomes := []metric{
		{label: "PASSED", value: passed},
		{label: "BLOCKED", value: blocked},
		{label: "FAILED", value: stats.Failed},
		{label: "DROPPED", value: stats.Dropped},
		{label: "PENDING", value: pending},
	}
	lines = appendStatusSection(lines, "OUTCOMES", chartBodyLines(outcomes, innerWidth))
	lines = appendStatusSection(lines, "TOP BLOCKED", chartBodyLines(metricsFromMap(model.usage.byBlocked, 8), innerWidth))
	lines = appendStatusSection(lines, "TOP DOMAINS", chartBodyLines(metricsFromMap(model.usage.byDomain, 8), innerWidth))
	lines = appendStatusSection(lines, "TOP CLIENTS", chartBodyLines(metricsFromMap(model.usage.byClient, 6), innerWidth))
	return lines
}

// blockingItems reports what the local filter is doing, separately from what
// the upstream resolver blocks, plus cache effectiveness.
func (model *Model) blockingItems(stats dns.Stats) []informationItem {
	blocking := model.controller.BlockingStats()
	cache := stats.Cache
	cacheRate := percentage(cache.Hits, cache.Hits+cache.Misses)

	items := []informationItem{
		{label: "Filtering", value: onOff(blocking.Enabled)},
		{label: "Block mode", value: valueOr(string(blocking.Mode), string(blocklist.DefaultMode))},
		{label: "Deny rules", value: fmt.Sprintf("%d", blocking.Deny)},
		{label: "Allow rules", value: fmt.Sprintf("%d", blocking.Allow)},
		{label: "Blocked by rules", value: fmt.Sprintf("%d", stats.Blocked)},
		{label: "Blocked upstream", value: fmt.Sprintf("%d", model.usage.blockedUpstream)},
		{label: "Rules loaded", value: relativeTime(blocking.LoadedAt)},
		{label: "Cache", value: cacheLabel(cache)},
		{label: "Cache hit rate", value: fmt.Sprintf("%.1f%%", cacheRate)},
		{label: "Cache answers", value: fmt.Sprintf("%d", model.usage.cached)},
	}
	// Cosmetic rules hide page elements, which needs the page. Reporting the
	// count is how a user learns that part of a list is not being enforced,
	// rather than assuming NetSieve blocks pop-up elements too.
	if blocking.Cosmetic > 0 {
		items = append(items, informationItem{
			label: "Cosmetic skipped",
			value: fmt.Sprintf("%d (needs a browser extension)", blocking.Cosmetic),
		})
	}
	if blocking.Unsupported+blocking.Invalid > 0 {
		items = append(items, informationItem{
			label: "Rules skipped",
			value: fmt.Sprintf("%d unsupported, %d invalid", blocking.Unsupported, blocking.Invalid),
		})
	}
	return items
}

func (model *Model) blocklistSourceLines(width int) []string {
	sources := model.controller.BlockingStats().Sources
	if len(sources) == 0 {
		return nil
	}
	lines := make([]string, 0, len(sources))
	for _, source := range sources {
		detail := fmt.Sprintf("%d rules", source.Rules)
		switch {
		case source.Err != "":
			detail = "failed: " + source.Err
		case source.Truncated:
			detail = fmt.Sprintf("%d rules (truncated)", source.Rules)
		}
		if source.Cosmetic > 0 && source.Err == "" {
			detail += fmt.Sprintf(", %d cosmetic skipped", source.Cosmetic)
		}
		lines = append(lines, clip(source.Name+"  "+detail, width))
	}
	return lines
}

func cacheLabel(cache dns.CacheStats) string {
	if !cache.Enabled {
		return "disabled"
	}
	return fmt.Sprintf("%d / %d entries", cache.Entries, cache.Capacity)
}

func relativeTime(value time.Time) string {
	if value.IsZero() {
		return "never"
	}
	return compactDuration(time.Since(value)) + " ago"
}

type metric struct {
	label string
	value uint64
}

func metricsFromMap(values map[string]uint64, limit int) []metric {
	metrics := make([]metric, 0, len(values))
	for label, value := range values {
		metrics = append(metrics, metric{label: label, value: value})
	}
	sort.Slice(metrics, func(left, right int) bool {
		if metrics[left].value == metrics[right].value {
			return metrics[left].label < metrics[right].label
		}
		return metrics[left].value > metrics[right].value
	})
	if limit > 0 && len(metrics) > limit {
		metrics = metrics[:limit]
	}
	return metrics
}

func chartBodyLines(metrics []metric, width int) []string {
	if len(metrics) == 0 {
		return []string{clip("No data captured since the last clear.", width)}
	}
	maximum := uint64(0)
	labelWidth := 0
	for _, item := range metrics {
		if item.value > maximum {
			maximum = item.value
		}
		labelWidth = max(labelWidth, lipgloss.Width(item.label))
	}
	labelWidth = min(labelWidth, max(8, width/3))
	countWidth := len(fmt.Sprintf("%d", maximum))
	barWidth := max(1, width-labelWidth-countWidth-output.GridColumnGap*2)
	lines := make([]string, 0, len(metrics))
	for _, item := range metrics {
		filled := 0
		if maximum > 0 && item.value > 0 {
			filled = int((item.value * uint64(barWidth)) / maximum)
			if filled == 0 {
				filled = 1
			}
		}
		bar := strings.Repeat("#", filled) + strings.Repeat(".", max(0, barWidth-filled))
		lines = append(lines, output.JoinGridColumns(
			fit(item.label, labelWidth),
			fitRight(fmt.Sprintf("%d", item.value), countWidth),
			bar,
		))
	}
	return lines
}

func appendStatusSection(lines []string, title string, body []string) []string {
	if len(lines) > 0 && lines[len(lines)-1] != "" {
		lines = append(lines, "")
	}
	lines = append(lines, output.SectionTitleStyle.Render(title))
	return append(lines, body...)
}

func renderInformationGrid(items []informationItem, width int, preset output.GridPreset) []string {
	width = max(1, width)
	columns := output.ResponsiveGridColumns(width, preset.MinColumnWidth, preset.MaxColumns)
	if len(items) == 0 {
		return []string{strings.Repeat(" ", width)}
	}
	lines := make([]string, 0, (len(items)+len(columns)-1)/len(columns))
	for start := 0; start < len(items); start += len(columns) {
		cells := make([]string, len(columns))
		for column, columnWidth := range columns {
			index := start + column
			if index >= len(items) {
				cells[column] = strings.Repeat(" ", columnWidth)
				continue
			}
			cells[column] = renderInformationCell(items[index], columnWidth, preset.LabelWidth)
		}
		lines = append(lines, output.JoinGridColumns(cells...))
	}
	return lines
}

func renderInformationCell(item informationItem, width, preferredLabelWidth int) string {
	width = max(1, width)
	label := strings.TrimSpace(item.label) + ":"
	labelWidth := min(preferredLabelWidth, max(1, width-output.GridColumnGap-1))
	valueWidth := width - labelWidth - output.GridColumnGap
	if valueWidth < 1 {
		return fit(label+" "+item.value, width)
	}

	value := clip(item.value, valueWidth)
	renderedValue := value
	if item.renderValue != nil {
		renderedValue = item.renderValue(value)
	}
	valuePadding := strings.Repeat(" ", max(0, valueWidth-lipgloss.Width(value)))
	return fit(label, labelWidth) + output.GridSeparator() + renderedValue + valuePadding
}

// displayedStats reconciles the proxy's authoritative counters with the events
// the terminal actually received. Events are dropped when the UI falls behind,
// so the counters act as a floor; the per-event tallies supply detail the
// counters do not carry. Both are needed because /clear rebases the counters
// without resetting the proxy.
func (model *Model) displayedStats() dns.Stats {
	current := model.snapshot.Stats
	baseline := model.statsBaseline
	stats := dns.Stats{
		Received:  subtractUint64(current.Received, baseline.Received),
		Succeeded: subtractUint64(current.Succeeded, baseline.Succeeded),
		Blocked:   subtractUint64(current.Blocked, baseline.Blocked),
		Failed:    subtractUint64(current.Failed, baseline.Failed),
		Dropped:   subtractUint64(current.Dropped, baseline.Dropped),
		Cache:     current.Cache,
	}
	stats.Received = max(stats.Received, model.displayedQueryTotal())
	stats.Succeeded = max(stats.Succeeded, model.usage.passed+model.usage.blockedUpstream)
	stats.Blocked = max(stats.Blocked, model.usage.blockedLocal)
	stats.Failed = max(stats.Failed, model.usage.failed)
	stats.Dropped = max(stats.Dropped, model.usage.dropped)
	if stats.Succeeded+stats.Blocked+stats.Failed+stats.Dropped > stats.Received {
		stats.Succeeded = model.usage.passed + model.usage.blockedUpstream
		stats.Blocked = model.usage.blockedLocal
		stats.Failed = model.usage.failed
		stats.Dropped = model.usage.dropped
	}
	return stats
}

func (model *Model) displayedQueryTotal() uint64 {
	return max(subtractUint64(model.snapshot.QueryTotal, model.eventBaseline), model.usage.queries)
}

func (model *Model) visibleRange(rows int) (int, int) {
	if len(model.logs) == 0 {
		return 0, 0
	}
	if rows < 1 {
		rows = 1
	}
	selected := model.selected
	if selected < 0 {
		selected = len(model.logs) - 1
	}
	start := selected - rows + 1
	if start < 0 {
		start = 0
	}
	if selected < start {
		start = selected
	}
	end := start + rows
	if end > len(model.logs) {
		end = len(model.logs)
		start = max(0, end-rows)
	}
	return start, end
}

// logViewportHeight is the page-scroll step, measured from the frame that is
// actually on screen rather than from an assumed chrome height.
func (model *Model) logViewportHeight() int {
	return model.logRowCapacity(model.measureFrame())
}

func renderBuffer(buffer textBuffer, width int) string {
	if width < 1 {
		width = 1
	}
	value := buffer.String()
	if buffer.cursor >= 0 && buffer.cursor <= len(buffer.runes) {
		value = string(buffer.runes[:buffer.cursor]) + "|" + string(buffer.runes[buffer.cursor:])
	}
	return clipTail(value, width)
}

func fit(value string, width int) string {
	if width <= 0 {
		return ""
	}
	value = clip(value, width)
	return value + strings.Repeat(" ", max(0, width-lipgloss.Width(value)))
}

func fitRight(value string, width int) string {
	if width <= 0 {
		return ""
	}
	value = clip(value, width)
	return strings.Repeat(" ", max(0, width-lipgloss.Width(value))) + value
}

func clip(value string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(value) <= width {
		return value
	}
	if width <= 3 {
		return strings.Repeat(".", width)
	}
	runes := []rune(value)
	for len(runes) > 0 && lipgloss.Width(string(runes))+3 > width {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "..."
}

func clipTail(value string, width int) string {
	if width <= 0 || lipgloss.Width(value) <= width {
		return value
	}
	runes := []rune(value)
	for len(runes) > 0 && lipgloss.Width(string(runes)) > width {
		runes = runes[1:]
	}
	return string(runes)
}

func fitBlock(value string, width, height int) string {
	lines := strings.Split(value, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for index := range lines {
		lineWidth := lipgloss.Width(lines[index])
		if lineWidth > width {
			lines[index] = clip(lines[index], width)
			continue
		}
		lines[index] += strings.Repeat(" ", max(0, width-lineWidth))
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", max(0, width)))
	}
	return strings.Join(lines, "\n")
}

// byteUnits are binary multiples paired with their full and compact suffixes.
var byteUnits = []struct {
	limit   uint64
	divisor float64
	full    string
	compact string
}{
	{limit: 1 << 10, divisor: 1, full: "B", compact: "B"},
	{limit: 1 << 20, divisor: 1 << 10, full: "KiB", compact: "K"},
	{limit: 1 << 30, divisor: 1 << 20, full: "MiB", compact: "M"},
	{limit: 0, divisor: 1 << 30, full: "GiB", compact: "G"},
}

// formatBytes renders a byte count in binary units. compact drops the space and
// shortens the suffix for width-constrained table cells.
func formatBytes(value uint64, compact bool) string {
	for _, unit := range byteUnits {
		if unit.limit != 0 && value >= unit.limit {
			continue
		}
		suffix, separator := unit.full, " "
		if compact {
			suffix, separator = unit.compact, ""
		}
		if unit.divisor == 1 {
			return fmt.Sprintf("%d%s%s", value, separator, suffix)
		}
		return fmt.Sprintf("%.1f%s%s", float64(value)/unit.divisor, separator, suffix)
	}
	return fmt.Sprintf("%d", value)
}

func compactDuration(value time.Duration) string {
	if value < 0 {
		value = 0
	}
	return value.Round(time.Second).String()
}

func durationOrDash(value time.Duration) string {
	if value <= 0 {
		return "-"
	}
	return value.Round(time.Millisecond).String()
}

func intervalLabel(value time.Duration) string {
	if value <= 0 {
		return "disabled"
	}
	return value.String()
}

func runningLabel(running bool) string {
	if running {
		return "running"
	}
	return "stopped"
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func percentage(part, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(part) * 100 / float64(total)
}

func subtractUint64(value, baseline uint64) uint64 {
	if value < baseline {
		return 0
	}
	return value - baseline
}

func trimScreenMiddle(view string, height, headerHeight, bottomHeight int) string {
	lines := strings.Split(view, "\n")
	if height <= 0 || len(lines) <= height {
		return view
	}
	keepHeader := min(headerHeight, height)
	keepBottom := min(bottomHeight, max(0, height-keepHeader))
	keepMiddle := max(0, height-keepHeader-keepBottom)
	trimmed := append([]string(nil), lines[:keepHeader]...)
	middleStart := keepHeader
	middleEnd := min(len(lines)-keepBottom, middleStart+keepMiddle)
	trimmed = append(trimmed, lines[middleStart:middleEnd]...)
	if keepBottom > 0 {
		trimmed = append(trimmed, lines[len(lines)-keepBottom:]...)
	}
	return strings.Join(trimmed, "\n")
}
