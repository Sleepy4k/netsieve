package platform

import (
	"net"
	"path/filepath"
	"testing"
)

func TestDetectShell(t *testing.T) {
	environment := map[string]string{
		"SHELL":   "/usr/bin/zsh",
		"COMSPEC": `C:\Windows\System32\cmd.exe`,
	}
	getenv := func(key string) string { return environment[key] }

	if got, want := detectShell("linux", getenv), "zsh"; got != want {
		t.Fatalf("detectShell(linux) = %q, want %q", got, want)
	}
	if got, want := detectShell("windows", getenv), `C:\Windows\System32\cmd.exe`; got != want && got != "cmd.exe" {
		t.Fatalf("detectShell(windows) = %q, want shell executable", got)
	}
}

func TestSettingsPathForLinuxRoot(t *testing.T) {
	if got, want := settingsPathForHome("/root"), filepath.Join("/root", ".netsieve", "settings.json"); got != want {
		t.Fatalf("settingsPathForHome(/root) = %q, want %q", got, want)
	}
}

func TestRecoveryPathUsesPrivateNetsieveDirectory(t *testing.T) {
	home := t.TempDir()
	got := recoveryPathForHome(home)
	if want := filepath.Join(home, ".netsieve", "network-state.json"); got != want {
		t.Fatalf("recovery path = %q, want %q", got, want)
	}
}

func TestSelectPrimaryInterface(t *testing.T) {
	candidates := []interfaceCandidate{
		{name: "lo", flags: net.FlagUp | net.FlagLoopback, ips: []net.IP{net.ParseIP("127.0.0.1")}},
		{name: "eth0", flags: net.FlagUp, ips: []net.IP{net.ParseIP("192.0.2.10")}},
		{name: "wlan0", flags: net.FlagUp, ips: []net.IP{net.ParseIP("198.51.100.8")}},
	}

	if got, want := selectPrimaryInterface(candidates, net.ParseIP("198.51.100.8")), "wlan0"; got != want {
		t.Fatalf("selectPrimaryInterface(default route) = %q, want %q", got, want)
	}
	if got, want := selectPrimaryInterface(candidates, nil), "eth0"; got != want {
		t.Fatalf("selectPrimaryInterface(fallback) = %q, want %q", got, want)
	}
}

func TestFallbackAdapterName(t *testing.T) {
	tests := map[string]string{"linux": "eth0", "darwin": "en0", "windows": "Wi-Fi"}
	for goos, want := range tests {
		if got := fallbackAdapterName(goos); got != want {
			t.Errorf("fallbackAdapterName(%q) = %q, want %q", goos, got, want)
		}
	}
}
