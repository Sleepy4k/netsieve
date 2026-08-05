//go:build windows

package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Windows keeps a separate resolver list per address family. Redirecting only
// IPv4 leaves a dual-stack host resolving through its original IPv6 servers,
// which silently bypasses the proxy, so both families are captured, redirected,
// and restored together.
type addressFamily struct {
	name     string
	loopback string
}

var addressFamilies = []addressFamily{
	{name: "ipv4", loopback: "127.0.0.1"},
	{name: "ipv6", loopback: "::1"},
}

// familyState is the captured resolver configuration for one address family.
// Supported is false when the family is disabled on the adapter, which is a
// normal condition rather than an error.
type familyState struct {
	Family    string   `json:"family"`
	Supported bool     `json:"supported"`
	DHCP      bool     `json:"dhcp"`
	Servers   []string `json:"servers"`
}

type platformState struct {
	Captured bool          `json:"captured"`
	Families []familyState `json:"families"`

	// DHCP and Servers are the pre-IPv6 journal fields. They are still decoded
	// so a recovery journal written by an older NetSieve remains restorable
	// after an upgrade; migrate() folds them into Families.
	DHCP    bool     `json:"dhcp,omitempty"`
	Servers []string `json:"servers,omitempty"`
}

func (state platformState) isZero() bool { return !state.Captured }

// migrate upgrades a legacy single-family journal to the current shape.
func (state platformState) migrate() platformState {
	if len(state.Families) > 0 || (!state.DHCP && len(state.Servers) == 0) {
		return state
	}
	state.Families = []familyState{{
		Family:    "ipv4",
		Supported: true,
		DHCP:      state.DHCP,
		Servers:   state.Servers,
	}}
	state.DHCP, state.Servers = false, nil
	return state
}

// validate rejects journal contents that cannot be restored. The journal is
// read straight from disk during startup recovery, so a truncated or edited
// file must produce an error here rather than a panic mid-restoration.
func (state platformState) validate() error {
	if !state.Captured {
		return errors.New("captured DNS state is empty")
	}
	if len(state.Families) == 0 {
		return errors.New("captured DNS state lists no address families")
	}
	for _, family := range state.Families {
		if strings.TrimSpace(family.Family) == "" {
			return errors.New("captured DNS state has an unnamed address family")
		}
		if !family.Supported || family.DHCP {
			continue
		}
		for _, server := range family.Servers {
			if net.ParseIP(server) == nil {
				return fmt.Errorf("captured %s DNS server %q is not an IP address", family.Family, server)
			}
		}
	}
	return nil
}

func capturePlatformState(ctx context.Context, manager *Manager) (platformState, error) {
	state := platformState{Captured: true}
	var captureErrors []error
	for _, family := range addressFamilies {
		captured, err := captureFamily(ctx, manager, family)
		if err != nil {
			// A family that is disabled on the adapter reports an error here.
			// Record it as unsupported and keep going; only losing every family
			// is fatal.
			captureErrors = append(captureErrors, err)
			state.Families = append(state.Families, familyState{Family: family.name})
			continue
		}
		state.Families = append(state.Families, captured)
	}
	if len(captureErrors) == len(addressFamilies) {
		return platformState{}, fmt.Errorf("capture DNS servers: %w", errors.Join(captureErrors...))
	}
	if err := state.validate(); err != nil {
		return platformState{}, err
	}
	return state, nil
}

func captureFamily(ctx context.Context, manager *Manager, family addressFamily) (familyState, error) {
	output, err := manager.run(ctx, "netsh", "interface", family.name, "show", "dnsservers", "name="+manager.adapter)
	if err != nil {
		return familyState{}, fmt.Errorf("%s: %w", family.name, err)
	}
	text := string(output)
	lower := strings.ToLower(text)
	state := familyState{
		Family:    family.name,
		Supported: true,
		DHCP: strings.Contains(lower, "configured through dhcp") ||
			(strings.Contains(lower, "configuration for interface") && strings.Contains(lower, "dhcp")),
	}
	for _, field := range strings.Fields(text) {
		candidate := strings.Trim(field, " ,;()[]")
		if ip := net.ParseIP(candidate); ip != nil {
			state.Servers = append(state.Servers, ip.String())
		}
	}
	if !state.DHCP && len(state.Servers) == 0 {
		// A statically configured adapter with no resolvers is legitimate;
		// restoring it means clearing the list again, which address=none does.
		return state, nil
	}
	return state, nil
}

func redirectPlatform(ctx context.Context, manager *Manager) error {
	saved := manager.saved.migrate()
	var redirected int
	var redirectErrors []error
	for _, family := range addressFamilies {
		if !familySupported(saved, family.name) {
			continue
		}
		_, err := manager.run(ctx, "netsh", "interface", family.name, "set", "dnsservers",
			"name="+manager.adapter, "source=static", "address="+family.loopback,
			"register=primary", "validate=no")
		if err != nil {
			redirectErrors = append(redirectErrors, fmt.Errorf("%s: %w", family.name, err))
			continue
		}
		redirected++
	}
	if redirected == 0 {
		if len(redirectErrors) == 0 {
			return errors.New("no supported address family to redirect")
		}
		return errors.Join(redirectErrors...)
	}
	// A partial redirect still leaks the un-redirected family, so surface it.
	return errors.Join(redirectErrors...)
}

func restorePlatform(ctx context.Context, manager *Manager, state platformState) error {
	state = state.migrate()
	if err := state.validate(); err != nil {
		return err
	}
	var restoreErrors []error
	for _, family := range state.Families {
		if !family.Supported {
			continue
		}
		if err := restoreFamily(ctx, manager, family); err != nil {
			restoreErrors = append(restoreErrors, fmt.Errorf("%s: %w", family.Family, err))
		}
	}
	return errors.Join(restoreErrors...)
}

func restoreFamily(ctx context.Context, manager *Manager, family familyState) error {
	if family.DHCP {
		_, err := manager.run(ctx, "netsh", "interface", family.Family, "set", "dnsservers",
			"name="+manager.adapter, "source=dhcp")
		return err
	}
	if len(family.Servers) == 0 {
		// address=none clears a static list; this is the branch that previously
		// indexed Servers[0] and panicked on a malformed journal.
		_, err := manager.run(ctx, "netsh", "interface", family.Family, "set", "dnsservers",
			"name="+manager.adapter, "source=static", "address=none", "validate=no")
		return err
	}

	if _, err := manager.run(ctx, "netsh", "interface", family.Family, "set", "dnsservers",
		"name="+manager.adapter, "source=static", "address="+family.Servers[0],
		"register=primary", "validate=no"); err != nil {
		return err
	}
	for index, server := range family.Servers[1:] {
		if _, err := manager.run(ctx, "netsh", "interface", family.Family, "add", "dnsservers",
			"name="+manager.adapter, "address="+server,
			"index="+strconv.Itoa(index+2), "validate=no"); err != nil {
			return err
		}
	}
	return nil
}

func familySupported(state platformState, name string) bool {
	for _, family := range state.Families {
		if family.Family == name {
			return family.Supported
		}
	}
	return false
}
