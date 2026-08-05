//go:build darwin

package proxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

type platformState struct {
	Captured bool     `json:"captured"`
	Service  string   `json:"service"`
	Servers  []string `json:"servers"`
	Empty    bool     `json:"empty"`
}

func (state platformState) isZero() bool { return !state.Captured }

// validate rejects journal contents that cannot be restored. The recovery
// journal is read straight from disk at startup, so a truncated or edited file
// must fail here rather than during restoration.
func (state platformState) validate() error {
	if !state.Captured {
		return errors.New("captured DNS state is empty")
	}
	if strings.TrimSpace(state.Service) == "" {
		return errors.New("captured DNS state has no network service name")
	}
	for _, server := range state.Servers {
		if net.ParseIP(server) == nil {
			return fmt.Errorf("captured DNS server %q is not an IP address", server)
		}
	}
	return nil
}

func capturePlatformState(ctx context.Context, manager *Manager) (platformState, error) {
	service, err := darwinService(ctx, manager, manager.adapter)
	if err != nil {
		return platformState{}, err
	}
	output, err := manager.run(ctx, "networksetup", "-getdnsservers", service)
	if err != nil {
		return platformState{}, fmt.Errorf("capture DNS servers: %w", err)
	}
	text := strings.TrimSpace(string(output))
	state := platformState{Captured: true, Service: service}
	if strings.Contains(strings.ToLower(text), "aren't any dns servers") {
		state.Empty = true
	} else {
		state.Servers = strings.Fields(text)
	}
	return state, nil
}

func redirectPlatform(ctx context.Context, manager *Manager) error {
	service := manager.saved.Service
	if service == "" {
		service = manager.adapter
	}
	_, err := manager.run(ctx, "networksetup", "-setdnsservers", service, "127.0.0.1")
	return err
}

func restorePlatform(ctx context.Context, manager *Manager, state platformState) error {
	arguments := []string{"-setdnsservers", state.Service}
	if state.Empty || len(state.Servers) == 0 {
		arguments = append(arguments, "Empty")
	} else {
		arguments = append(arguments, state.Servers...)
	}
	_, err := manager.run(ctx, "networksetup", arguments...)
	return err
}

func darwinService(ctx context.Context, manager *Manager, adapter string) (string, error) {
	output, err := manager.run(ctx, "networksetup", "-listnetworkserviceorder")
	if err != nil {
		return "", fmt.Errorf("list network services: %w", err)
	}
	service := ""
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "(") && !strings.HasPrefix(line, "(Hardware Port:") {
			if closeIndex := strings.Index(line, ") "); closeIndex >= 0 {
				service = strings.TrimPrefix(strings.TrimSpace(line[closeIndex+2:]), "*")
			}
			continue
		}
		if service != "" && strings.Contains(line, "Device: "+adapter+")") {
			return service, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return adapter, nil
}
