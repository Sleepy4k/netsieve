package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"netsieve/internal/dns"
	"netsieve/internal/proxy"
	"netsieve/pkg/output"
	"netsieve/pkg/platform"
	"netsieve/pkg/version"

	"github.com/charmbracelet/lipgloss"
)

const (
	fullLogoMinimumWidth = 92
	maximumSuggestions   = 5
)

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
	width := model.width
	if width <= 0 {
		width = 80
	}
	height := model.height
	if height <= 0 {
		height = 24
	}

	header := model.header(width)
	baseBottom := model.bottomView(width, 0)
	suggestionLimit := 0
	if model.mode == modeCommand {
		const minimumMainHeight = 3
		extraHeight := height - lipgloss.Height(header) - lipgloss.Height(baseBottom) - minimumMainHeight
		if extraHeight >= 4 {
			suggestionLimit = minInt(maximumSuggestions, extraHeight-3)
		}
	}
	bottom := model.bottomView(width, suggestionLimit)
	mainHeight := height - lipgloss.Height(header) - lipgloss.Height(bottom)
	if mainHeight < 1 {
		mainHeight = 1
	}
	main := model.mainView(width, mainHeight)
	view := strings.Join([]string{header, main, bottom}, "\n")
	if lipgloss.Height(view) > height {
		view = trimScreenMiddle(view, height, lipgloss.Height(header), lipgloss.Height(bottom))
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
	if width >= fullLogoMinimumWidth {
		logo = fullLogo
	}
	contentWidth := maxInt(1, output.ContentWidth(output.HeaderCardStyle, width))
	_, infoWidth, _ := output.HeaderColumns(contentWidth, logo)
	infoWidth = maxInt(1, infoWidth)

	network := fmt.Sprintf("%s @ %s", valueOr(snapshot.Adapter, "unknown"), valueOr(snapshot.ListenAddr, "not bound"))
	probe := snapshot.Settings.LatencyCheckDomain + snapshot.Settings.LatencyCheckPath
	lines := []string{
		renderInformationCell(informationItem{label: "Endpoint", value: snapshot.Endpoint}, infoWidth, 10),
		renderInformationCell(informationItem{label: "Network", value: network}, infoWidth, 10),
		renderInformationCell(informationItem{label: "Probe", value: probe}, infoWidth, 10),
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
	}, infoWidth, 19, 2, 10)...)
	lines = append(lines, renderInformationGrid([]informationItem{
		{label: "Latency", value: latency},
		{label: "DNS route", value: snapshot.DNSState.String()},
	}, infoWidth, 19, 2, 10)...)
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

func (model *Model) mainView(width, height int) string {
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
		return fitBlock(model.helpModalView(width), width, height)
	}
	if displayMode == modeStatus {
		return model.statusView(width, height)
	}

	details := model.runtimeDetailView(width)
	header := output.LogHeader(width).Render(model.logHeader(width))
	rows := height - lipgloss.Height(details) - lipgloss.Height(header)
	if rows < 1 {
		rows = 1
	}
	lines := []string{details, header}
	start, end := model.visibleRange(rows)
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
	innerWidth := maxInt(1, output.ContentWidth(output.DetailBarStyle, width))
	lines := renderInformationGrid(details, innerWidth, 20, 3, 10)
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
	message = clip(message, maxInt(1, width-2))
	return output.Notification(width).Render(style.Render(message))
}

func (model *Model) commandInputView(width int) string {
	var value string
	focused := model.mode == modeCommand
	if focused {
		value = renderBuffer(model.command, maxInt(1, width-6))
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
	innerWidth := maxInt(1, output.ContentWidth(output.SuggestionStyle, width))
	rows := make([]string, 0, limit)
	nameWidth := 0
	for _, option := range matches {
		nameWidth = maxInt(nameWidth, lipgloss.Width(option.name))
	}
	nameWidth = minInt(nameWidth, maxInt(4, innerWidth/4))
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
			compactWidth := maxInt(1, innerWidth-1-counterWidth-output.GridColumnGap*2)
			name := fit(option.name, compactWidth)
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

		name := fit(option.name, nameWidth)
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
	return output.Footer(width).Render(output.HelpStyle.Render(clip(text, maxInt(1, width-2))))
}

func (model *Model) settingsView(width int) string {
	labels := [...]string{"DoH endpoint", "Latency interval", "Latency-check domain", "Latency API path"}
	innerWidth := maxInt(1, output.ContentWidth(output.SettingsStyle, width))
	lines := []string{output.SectionTitleStyle.Render("SETTINGS"), ""}
	for index, label := range labels {
		value := model.settings.fields[index]
		lines = append(lines, renderSettingsField(label, value, index == model.settings.active, innerWidth)...)
	}
	lines = append(lines, "", output.MutedStyle.Render(clip(
		"Values are validated before they reach the running proxy.", innerWidth,
	)))
	return output.SettingsPanel(width).Render(strings.Join(lines, "\n"))
}

func renderSettingsField(label string, value textBuffer, active bool, width int) []string {
	width = maxInt(1, width)
	marker := " "
	if active {
		marker = output.CommandPromptStyle.Render(">")
	}

	const inlineFieldMinimumWidth = 42
	if width < inlineFieldMinimumWidth {
		indentWidth := minInt(width, 1+output.GridColumnGap)
		labelWidth := maxInt(1, width-indentWidth)
		labelLine := output.JoinGridColumns(marker, fit(label+":", labelWidth))
		labelLine = fit(labelLine, width)

		valueWidth := maxInt(1, width-indentWidth)
		fieldValue := value.String()
		if active {
			fieldValue = renderBuffer(value, valueWidth)
		} else {
			fieldValue = clip(fieldValue, valueWidth)
		}
		valueLine := strings.Repeat(" ", indentWidth) + fit(fieldValue, valueWidth)
		return []string{fit(labelLine, width), fit(valueLine, width)}
	}

	fieldWidth := maxInt(1, width-1-output.GridColumnGap)
	labelWidth := minInt(22, maxInt(14, fieldWidth/3))
	valueWidth := maxInt(1, fieldWidth-labelWidth-output.GridColumnGap)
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

func (model *Model) helpModalView(width int) string {
	innerWidth := maxInt(1, output.ContentWidth(output.ModalStyle, width))
	commands := []commandOption{
		{name: "/connect", description: "start the encrypted DNS proxy"},
		{name: "/disconnect", description: "restore managed DNS"},
		{name: "/settings", description: "edit and save preferences"},
		{name: "/refresh", description: "check endpoint latency now"},
		{name: "/status", description: "open usage charts and runtime details"},
		{name: "/clear", description: "reset logs, reports, messages, and usage totals"},
		{name: "/quit", description: "restore DNS and exit"},
	}
	nameWidth := 0
	for _, command := range commands {
		nameWidth = maxInt(nameWidth, lipgloss.Width(command.name))
	}
	nameWidth = minInt(nameWidth, maxInt(1, innerWidth/3))
	descriptionWidth := maxInt(1, innerWidth-nameWidth-output.GridColumnGap)
	lines := []string{output.SectionTitleStyle.Render("COMMANDS"), ""}
	for _, command := range commands {
		lines = append(lines, output.JoinGridColumns(
			fit(command.name, nameWidth),
			fit(command.description, descriptionWidth),
		))
	}
	return output.Modal(width).Render(strings.Join(lines, "\n"))
}

type logLayout struct {
	headings []string
	widths   []int
}

func queryLogLayout(width int) logLayout {
	contentWidth := maxInt(1, output.ContentWidth(output.LogRowStyle, width))
	var headings []string
	var widths []int
	switch {
	case width >= 124:
		headings = []string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY", "CLIENT", "REQ/RESP"}
		widths = []int{8, 7, 1, 9, 8, 20, 13}
	case width >= 86:
		headings = []string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY", "CLIENT"}
		widths = []int{8, 7, 1, 9, 8, 18}
	case width >= 62:
		headings = []string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY"}
		widths = []int{8, 7, 1, 9, 8}
	default:
		headings = []string{"TIME", "TYPE", "DOMAIN", "STATUS"}
		widths = []int{8, 6, 1, 8}
	}
	fixed := output.GridColumnGap * (len(widths) - 1)
	for index, columnWidth := range widths {
		if index != 2 {
			fixed += columnWidth
		}
	}
	widths[2] = maxInt(1, contentWidth-fixed)
	return logLayout{headings: headings, widths: widths}
}

func (model *Model) logHeader(width int) string {
	layout := queryLogLayout(width)
	return formatColumns(layout.headings, layout.widths)
}

func (model *Model) logRow(width int, event dns.QueryEvent) string {
	layout := queryLogLayout(width)
	duration := "-"
	if event.Duration > 0 {
		duration = fmt.Sprintf("%dms", event.Duration.Milliseconds())
	}
	values := []string{
		event.Time.Local().Format("15:04:05"),
		event.Type,
		event.Domain,
		queryStatusLabel(event),
	}
	if len(layout.headings) >= 5 {
		values = append(values, duration)
	}
	if len(layout.headings) >= 6 {
		values = append(values, event.Client)
	}
	if len(layout.headings) >= 7 {
		values = append(values, fmt.Sprintf("%s/%s", compactBytes(uint64(maxInt(0, event.RequestSize))), compactBytes(uint64(maxInt(0, event.ResponseSize)))))
	}
	return formatColumns(values, layout.widths)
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

func queryStatusLabel(event dns.QueryEvent) string {
	switch event.Status {
	case dns.QuerySuccess:
		if event.RCode != nil && (*event.RCode == 3 || *event.RCode == 5) {
			return "BLOCKED"
		}
		return "PASSED"
	case dns.QueryPending:
		return "PENDING"
	case dns.QueryDropped:
		return "DROPPED"
	default:
		return "ERROR"
	}
}

func (model *Model) statusView(width, height int) string {
	if height < 3 {
		return fitBlock(strings.Join(model.statusLines(width), "\n"), width, height)
	}
	lines := model.statusLines(width)
	visibleRows := height - 2
	maximumStart := maxInt(0, len(lines)-visibleRows)
	start := model.statusScroll
	if start > maximumStart {
		start = maximumStart
	}
	end := minInt(len(lines), start+visibleRows)
	visible := append([]string(nil), lines[start:end]...)
	for len(visible) < visibleRows {
		visible = append(visible, "")
	}
	return output.StatusPanel(width).Render(strings.Join(visible, "\n"))
}

func (model *Model) statusLines(width int) []string {
	snapshot := model.snapshot
	stats := model.displayedStats()
	queries := model.displayedQueryTotal()
	if stats.Received < queries {
		stats.Received = queries
	}
	blocked := minUint64(model.usage.blocked, stats.Succeeded)
	passed := stats.Succeeded - blocked
	completed := stats.Succeeded + stats.Failed + stats.Dropped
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
	innerWidth := maxInt(1, output.ContentWidth(output.SettingsStyle, width))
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
	lines = appendStatusSection(lines, "RUNTIME", renderInformationGrid(runtimeItems, innerWidth, 34, 2, 17))

	usageItems := []informationItem{
		{label: "Queries", value: fmt.Sprintf("%d", stats.Received)},
		{label: "Completed", value: fmt.Sprintf("%d", completed)},
		{label: "Pending", value: fmt.Sprintf("%d", pending)},
		{label: "Completion", value: fmt.Sprintf("%.1f%%", completionRate)},
		{label: "PASSED", value: fmt.Sprintf("%d", passed)},
		{label: "BLOCKED", value: fmt.Sprintf("%d", blocked)},
		{label: "FAILED", value: fmt.Sprintf("%d", stats.Failed)},
		{label: "DROPPED", value: fmt.Sprintf("%d", stats.Dropped)},
		{label: "Request traffic", value: formatBytes(model.usage.requestBytes)},
		{label: "Response traffic", value: formatBytes(model.usage.responseBytes)},
		{label: "Total traffic", value: formatBytes(model.usage.requestBytes + model.usage.responseBytes)},
		{label: "Average latency", value: durationOrDash(avgLatency)},
		{label: "Detailed events", value: fmt.Sprintf("%d", model.usage.queries)},
	}
	lines = appendStatusSection(lines, "USAGE SINCE LAST CLEAR", renderInformationGrid(usageItems, innerWidth, 25, 4, 17))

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
	lines = appendStatusSection(lines, "TOP DOMAINS", chartBodyLines(metricsFromMap(model.usage.byDomain, 8), innerWidth))
	lines = appendStatusSection(lines, "TOP CLIENTS", chartBodyLines(metricsFromMap(model.usage.byClient, 6), innerWidth))
	return lines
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
		labelWidth = maxInt(labelWidth, lipgloss.Width(item.label))
	}
	labelWidth = minInt(labelWidth, maxInt(8, width/3))
	countWidth := len(fmt.Sprintf("%d", maximum))
	barWidth := maxInt(1, width-labelWidth-countWidth-output.GridColumnGap*2)
	lines := make([]string, 0, len(metrics))
	for _, item := range metrics {
		filled := 0
		if maximum > 0 && item.value > 0 {
			filled = int((item.value * uint64(barWidth)) / maximum)
			if filled == 0 {
				filled = 1
			}
		}
		bar := strings.Repeat("#", filled) + strings.Repeat(".", maxInt(0, barWidth-filled))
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

func renderInformationGrid(
	items []informationItem,
	width, minColumnWidth, maxColumns, labelWidth int,
) []string {
	width = maxInt(1, width)
	columns := output.ResponsiveGridColumns(width, minColumnWidth, maxColumns)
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
			cells[column] = renderInformationCell(items[index], columnWidth, labelWidth)
		}
		lines = append(lines, output.JoinGridColumns(cells...))
	}
	return lines
}

func renderInformationCell(item informationItem, width, preferredLabelWidth int) string {
	width = maxInt(1, width)
	label := strings.TrimSpace(item.label) + ":"
	labelWidth := minInt(preferredLabelWidth, maxInt(1, width-output.GridColumnGap-1))
	valueWidth := width - labelWidth - output.GridColumnGap
	if valueWidth < 1 {
		return fit(label+" "+item.value, width)
	}

	value := clip(item.value, valueWidth)
	renderedValue := value
	if item.renderValue != nil {
		renderedValue = item.renderValue(value)
	}
	valuePadding := strings.Repeat(" ", maxInt(0, valueWidth-lipgloss.Width(value)))
	return fit(label, labelWidth) + output.GridSeparator() + renderedValue + valuePadding
}

func (model *Model) displayedStats() dns.Stats {
	current := model.snapshot.Stats
	baseline := model.statsBaseline
	stats := dns.Stats{
		Received:  subtractUint64(current.Received, baseline.Received),
		Succeeded: subtractUint64(current.Succeeded, baseline.Succeeded),
		Failed:    subtractUint64(current.Failed, baseline.Failed),
		Dropped:   subtractUint64(current.Dropped, baseline.Dropped),
	}
	stats.Received = maxUint64(stats.Received, model.displayedQueryTotal())
	stats.Succeeded = maxUint64(stats.Succeeded, model.usage.passed+model.usage.blocked)
	stats.Failed = maxUint64(stats.Failed, model.usage.failed)
	stats.Dropped = maxUint64(stats.Dropped, model.usage.dropped)
	if stats.Succeeded+stats.Failed+stats.Dropped > stats.Received {
		stats.Succeeded = model.usage.passed + model.usage.blocked
		stats.Failed = model.usage.failed
		stats.Dropped = model.usage.dropped
	}
	return stats
}

func (model *Model) displayedQueryTotal() uint64 {
	return maxUint64(subtractUint64(model.snapshot.QueryTotal, model.eventBaseline), model.usage.queries)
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
		start = maxInt(0, end-rows)
	}
	return start, end
}

func (model *Model) logViewportHeight() int {
	if model.height <= 0 {
		return 8
	}
	return maxInt(1, model.height-12)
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
	return value + strings.Repeat(" ", maxInt(0, width-lipgloss.Width(value)))
}

func fitRight(value string, width int) string {
	if width <= 0 {
		return ""
	}
	value = clip(value, width)
	return strings.Repeat(" ", maxInt(0, width-lipgloss.Width(value))) + value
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
		lines[index] += strings.Repeat(" ", maxInt(0, width-lineWidth))
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", maxInt(0, width)))
	}
	return strings.Join(lines, "\n")
}

func compactBytes(value uint64) string {
	switch {
	case value < 1024:
		return fmt.Sprintf("%dB", value)
	case value < 1024*1024:
		return fmt.Sprintf("%.1fK", float64(value)/1024)
	default:
		return fmt.Sprintf("%.1fM", float64(value)/(1024*1024))
	}
}

func formatBytes(value uint64) string {
	switch {
	case value < 1024:
		return fmt.Sprintf("%d B", value)
	case value < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(value)/1024)
	case value < 1024*1024*1024:
		return fmt.Sprintf("%.1f MiB", float64(value)/(1024*1024))
	default:
		return fmt.Sprintf("%.1f GiB", float64(value)/(1024*1024*1024))
	}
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

func minUint64(left, right uint64) uint64 {
	if left < right {
		return left
	}
	return right
}

func maxUint64(left, right uint64) uint64 {
	if left > right {
		return left
	}
	return right
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func trimScreenMiddle(view string, height, headerHeight, bottomHeight int) string {
	lines := strings.Split(view, "\n")
	if height <= 0 || len(lines) <= height {
		return view
	}
	keepHeader := minInt(headerHeight, height)
	keepBottom := minInt(bottomHeight, maxInt(0, height-keepHeader))
	keepMiddle := maxInt(0, height-keepHeader-keepBottom)
	trimmed := append([]string(nil), lines[:keepHeader]...)
	middleStart := keepHeader
	middleEnd := minInt(len(lines)-keepBottom, middleStart+keepMiddle)
	trimmed = append(trimmed, lines[middleStart:middleEnd]...)
	if keepBottom > 0 {
		trimmed = append(trimmed, lines[len(lines)-keepBottom:]...)
	}
	return strings.Join(trimmed, "\n")
}
