//go:build windows

package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const testTimeout = time.Second

var errUnsupportedFamily = errors.New("The following command was not found")

type recordedCommand struct {
	name string
	args []string
}

// recordingRunner records every command and answers per address family, which
// is how a disabled IPv6 stack is simulated.
type recordingRunner struct {
	commands  []recordedCommand
	outputs   map[string]string
	familyErr map[string]error
}

func (runner *recordingRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	runner.commands = append(runner.commands, recordedCommand{name: name, args: append([]string(nil), args...)})
	family := ""
	if len(args) > 1 {
		family = args[1]
	}
	if err, ok := runner.familyErr[family]; ok && err != nil {
		return nil, err
	}
	return []byte(runner.outputs[family]), nil
}

// A journal that claims static configuration but lists no servers previously
// reached restorePlatform and panicked on Servers[0]. Recovery reads the journal
// straight from disk, so this must restore or error, never crash the tool whose
// job is giving the user their DNS back.
func TestRestorePlatformClearsStaticStateWithoutServers(t *testing.T) {
	state := platformState{
		Captured: true,
		Families: []familyState{{Family: "ipv4", Supported: true}},
	}
	runner := &recordingRunner{}
	manager := &Manager{adapter: "Wi-Fi", runner: runner, timeout: testTimeout}

	if err := restorePlatform(context.Background(), manager, state); err != nil {
		t.Fatalf("restore with an empty static list: %v", err)
	}
	if len(runner.commands) != 1 || !containsArg(runner.commands[0].args, "address=none") {
		t.Fatalf("commands = %+v, want a single address=none reset", runner.commands)
	}
}

func TestPlatformStateValidateRejectsMalformedJournals(t *testing.T) {
	cases := map[string]string{
		"not captured":     `{"captured":false}`,
		"no families":      `{"captured":true,"families":[]}`,
		"unnamed family":   `{"captured":true,"families":[{"family":"","supported":true}]}`,
		"bogus server":     `{"captured":true,"families":[{"family":"ipv4","supported":true,"servers":["not-an-ip"]}]}`,
		"truncated object": `{"captured":true}`,
	}
	for name, encoded := range cases {
		t.Run(name, func(t *testing.T) {
			var state platformState
			if err := json.Unmarshal([]byte(encoded), &state); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if err := state.migrate().validate(); err == nil {
				t.Fatalf("validate accepted %s", encoded)
			}
		})
	}
}

// A journal written before IPv6 support used a flat dhcp/servers shape. It must
// still restore after an upgrade rather than be rejected as unusable.
func TestPlatformStateMigratesLegacyJournal(t *testing.T) {
	var state platformState
	legacy := `{"captured":true,"dhcp":false,"servers":["10.0.0.1","10.0.0.2"]}`
	if err := json.Unmarshal([]byte(legacy), &state); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	migrated := state.migrate()
	if err := migrated.validate(); err != nil {
		t.Fatalf("validate migrated legacy journal: %v", err)
	}
	if len(migrated.Families) != 1 || migrated.Families[0].Family != "ipv4" {
		t.Fatalf("families = %+v", migrated.Families)
	}
	if strings.Join(migrated.Families[0].Servers, ",") != "10.0.0.1,10.0.0.2" {
		t.Fatalf("servers = %v", migrated.Families[0].Servers)
	}
}

// Redirecting only IPv4 leaves a dual-stack host resolving through its original
// IPv6 servers, silently bypassing the proxy while the UI reports ACTIVE.
func TestRedirectPlatformCoversBothAddressFamilies(t *testing.T) {
	runner := &recordingRunner{}
	manager := &Manager{
		adapter: "Wi-Fi",
		runner:  runner,
		timeout: testTimeout,
		saved: platformState{
			Captured: true,
			Families: []familyState{
				{Family: "ipv4", Supported: true, DHCP: true},
				{Family: "ipv6", Supported: true, DHCP: true},
			},
		},
	}
	if err := redirectPlatform(context.Background(), manager); err != nil {
		t.Fatalf("redirect: %v", err)
	}
	if len(runner.commands) != 2 {
		t.Fatalf("commands = %+v, want one per address family", runner.commands)
	}
	if !containsArg(runner.commands[0].args, "address=127.0.0.1") {
		t.Fatalf("ipv4 command = %+v", runner.commands[0])
	}
	if !containsArg(runner.commands[1].args, "address=::1") {
		t.Fatalf("ipv6 command = %+v", runner.commands[1])
	}
}

// A family that is disabled on the adapter makes netsh fail. That is a normal
// condition and must not abort the whole capture.
func TestCapturePlatformStateToleratesDisabledFamily(t *testing.T) {
	runner := &recordingRunner{
		outputs:   map[string]string{"ipv4": "Statically Configured DNS Servers: 10.0.0.1"},
		familyErr: map[string]error{"ipv6": errUnsupportedFamily},
	}
	manager := &Manager{adapter: "Wi-Fi", runner: runner, timeout: testTimeout}
	state, err := capturePlatformState(context.Background(), manager)
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if !familySupported(state, "ipv4") {
		t.Fatal("ipv4 should be supported")
	}
	if familySupported(state, "ipv6") {
		t.Fatal("a family netsh rejected should be recorded as unsupported")
	}
	if err := restorePlatform(context.Background(), manager, state); err != nil {
		t.Fatalf("restore should skip the unsupported family: %v", err)
	}
}

// Losing every address family means the adapter state was never captured, which
// must fail loudly rather than produce an unrestorable journal.
func TestCapturePlatformStateFailsWhenNoFamilyResponds(t *testing.T) {
	runner := &recordingRunner{familyErr: map[string]error{
		"ipv4": errUnsupportedFamily,
		"ipv6": errUnsupportedFamily,
	}}
	manager := &Manager{adapter: "Wi-Fi", runner: runner, timeout: testTimeout}
	if _, err := capturePlatformState(context.Background(), manager); err == nil {
		t.Fatal("capture succeeded with no usable address family")
	}
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}
