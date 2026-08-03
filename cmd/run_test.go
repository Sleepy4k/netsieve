package cmd

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"netsieve/internal/storage"
)

func TestResolveSettingsPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := storage.NewStore(path)
	saved := storage.Default()
	saved.DoHURL = "https://saved.example/dns-query"
	saved.LatencyInterval = 7 * time.Second
	saved.HealthCheckDomain = "saved.example"
	if err := store.Save(saved); err != nil {
		t.Fatal(err)
	}

	t.Setenv(storage.EnvDoHURL, "https://env.example/dns-query")
	t.Setenv(storage.EnvLatencyInterval, "9s")
	t.Setenv(storage.EnvHealthDomain, "env.example")
	parsed, err := parseOptions([]string{
		"-settings", path,
		"-doh", "https://cli.example/dns-query",
		"-latency-interval", "11s",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	resolved, _, err := resolveSettings(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.DoHURL != "https://cli.example/dns-query" {
		t.Fatalf("DoHURL = %q", resolved.DoHURL)
	}
	if resolved.LatencyInterval != 11*time.Second {
		t.Fatalf("LatencyInterval = %s", resolved.LatencyInterval)
	}
	if resolved.HealthCheckDomain != "env.example" {
		t.Fatalf("HealthCheckDomain = %q", resolved.HealthCheckDomain)
	}
}

func TestParseOptionsTracksExplicitListenOverride(t *testing.T) {
	t.Setenv("NETSIEVE_LISTEN_ADDR", "127.0.0.1:5454")
	parsed, err := parseOptions([]string{"-listen", "127.0.0.1:5353"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.listenSet || parsed.listenAddr != "127.0.0.1:5353" {
		t.Fatalf("parsed = %+v", parsed)
	}
	resolved := applyEnvironmentOptions(parsed)
	if resolved.listenAddr != "127.0.0.1:5353" {
		t.Fatalf("CLI listen overridden by environment: %q", resolved.listenAddr)
	}
}

func TestEnvironmentListenAddress(t *testing.T) {
	t.Setenv("NETSIEVE_LISTEN_ADDR", "127.0.0.1:5454")
	parsed, err := parseOptions(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	resolved := applyEnvironmentOptions(parsed)
	if resolved.listenAddr != "127.0.0.1:5454" {
		t.Fatalf("listenAddr = %q", resolved.listenAddr)
	}
}
