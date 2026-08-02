package tui

import (
	"context"
	"fmt"
	"time"

	"netsieve/pkg/config"
	"netsieve/pkg/dns"
	"netsieve/pkg/network"

	tea "github.com/charmbracelet/bubbletea"
)

type Model struct {
	dohURL      string
	proxy       *dns.Proxy
	adapter     string
	isConnected bool
	latency     time.Duration
	checking    bool
	cursor      int
	choices     []string
	statusMsg   string
	err         error
	width       int
}

func NewModel(dohURL string) Model {
	if dohURL == "" {
		dohURL = config.DefaultDoHURL
	}
	return Model{
		dohURL:    dohURL,
		proxy:     dns.NewProxy(dohURL),
		adapter:   network.GetPrimaryAdapter(),
		checking:  true,
		choices:   []string{"Toggle Connection", "Refresh Stats", "Exit"},
		statusMsg: "Ready to activate Netsieve tunnel",
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(TickEvery(), measureLatency(m.proxy))
}

// Cleanup restores OS DNS settings before stopping the local proxy. It is
// safe to call repeatedly.
func (m *Model) Cleanup() error {
	if !m.isConnected && !m.proxy.IsRunning() {
		m.proxy.Stop()
		return nil
	}

	if err := network.RestoreSystemDNS(m.adapter); err != nil {
		return err
	}
	m.proxy.Stop()
	m.isConnected = false
	return nil
}

func (m *Model) connect() error {
	if m.isConnected {
		return nil
	}
	prepareCtx, cancel := context.WithTimeout(context.Background(), config.DefaultTimeout)
	defer cancel()
	if err := m.proxy.Prepare(prepareCtx); err != nil {
		return fmt.Errorf("could not prepare DoH endpoint: %w", err)
	}
	if err := m.proxy.Start(); err != nil {
		return fmt.Errorf(
			"failed to start DNS proxy (port 53 may require administrator/root): %w",
			err,
		)
	}
	if err := network.SetSystemDNS(m.adapter); err != nil {
		m.proxy.Stop()
		return fmt.Errorf("system DNS routing failed: %w", err)
	}

	m.isConnected = true
	return nil
}

func (m *Model) disconnect() error {
	if !m.isConnected {
		return nil
	}
	if err := network.RestoreSystemDNS(m.adapter); err != nil {
		return fmt.Errorf("could not restore system DNS; tunnel left active: %w", err)
	}

	m.proxy.Stop()
	m.isConnected = false
	return nil
}

func (m *Model) setError(err error) {
	m.err = err
	if err != nil {
		m.statusMsg = ""
	}
}
