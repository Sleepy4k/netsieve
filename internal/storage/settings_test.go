package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"netsieve/internal/config"
)

func TestSettingsJSONUsesHumanReadableDuration(t *testing.T) {
	value := Default()
	value.LatencyInterval = 15 * time.Second
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"latency_interval":"15s"`) {
		t.Fatalf("encoded settings = %s, want human-readable duration", encoded)
	}
	for _, expected := range []string{`"latency_check_domain":"hole.thebamfams.web.id"`, `"latency_check_path":"/api/info/login"`} {
		if !strings.Contains(string(encoded), expected) {
			t.Fatalf("encoded settings = %s, missing %s", encoded, expected)
		}
	}

	decoded := Default()
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(decoded, value) {
		t.Fatalf("decoded = %#v, want %#v", decoded, value)
	}
}

func TestSettingsValidation(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Settings)
	}{
		{"relative URL", func(value *Settings) { value.DoHURL = "/dns-query" }},
		{"unsupported scheme", func(value *Settings) { value.DoHURL = "ftp://example.com" }},
		{"short interval", func(value *Settings) { value.LatencyInterval = 500 * time.Millisecond }},
		{"long interval", func(value *Settings) { value.LatencyInterval = 25 * time.Hour }},
		{"root domain", func(value *Settings) { value.HealthCheckDomain = "." }},
		{"invalid domain", func(value *Settings) { value.HealthCheckDomain = "bad_domain.example" }},
		{"relative latency path", func(value *Settings) { value.LatencyCheckPath = "api/info/login" }},
		{"latency path query", func(value *Settings) { value.LatencyCheckPath = "/api/info/login?verbose=1" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := Default()
			test.change(&value)
			if err := value.Validate(); err == nil {
				t.Fatalf("Validate() accepted %#v", value)
			}
		})
	}

	value := Default()
	value.LatencyInterval = 0
	if err := value.Validate(); err != nil {
		t.Fatalf("Validate() rejected disabled latency checks: %v", err)
	}
}

func TestStoreMissingLoadAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	store := NewStore(path)
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load missing file: %v", err)
	}
	if !reflect.DeepEqual(loaded, Default()) {
		t.Fatalf("Load missing file = %#v, want defaults", loaded)
	}

	loaded.DoHURL = "https://resolver.example/dns-query"
	loaded.LatencyInterval = 30 * time.Second
	if err := store.Save(loaded); err != nil {
		t.Fatalf("Save: %v", err)
	}
	roundTrip, err := store.Load()
	if err != nil {
		t.Fatalf("Load saved file: %v", err)
	}
	if !reflect.DeepEqual(roundTrip, loaded) {
		t.Fatalf("Load saved file = %#v, want %#v", roundTrip, loaded)
	}

	if info, err := os.Stat(path); err != nil {
		t.Fatalf("Stat: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("settings mode = %o, want 600", info.Mode().Perm())
	}
}

func TestStoreSurfacesCorruptSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"latency_interval":"nope"}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := NewStore(path).Load(); err == nil {
		t.Fatal("Load accepted corrupt settings")
	}
}

func TestApplyEnvironment(t *testing.T) {
	values := map[string]string{
		EnvDoHURL:          "https://env.example/dns-query",
		EnvLatencyInterval: "1m",
		EnvLatencyDomain:   "health.example",
		EnvLatencyPath:     "/healthz",
	}
	lookup := func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
	got, err := ApplyEnvironmentWithLookup(Default(), lookup)
	if err != nil {
		t.Fatalf("applyEnvironment: %v", err)
	}
	if got.DoHURL != values[EnvDoHURL] || got.LatencyInterval != time.Minute || got.LatencyCheckDomain != values[EnvLatencyDomain] || got.LatencyCheckPath != values[EnvLatencyPath] {
		t.Fatalf("applyEnvironment = %#v", got)
	}
}

func TestEnvironmentDomainCanRestoreBuiltInDefault(t *testing.T) {
	base := Default()
	base.LatencyCheckDomain = "saved.example"
	base.HealthCheckDomain = "saved.example"
	lookup := func(key string) (string, bool) {
		if key == EnvLatencyDomain {
			return config.DefaultLatencyCheckDomain, true
		}
		return "", false
	}

	got, err := ApplyEnvironmentWithLookup(base, lookup)
	if err != nil {
		t.Fatalf("ApplyEnvironmentWithLookup: %v", err)
	}
	if got.LatencyCheckDomain != config.DefaultLatencyCheckDomain || got.HealthCheckDomain != config.DefaultLatencyCheckDomain {
		t.Fatalf("environment domain did not override saved aliases: %#v", got)
	}
}

func TestLegacyHealthDomainJSONMigrates(t *testing.T) {
	value := Default()
	if err := json.Unmarshal([]byte(`{"health_check_domain":"legacy.example","latency_interval":"5s"}`), &value); err != nil {
		t.Fatal(err)
	}
	if value.LatencyCheckDomain != "legacy.example" || value.HealthCheckDomain != "legacy.example" {
		t.Fatalf("legacy settings = %#v", value)
	}
}

func TestDefaultStoreHonorsEnvironmentPath(t *testing.T) {
	want := filepath.Join(t.TempDir(), "custom-settings.json")
	t.Setenv(EnvSettingsPath, want)
	store, err := DefaultStore()
	if err != nil {
		t.Fatalf("DefaultStore: %v", err)
	}
	if got := store.Path(); got != want {
		t.Fatalf("DefaultStore().Path() = %q, want %q", got, want)
	}
}
