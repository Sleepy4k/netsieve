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
	status := output.StatusBadge(connectedBadge).Render(state)
	latency := model.latencyLabel()
	queries := model.displayedQueryTotal()

	logo := compactLogo
	if width >= fullLogoMinimumWidth {
		logo = fullLogo
	}
	contentWidth := maxInt(1, width-4)
	_, infoWidth, _ := output.HeaderColumns(contentWidth, logo)
	infoWidth = maxInt(1, infoWidth)

	network := fmt.Sprintf("%s @ %s", valueOr(snapshot.Adapter, "unknown"), valueOr(snapshot.ListenAddr, "not bound"))
	probe := snapshot.Settings.LatencyCheckDomain + snapshot.Settings.LatencyCheckPath
	statusLine := "Status   : " + status + "  DNS " + snapshot.DNSState.String()
	if lipgloss.Width(statusLine) > infoWidth {
		statusLine = "Status   : " + status
	}
	if lipgloss.Width(statusLine) > infoWidth {
		statusLine = headerField("Status", state, infoWidth)
	}
	info := strings.Join([]string{
		headerField("Endpoint", snapshot.Endpoint, infoWidth),
		headerField("Network", network, infoWidth),
		headerField("Probe", probe, infoWidth),
		headerField("Latency", fmt.Sprintf("%s   Queries %d", latency, queries), infoWidth),
		statusLine,
	}, "\n")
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
		return fitBlock(output.Modal(width).Render(
			"Commands\n\n"+
				"/connect      start the encrypted DNS proxy\n"+
				"/disconnect   restore managed DNS\n"+
				"/settings     edit and save preferences\n"+
				"/refresh      check endpoint latency now\n"+
				"/status       open usage charts and runtime details\n"+
				"/clear        reset logs, reports, messages, and usage totals\n"+
				"/quit         restore DNS and exit",
		), width, height)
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
	details := []string{
		"Adapter: " + valueOr(snapshot.Adapter, "unknown"),
		"Listener: " + valueOr(snapshot.ListenAddr, "not bound"),
		"DNS route: " + snapshot.DNSState.String(),
		"Proxy: " + runningLabel(snapshot.Running),
		"Health: " + snapshot.Settings.LatencyCheckDomain + snapshot.Settings.LatencyCheckPath,
		"Interval: " + intervalLabel(snapshot.Settings.LatencyInterval),
	}
	return output.DetailBar(width).Render(strings.Join(packSegments(details, maxInt(1, width-2)), "\n"))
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
	innerWidth := maxInt(1, width-4)
	rows := make([]string, 0, limit)
	for index := start; index < end; index++ {
		option := matches[index]
		prefix := "  "
		name := option.name
		if index == selected {
			prefix = "> "
			name = output.CommandPromptStyle.Render(option.name)
		}
		counter := fmt.Sprintf("[%d/%d]", index+1, len(matches))
		availableDescription := maxInt(1, innerWidth-lipgloss.Width(prefix)-lipgloss.Width(option.name)-lipgloss.Width(counter)-4)
		row := prefix + name + "  " + output.MutedStyle.Render(clip(option.description, availableDescription))
		padding := maxInt(0, innerWidth-lipgloss.Width(row)-lipgloss.Width(counter))
		row += strings.Repeat(" ", padding) + output.MutedStyle.Render(counter)
		rows = append(rows, clip(row, innerWidth))
	}
	return output.Suggestion(width).Render(strings.Join(rows, "\n"))
}

func (model *Model) helpView(width int) string {
	text := "[j/k] Scroll Log   [/] Commands   [?] Help   [q] Quit   NetSieve " + version.Version
	switch model.mode {
	case modeCommand:
		text = "Tab / Enter complete   Up / Down choose and scroll   Enter again executes   Esc cancel"
	case modeSettings:
		text = "Tab / Shift+Tab switch field   Ctrl+S save   Esc cancel"
	case modeStatus:
		text = "j/k or arrows scroll report   / commands   Esc logs   q quit"
	case modeConfirmExit:
		text = "y confirm exit   n / Esc / Enter cancel"
	}
	return output.Footer(width).Render(output.HelpStyle.Render(clip(text, maxInt(1, width-2))))
}

func (model *Model) settingsView(width int) string {
	labels := [...]string{"DoH endpoint", "Latency interval", "Latency-check domain", "Latency API path"}
	var builder strings.Builder
	builder.WriteString("Settings\n\n")
	for index, label := range labels {
		prefix := "  "
		if index == model.settings.active {
			prefix = "> "
		}
		value := model.settings.fields[index]
		builder.WriteString(prefix)
		builder.WriteString(fit(label+":", 22))
		builder.WriteString(" ")
		if index == model.settings.active {
			builder.WriteString(renderBuffer(value, maxInt(1, width-28)))
		} else {
			builder.WriteString(clip(value.String(), maxInt(1, width-28)))
		}
		builder.WriteString("\n")
	}
	builder.WriteString("\n")
	builder.WriteString(output.MutedStyle.Render("Values are validated before they reach the running proxy."))
	return output.SettingsPanel(width).Render(builder.String())
}

type logLayout struct {
	headings []string
	widths   []int
}

func queryLogLayout(width int) logLayout {
	contentWidth := maxInt(1, width-2)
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
	fixed := 2 * (len(widths) - 1)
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
	return strings.Join(columns, "  ")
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
	innerWidth := maxInt(20, width-4)
	lines := []string{
		"NETSIEVE STATUS",
		"",
		fmt.Sprintf("Connection: %s   Proxy: %s   DNS route: %s", state, runningLabel(snapshot.Running), snapshot.DNSState.String()),
		fmt.Sprintf("Endpoint: %s", snapshot.Endpoint),
		fmt.Sprintf("Adapter: %s   Listener: %s", valueOr(snapshot.Adapter, "unknown"), valueOr(snapshot.ListenAddr, "not bound")),
		fmt.Sprintf("Health probe: %s%s   Interval: %s", snapshot.Settings.LatencyCheckDomain, snapshot.Settings.LatencyCheckPath, intervalLabel(snapshot.Settings.LatencyInterval)),
		fmt.Sprintf("Endpoint latency: %s   Report window: %s", model.latencyLabel(), compactDuration(time.Since(startedAt))),
		fmt.Sprintf("Runtime: %s/%s   Shell: %s   Build: %s", platform.CurrentOS(), platform.CurrentArch(), platform.CurrentShell(), version.String()),
		"",
		"USAGE SINCE LAST CLEAR",
		fmt.Sprintf("Queries: %d   Completed: %d   Pending: %d   Completion: %.1f%%", stats.Received, completed, pending, completionRate),
		fmt.Sprintf("PASSED: %d   BLOCKED: %d   FAILED: %d   DROPPED: %d", passed, blocked, stats.Failed, stats.Dropped),
		fmt.Sprintf("Traffic: %s request + %s response = %s", formatBytes(model.usage.requestBytes), formatBytes(model.usage.responseBytes), formatBytes(model.usage.requestBytes+model.usage.responseBytes)),
		fmt.Sprintf("Average completed-query latency: %s   Detailed events: %d", durationOrDash(avgLatency), model.usage.queries),
		"",
	}

	typeMetrics := metricsFromMap(model.usage.byType, 0)
	lines = append(lines, chartLines("QUERY TYPES", typeMetrics, innerWidth)...)
	lines = append(lines, "")
	outcomes := []metric{
		{label: "PASSED", value: passed},
		{label: "BLOCKED", value: blocked},
		{label: "FAILED", value: stats.Failed},
		{label: "DROPPED", value: stats.Dropped},
		{label: "PENDING", value: pending},
	}
	lines = append(lines, chartLines("OUTCOMES", outcomes, innerWidth)...)
	lines = append(lines, "")
	lines = append(lines, chartLines("TOP DOMAINS", metricsFromMap(model.usage.byDomain, 8), innerWidth)...)
	lines = append(lines, "")
	lines = append(lines, chartLines("TOP CLIENTS", metricsFromMap(model.usage.byClient, 6), innerWidth)...)
	for index := range lines {
		lines[index] = clip(lines[index], innerWidth)
	}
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

func chartLines(title string, metrics []metric, width int) []string {
	lines := []string{title}
	if len(metrics) == 0 {
		return append(lines, "No data captured since the last clear.")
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
	barWidth := maxInt(1, width-labelWidth-countWidth-3)
	for _, item := range metrics {
		filled := 0
		if maximum > 0 && item.value > 0 {
			filled = int((item.value * uint64(barWidth)) / maximum)
			if filled == 0 {
				filled = 1
			}
		}
		bar := strings.Repeat("#", filled) + strings.Repeat(".", maxInt(0, barWidth-filled))
		lines = append(lines, fmt.Sprintf("%s %*d %s", fit(item.label, labelWidth), countWidth, item.value, bar))
	}
	return lines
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

func packSegments(segments []string, width int) []string {
	const separator = "   "
	lines := make([]string, 0, 2)
	current := ""
	for _, segment := range segments {
		segment = clip(segment, width)
		candidate := segment
		if current != "" {
			candidate = current + separator + segment
		}
		if current != "" && lipgloss.Width(candidate) > width {
			lines = append(lines, current)
			current = segment
			continue
		}
		current = candidate
	}
	if current != "" {
		lines = append(lines, current)
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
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

func headerField(label, value string, width int) string {
	prefix := fit(label, 8) + " : "
	return prefix + clip(value, maxInt(1, width-lipgloss.Width(prefix)))
}
