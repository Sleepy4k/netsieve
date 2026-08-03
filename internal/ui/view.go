package ui

import (
	"fmt"
	"strings"

	"netsieve/internal/dns"
	"netsieve/pkg/output"
	"netsieve/pkg/version"

	"github.com/charmbracelet/lipgloss"
)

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
	command := model.commandView(width)
	help := model.helpView(width)
	mainHeight := height - lipgloss.Height(header) - lipgloss.Height(command) - lipgloss.Height(help) - 3
	if mainHeight < 4 {
		mainHeight = 4
	}
	main := model.mainView(width, mainHeight)
	parts := []string{header, main, command, help}
	return strings.Join(parts, "\n")
}

func (model *Model) header(width int) string {
	snapshot := model.snapshot
	state := "DISCONNECTED"
	connectedBadge := false
	if snapshot.Connected {
		state = "ACTIVE"
		connectedBadge = true
	} else if snapshot.DNSState.String() != "original" {
		state = "RESTORING"
	} else if snapshot.Running {
		state = "IDLE"
	}
	status := output.StatusBadge(connectedBadge).Render(state)
	latency := "—"
	if model.checking {
		latency = "checking…"
	} else if snapshot.LatencyErr != nil || snapshot.Latency < 0 {
		latency = "unreachable"
	} else if snapshot.Latency > 0 {
		latency = fmt.Sprintf("%d ms", snapshot.Latency.Milliseconds())
	}

	logo := " _  _ ___\n| \\| / __|\n| .` \\__ \\\n|_|\\_|___/"
	info := strings.Join([]string{
		fmt.Sprintf("Domain  : %s", clip(snapshot.Endpoint, maxInt(12, width-28))),
		fmt.Sprintf("Latency : %s", latency),
		fmt.Sprintf("Queries : %d", snapshot.QueryTotal),
		fmt.Sprintf("Status  : %s", status),
	}, "\n")
	return output.RenderHeader(width, logo, info)
}

func (model *Model) mainView(width, height int) string {
	if model.mode == modeConfirmExit {
		return fitBlock(output.Modal(width).Render(
			"Are you sure you want to exit? (y/N)\n\n"+"System DNS will be restored before the proxy stops.\n"+"Press y to confirm, or n / Esc / Enter to cancel.",
		), width, height)
	}
	if model.mode == modeSettings {
		return fitBlock(model.settingsView(width), width, height)
	}
	if model.helpOpen {
		return fitBlock(output.Modal(width).Render(
			"Commands\n\n"+
				"/connect      start the encrypted DNS proxy\n"+"/disconnect   restore managed DNS\n"+"/settings     edit and save preferences\n"+"/refresh      check endpoint latency now\n"+"/clear        clear this temporary query log\n"+"/status       show current controller status\n"+"/quit         restore DNS and exit",
		), width, height)
	}

	lines := make([]string, 0, height)
	if model.err != nil {
		lines = append(lines, output.ErrorStyle.Render("⚠ "+model.err.Error()))
	} else if model.status != "" {
		lines = append(lines, output.MutedStyle.Render(model.status))
	}
	lines = append(lines, output.LogHeader(width).Render(model.logHeader(width)))

	rows := height - len(lines)
	if rows < 1 {
		rows = 1
	}
	start, end := model.visibleRange(rows)
	if start == end {
		lines = append(lines, output.MutedStyle.Render("No DNS queries yet — connect and the live log will appear here."))
	} else {
		for index := start; index < end; index++ {
			selected := index == model.selected
			lines = append(lines, output.LogRow(width, selected).Render(model.logRow(width, model.logs[index])))
		}
	}
	return fitBlock(strings.Join(lines, "\n"), width, height)
}

func (model *Model) commandView(width int) string {
	var value string
	focused := model.mode == modeCommand
	if focused {
		value = renderBuffer(model.command, width-6)
	} else if model.busy {
		value = model.operation + "…"
	} else {
		value = "Type / for commands"
	}
	content := output.CommandPromptStyle.Render("> ") + value
	box := output.CommandBox(width, focused).Render(content)
	if focused {
		if suggestion, ok := model.commandSuggestion(); ok && strings.TrimSpace(model.command.String()) != suggestion.name {
			card := output.Suggestion(width).Render(
				output.CommandPromptStyle.Render(suggestion.name) + "  " + output.MutedStyle.Render(suggestion.description),
			)
			return card + "\n" + box
		}
	}
	return box
}

func (model *Model) helpView(width int) string {
	text := "[j/k] Scroll Log   [/] Focus Input   [q] Quit   NetSieve " + version.Version
	if model.mode == modeCommand {
		text = "Tab/Enter complete   ↑/↓ choose   Enter execute completed command   Esc cancel"
	} else if model.mode == modeSettings {
		text = "Tab / Shift+Tab switch field   Ctrl+S save   Esc cancel"
	} else if model.mode == modeConfirmExit {
		text = "y confirm exit   n / Esc / Enter cancel"
	}
	return output.Footer(width).Render(output.HelpStyle.Render(clip(text, maxInt(1, width-4))))
}

func (model *Model) settingsView(width int) string {
	labels := [...]string{"DoH endpoint", "Latency interval", "Latency-check domain", "Latency API path"}
	var builder strings.Builder
	builder.WriteString("Settings\n\n")
	for index, label := range labels {
		prefix := "  "
		if index == model.settings.active {
			prefix = "› "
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

func (model *Model) logHeader(width int) string {
	if width >= 100 {
		return strings.Join([]string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY", "CLIENT"}, "  ")
	}
	if width >= 66 {
		return strings.Join([]string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY"}, "  ")
	}
	return strings.Join([]string{"TIME", "TYPE", "DOMAIN", "STATUS"}, "  ")
}

func (model *Model) logRow(width int, event dns.QueryEvent) string {
	timestamp := event.Time.Local().Format("15:04:05")
	status := queryStatusLabel(event)
	duration := "—"
	if event.Duration > 0 {
		duration = fmt.Sprintf("%dms", event.Duration.Milliseconds())
	}
	if width >= 100 {
		return strings.Join([]string{
			fit(timestamp, 8), fit(event.Type, 7), fit(event.Domain, 34),
			fit(status, 9), fit(duration, 8), fit(event.Client, 20),
		}, "  ")
	}
	if width >= 66 {
		return strings.Join([]string{
			fit(timestamp, 8), fit(event.Type, 7), fit(event.Domain, maxInt(12, width-43)),
			fit(status, 9), fit(duration, 8),
		}, "  ")
	}
	return strings.Join([]string{
		fit(timestamp, 8), fit(event.Type, 6), fit(event.Domain, maxInt(10, width-31)),
		fit(status, 8),
	}, "  ")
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
		value = string(buffer.runes[:buffer.cursor]) + "▏" + string(buffer.runes[buffer.cursor:])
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
	runes := []rune(value)
	for len(runes) > 0 && lipgloss.Width(string(runes))+1 > width {
		runes = runes[:len(runes)-1]
	}
	if width == 1 {
		return "…"
	}
	return string(runes) + "…"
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
		lines[index] = clip(lines[index], width)
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}
