package tui

import (
	"fmt"

	"netsieve/pkg/network"

	tea "github.com/charmbracelet/bubbletea"
)

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case TickMsg:
		if m.checking {
			return m, TickEvery()
		}
		m.checking = true
		return m, tea.Batch(TickEvery(), measureLatency(m.proxy))

	case LatencyMsg:
		m.latency = msg.Duration
		m.checking = false
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			if err := m.Cleanup(); err != nil {
				m.setError(fmt.Errorf("Netsieve cleanup failed: %w", err))
				return m, nil
			}
			return m, tea.Quit

		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.choices)-1 {
				m.cursor++
			}
		case "enter", " ":
			switch m.cursor {
			case 0:
				if m.isConnected {
					if err := m.disconnect(); err != nil {
						m.setError(err)
						return m, nil
					}
					m.err = nil
					m.statusMsg = "Netsieve disconnected. Default DNS restored."
				} else {
					if err := m.connect(); err != nil {
						m.setError(err)
						return m, nil
					}
					m.err = nil
					m.statusMsg = "Netsieve active. All DNS queries are secured via DoH."
				}

			case 1:
				if !m.isConnected {
					m.adapter = network.GetPrimaryAdapter()
				}
				m.checking = true
				m.statusMsg = "Refreshing endpoint health and statistics..."
				return m, measureLatency(m.proxy)

			case 2:
				if err := m.Cleanup(); err != nil {
					m.setError(fmt.Errorf("Netsieve cleanup failed: %w", err))
					return m, nil
				}
				return m, tea.Quit
			}
		}
	}
	return m, nil
}
