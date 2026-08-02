package tui

import (
	"fmt"
	"strings"

	"netsieve/pkg/config"
)

func (m Model) View() string {
	var sb strings.Builder

	sb.WriteString(TitleStyle.Render(
		fmt.Sprintf("🛡️  %s - DoH Encrypted Gateway", config.AppName),
	))
	sb.WriteString("\n\n")

	statusBadge := StatusDisconnected.Render("DISCONNECTED")
	if m.isConnected {
		statusBadge = StatusConnected.Render("CONNECTED")
	}

	latency := "Unreachable"
	if m.checking && m.latency == 0 {
		latency = "Checking..."
	} else if m.latency >= 0 {
		latency = fmt.Sprintf("%d ms", m.latency.Milliseconds())
	}

	info := fmt.Sprintf(
		"Status       : %s\n"+
			"Adapter      : %s\n"+
			"DoH Endpoint : %s\n"+
			"Latency      : %s\n"+
			"Queries Sent : %d",
		statusBadge,
		m.adapter,
		m.dohURL,
		latency,
		m.proxy.QueriesSent(),
	)

	box := BoxStyle
	if m.width > 0 {
		maxWidth := m.width - 2
		if maxWidth > 20 {
			box = box.MaxWidth(maxWidth)
		}
	}
	sb.WriteString(box.Render(info))
	sb.WriteString("\n\n")

	if m.err != nil {
		sb.WriteString(ErrorStyle.Render(fmt.Sprintf("⚠️  Error: %v", m.err)))
		sb.WriteString("\n\n")
	} else if m.statusMsg != "" {
		sb.WriteString(SubtleStyle.Render(m.statusMsg))
		sb.WriteString("\n\n")
	}

	for i, choice := range m.choices {
		cursor := " "
		renderedChoice := choice
		if m.cursor == i {
			cursor = "👉"
			renderedChoice = ActiveChoiceStyle.Render(choice)
		}
		sb.WriteString(fmt.Sprintf("%s %s\n", cursor, renderedChoice))
	}

	sb.WriteString("\n")
	sb.WriteString(HelpStyle.Render(
		"Use ↑/↓ or j/k to navigate • Enter to select • q to quit",
	))
	return sb.String()
}
