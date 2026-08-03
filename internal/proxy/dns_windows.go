//go:build windows

package proxy

import (
	"context"
	"fmt"
	"net"
	"strings"
)

type platformState struct {
	Captured bool     `json:"captured"`
	DHCP     bool     `json:"dhcp"`
	Servers  []string `json:"servers"`
}

func (state platformState) isZero() bool { return !state.Captured }

func capturePlatformState(ctx context.Context, manager *Manager) (platformState, error) {
	output, err := manager.run(ctx, "netsh", "interface", "ipv4", "show", "dnsservers", "name="+manager.adapter)
	if err != nil {
		return platformState{}, fmt.Errorf("capture DNS servers: %w", err)
	}
	text := string(output)
	lower := strings.ToLower(text)
	state := platformState{
		Captured: true,
		DHCP: strings.Contains(lower, "configured through dhcp") ||
			strings.Contains(lower, "configuration for interface") && strings.Contains(lower, "dhcp"),
	}
	for _, field := range strings.Fields(text) {
		candidate := strings.Trim(field, " ,;()[]")
		if ip := net.ParseIP(candidate); ip != nil {
			state.Servers = append(state.Servers, ip.String())
		}
	}
	if !state.DHCP && len(state.Servers) == 0 {
		return platformState{}, fmt.Errorf("could not parse current Windows DNS configuration")
	}
	return state, nil
}

func redirectPlatform(ctx context.Context, manager *Manager) error {
	_, err := manager.run(ctx, "netsh", "interface", "ipv4", "set", "dnsservers", "name="+manager.adapter, "source=static", "address=127.0.0.1", "register=primary", "validate=no")
	return err
}

func restorePlatform(ctx context.Context, manager *Manager, state platformState) error {
	if state.DHCP {
		_, err := manager.run(ctx, "netsh", "interface", "ipv4", "set", "dnsservers", "name="+manager.adapter, "source=dhcp")
		return err
	}
	if _, err := manager.run(ctx, "netsh", "interface", "ipv4", "set", "dnsservers", "name="+manager.adapter, "source=static", "address="+state.Servers[0], "register=primary", "validate=no"); err != nil {
		return err
	}
	for index, server := range state.Servers[1:] {
		if _, err := manager.run(ctx, "netsh", "interface", "ipv4", "add", "dnsservers", "name="+manager.adapter, "address="+server, fmt.Sprintf("index=%d", index+2), "validate=no"); err != nil {
			return err
		}
	}
	return nil
}
