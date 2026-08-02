package tui

import (
	"time"

	"netsieve/pkg/config"
	"netsieve/pkg/dns"

	tea "github.com/charmbracelet/bubbletea"
)

type TickMsg time.Time

type LatencyMsg struct {
	Duration time.Duration
}

func TickEvery() tea.Cmd {
	return tea.Every(config.HealthCheckInterval, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}

func measureLatency(proxy *dns.Proxy) tea.Cmd {
	return func() tea.Msg {
		return LatencyMsg{Duration: proxy.MeasureLatency()}
	}
}
