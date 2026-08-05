package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"netsieve/internal/config"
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
	resolved, _, err := resolveSettings(parsed, os.LookupEnv)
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
	t.Setenv(config.EnvListenAddr, "127.0.0.1:5454")
	parsed, err := parseOptions([]string{"-listen", "127.0.0.1:5353"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.isSet(flagListen) || parsed.listenAddr != "127.0.0.1:5353" {
		t.Fatalf("parsed = %+v", parsed)
	}
	resolved := applyEnvironmentOptions(parsed, os.LookupEnv)
	if resolved.listenAddr != "127.0.0.1:5353" {
		t.Fatalf("CLI listen overridden by environment: %q", resolved.listenAddr)
	}
}

func TestEnvironmentListenAddress(t *testing.T) {
	t.Setenv(config.EnvListenAddr, "127.0.0.1:5454")
	parsed, err := parseOptions(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	resolved := applyEnvironmentOptions(parsed, os.LookupEnv)
	if resolved.listenAddr != "127.0.0.1:5454" {
		t.Fatalf("listenAddr = %q", resolved.listenAddr)
	}
}

func TestDotEnvOverridesSavedSettingsAndDefaults(t *testing.T) {
	directory := t.TempDir()
	settingsPath := filepath.Join(directory, "settings.json")
	saved := storage.Default()
	saved.DoHURL = "https://saved.example/dns-query"
	saved.LatencyInterval = 7 * time.Second
	saved.LatencyCheckDomain = "saved.example"
	saved.HealthCheckDomain = "saved.example"
	saved.LatencyCheckPath = "/saved-health"
	if err := storage.NewStore(settingsPath).Save(saved); err != nil {
		t.Fatal(err)
	}

	dotEnvPath := filepath.Join(directory, ".env")
	dotEnvContents := fmt.Sprintf(`NETSIEVE_DOH_URL=https://dotenv.example/dns-query
NETSIEVE_LATENCY_INTERVAL=19s
NETSIEVE_LATENCY_DOMAIN=%s
NETSIEVE_LATENCY_PATH=/dotenv-health
NETSIEVE_LISTEN_ADDR=127.0.0.1:5454
NETSIEVE_SETTINGS_PATH=%s
`, config.DefaultLatencyCheckDomain, settingsPath)
	if err := os.WriteFile(dotEnvPath, []byte(dotEnvContents), 0o600); err != nil {
		t.Fatal(err)
	}
	dotEnv, err := config.ReadDotEnv(dotEnvPath)
	if err != nil {
		t.Fatal(err)
	}
	processValues := map[string]string{storage.EnvLatencyInterval: "23s"}
	lookup := layeredEnvironment(func(key string) (string, bool) {
		value, ok := processValues[key]
		return value, ok
	}, dotEnv)

	parsed, err := parseOptions([]string{"-latency-path", "/cli-health"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	parsed = applyEnvironmentOptions(parsed, lookup)
	resolved, store, err := resolveSettings(parsed, lookup)
	if err != nil {
		t.Fatal(err)
	}

	if store.Path() != settingsPath {
		t.Fatalf("settings path = %q, want %q", store.Path(), settingsPath)
	}
	if resolved.DoHURL != "https://dotenv.example/dns-query" {
		t.Fatalf("DoHURL = %q", resolved.DoHURL)
	}
	if resolved.LatencyInterval != 23*time.Second {
		t.Fatalf("LatencyInterval = %s, want process environment override", resolved.LatencyInterval)
	}
	if resolved.LatencyCheckDomain != config.DefaultLatencyCheckDomain {
		t.Fatalf("LatencyCheckDomain = %q", resolved.LatencyCheckDomain)
	}
	if resolved.HealthCheckDomain != config.DefaultLatencyCheckDomain {
		t.Fatalf("HealthCheckDomain = %q", resolved.HealthCheckDomain)
	}
	if resolved.LatencyCheckPath != "/cli-health" {
		t.Fatalf("LatencyCheckPath = %q, want CLI override", resolved.LatencyCheckPath)
	}
	if parsed.listenAddr != "127.0.0.1:5454" {
		t.Fatalf("listenAddr = %q", parsed.listenAddr)
	}
}
