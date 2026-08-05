package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netsieve/internal/blocklist"
)

// A settings file written before the blocking section existed must survive the
// upgrade: an added field with a default is not a reason to lose a user's
// configuration.
func TestLoadMigratesSchemaVersionOneInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	legacy := `{
  "schema_version": 1,
  "doh_url": "https://saved.example/dns-query",
  "latency_interval": "7s",
  "latency_check_domain": "saved.example",
  "latency_check_path": "/saved"
}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := NewStore(path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want it migrated to %d", loaded.SchemaVersion, CurrentSchemaVersion)
	}
	if loaded.DoHURL != "https://saved.example/dns-query" || loaded.LatencyInterval != 7*time.Second {
		t.Fatalf("migration lost saved values: %+v", loaded)
	}
	if loaded.LatencyCheckDomain != "saved.example" || loaded.LatencyCheckPath != "/saved" {
		t.Fatalf("migration lost latency configuration: %+v", loaded)
	}
	if !loaded.Blocking.Enabled || loaded.Blocking.Mode != blocklist.DefaultMode {
		t.Fatalf("blocking defaults were not applied: %+v", loaded.Blocking)
	}

	// Saving migrates the file on disk so the next load needs no migration.
	if err := NewStore(path).Save(loaded); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"schema_version": 2`) || !strings.Contains(string(data), `"blocking"`) {
		t.Fatalf("saved file was not upgraded:\n%s", data)
	}
}

// A file from a newer build must fail loudly rather than being silently
// downgraded, which would discard settings this build cannot represent.
func TestLoadRejectsUnknownFutureSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	future := `{"schema_version": 99, "doh_url": "https://example.test/dns-query"}`
	if err := os.WriteFile(path, []byte(future), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(path).Load(); err == nil {
		t.Fatal("a future schema version was accepted")
	}
}

func TestBlockingRoundTripsThroughJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	value := Default()
	value.Blocking = Blocking{
		Enabled:         true,
		Mode:            blocklist.ModeZeroIP,
		RefreshInterval: 6 * time.Hour,
		Sources:         []string{"https://lists.example/hosts.txt", "/etc/netsieve/extra.txt"},
		Allow:           []string{"cdn.example.com"},
		Deny:            []string{"ads.example.com"},
	}
	store := NewStore(path)
	if err := store.Save(value); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Blocking.Mode != blocklist.ModeZeroIP || loaded.Blocking.RefreshInterval != 6*time.Hour {
		t.Fatalf("blocking = %+v", loaded.Blocking)
	}
	if len(loaded.Blocking.Sources) != 2 || loaded.Blocking.Deny[0] != "ads.example.com" {
		t.Fatalf("blocking lists = %+v", loaded.Blocking)
	}
}

func TestBlockingValidationRejectsBadInput(t *testing.T) {
	cases := map[string]Blocking{
		"unknown mode":     {Mode: "drop"},
		"short interval":   {Mode: blocklist.ModeNXDomain, RefreshInterval: time.Second},
		"bad source":       {Mode: blocklist.ModeNXDomain, Sources: []string{"ftp://lists.example/hosts"}},
		"bad deny domain":  {Mode: blocklist.ModeNXDomain, Deny: []string{"not a domain"}},
		"bad allow domain": {Mode: blocklist.ModeNXDomain, Allow: []string{"in valid.example"}},
	}
	for name, blocking := range cases {
		t.Run(name, func(t *testing.T) {
			settings := Default()
			settings.Blocking = blocking
			if err := settings.Validate(); err == nil {
				t.Fatalf("Validate accepted %+v", blocking)
			}
		})
	}
}

// An entry that normalizes to nothing, such as a bare root dot, is dropped
// rather than failing the whole settings file over a meaningless line.
func TestBlockingDropsEmptyRulesInsteadOfFailing(t *testing.T) {
	settings := Default()
	settings.Blocking.Allow = []string{".", "  ", "keep.example"}
	if err := settings.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	normalized := settings.Normalized()
	if len(normalized.Blocking.Allow) != 1 || normalized.Blocking.Allow[0] != "keep.example" {
		t.Fatalf("allow = %v, want only the usable entry retained", normalized.Blocking.Allow)
	}
}

// Duplicates and stray whitespace in a hand-edited file must not accumulate.
func TestBlockingNormalizationDeduplicates(t *testing.T) {
	settings := Default()
	settings.Blocking.Deny = []string{" Ads.Example.com ", "ads.example.com.", "other.example"}
	settings.Blocking.Sources = []string{" /a.txt ", "/a.txt", ""}
	normalized := settings.Normalized()

	if len(normalized.Blocking.Deny) != 2 || normalized.Blocking.Deny[0] != "ads.example.com" {
		t.Fatalf("deny = %v", normalized.Blocking.Deny)
	}
	if len(normalized.Blocking.Sources) != 1 {
		t.Fatalf("sources = %v", normalized.Blocking.Sources)
	}
}
