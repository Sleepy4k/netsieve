//go:build linux

package proxy

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type platformState struct {
	Captured     bool   `json:"captured"`
	DNSOutput    string `json:"dns_output"`
	DomainOutput string `json:"domain_output"`
}

func (state platformState) isZero() bool {
	return !state.Captured
}

// validate rejects journal contents that cannot be restored. The recovery
// journal is read straight from disk at startup, so a truncated or edited file
// must fail here rather than during restoration.
func (state platformState) validate() error {
	if !state.Captured {
		return errors.New("captured DNS state is empty")
	}
	if strings.TrimSpace(state.DNSOutput) == "" && strings.TrimSpace(state.DomainOutput) == "" {
		return errors.New("captured DNS state contains no resolvectl output")
	}
	return nil
}

func capturePlatformState(ctx context.Context, manager *Manager) (platformState, error) {
	dnsOutput, err := manager.run(ctx, "resolvectl", "dns", manager.adapter)
	if err != nil {
		return platformState{}, fmt.Errorf("capture DNS servers: %w", err)
	}
	domainOutput, err := manager.run(ctx, "resolvectl", "domain", manager.adapter)
	if err != nil {
		return platformState{}, fmt.Errorf("capture DNS domains: %w", err)
	}
	return platformState{
		Captured:     true,
		DNSOutput:    strings.TrimSpace(string(dnsOutput)),
		DomainOutput: strings.TrimSpace(string(domainOutput)),
	}, nil
}

func redirectPlatform(ctx context.Context, manager *Manager) error {
	if _, err := manager.run(ctx, "resolvectl", "dns", manager.adapter, "127.0.0.1"); err != nil {
		return fmt.Errorf("set loopback DNS server: %w", err)
	}
	if _, err := manager.run(ctx, "resolvectl", "domain", manager.adapter, "~."); err != nil {
		return fmt.Errorf("set catch-all DNS route: %w", err)
	}
	return nil
}

func restorePlatform(ctx context.Context, manager *Manager, state platformState) error {
	var restoreErrors []error
	if _, err := manager.run(ctx, "resolvectl", "revert", manager.adapter); err != nil {
		restoreErrors = append(restoreErrors, fmt.Errorf("revert adapter DNS: %w", err))
	}

	dnsServers := parseResolvectlValues(state.DNSOutput, "DNS Servers:")
	if len(dnsServers) == 0 {
		dnsServers = parseResolvectlValues(state.DNSOutput, "DNS Server:")
	}
	if len(dnsServers) == 0 {
		dnsServers = parseResolvectlLinkValues(state.DNSOutput)
	}
	if len(dnsServers) > 0 {
		arguments := append([]string{"dns", manager.adapter}, dnsServers...)
		if _, err := manager.run(ctx, "resolvectl", arguments...); err != nil {
			restoreErrors = append(restoreErrors, fmt.Errorf("restore DNS servers: %w", err))
		}
	}
	domains := parseResolvectlValues(state.DomainOutput, "Domains:")
	if len(domains) == 0 {
		domains = parseResolvectlLinkValues(state.DomainOutput)
	}
	if len(domains) > 0 {
		arguments := append([]string{"domain", manager.adapter}, domains...)
		if _, err := manager.run(ctx, "resolvectl", arguments...); err != nil {
			restoreErrors = append(restoreErrors, fmt.Errorf("restore DNS domains: %w", err))
		}
	}
	return errors.Join(restoreErrors...)
}

func parseResolvectlLinkValues(output string) []string {
	lines := strings.Split(output, "\n")
	values := make([]string, 0, 2)
	collecting := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if marker := strings.Index(trimmed, "):"); marker >= 0 {
			if collecting {
				break
			}
			collecting = true
			values = append(values, strings.Fields(strings.TrimSpace(trimmed[marker+2:]))...)
			continue
		}
		if collecting {
			if trimmed == "" {
				break
			}
			values = append(values, strings.Fields(trimmed)...)
		}
	}
	return cleanResolvectlValues(values)
}

func parseResolvectlValues(output, label string) []string {
	lines := strings.Split(output, "\n")
	values := make([]string, 0, 2)
	collecting := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if index := strings.Index(trimmed, label); index >= 0 {
			collecting = true
			values = append(values, strings.Fields(strings.TrimSpace(trimmed[index+len(label):]))...)
			continue
		}
		if collecting {
			if trimmed == "" || (len(line) == len(strings.TrimLeft(line, " \t")) && strings.Contains(trimmed, ":")) {
				break
			}
			values = append(values, strings.Fields(trimmed)...)
		}
	}
	return cleanResolvectlValues(values)
}

func cleanResolvectlValues(values []string) []string {
	cleaned := values[:0]
	for _, value := range values {
		if value == "" || strings.EqualFold(value, "(none)") || strings.EqualFold(value, "none") {
			continue
		}
		cleaned = append(cleaned, value)
	}
	return cleaned
}
