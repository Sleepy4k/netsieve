// Package storage validates and persists Netsieve user preferences.
package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"netsieve/internal/config"
	"netsieve/pkg/platform"
)

const CurrentSchemaVersion = 1

const (
	EnvDoHURL          = "NETSIEVE_DOH_URL"
	EnvLatencyInterval = "NETSIEVE_LATENCY_INTERVAL"
	EnvLatencyDomain   = "NETSIEVE_LATENCY_DOMAIN"
	EnvLatencyPath     = "NETSIEVE_LATENCY_PATH"
	EnvHealthDomain    = "NETSIEVE_HEALTH_DOMAIN"
	EnvSettingsPath    = "NETSIEVE_SETTINGS_PATH"
)

const (
	minimumLatencyInterval = time.Second
	maximumLatencyInterval = 24 * time.Hour
)

// Settings contains user-configurable Netsieve preferences.
type Settings struct {
	SchemaVersion      int           `json:"schema_version"`
	DoHURL             string        `json:"doh_url"`
	LatencyInterval    time.Duration `json:"-"`
	LatencyCheckDomain string        `json:"latency_check_domain"`
	LatencyCheckPath   string        `json:"latency_check_path"`
	// HealthCheckDomain is a compatibility alias. New code should use
	// LatencyCheckDomain; both values are normalized before validation and
	// persistence.
	HealthCheckDomain string `json:"-"`
}

// Default returns a fresh set of supported defaults.
func Default() Settings {
	return Settings{
		SchemaVersion:      CurrentSchemaVersion,
		DoHURL:             config.DefaultDoHURL,
		LatencyInterval:    config.DefaultLatencyInterval,
		LatencyCheckDomain: config.DefaultLatencyCheckDomain,
		LatencyCheckPath:   config.DefaultLatencyCheckPath,
		HealthCheckDomain:  config.DefaultLatencyCheckDomain,
	}
}

// Validate checks that settings can be used safely by the DNS proxy.
func (settings Settings) Validate() error {
	settings = settings.normalized()
	if settings.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("unsupported settings schema version %d", settings.SchemaVersion)
	}
	if err := validateDoHURL(settings.DoHURL); err != nil {
		return fmt.Errorf("doh_url: %w", err)
	}
	if settings.LatencyInterval != 0 && (settings.LatencyInterval < minimumLatencyInterval || settings.LatencyInterval > maximumLatencyInterval) {
		return fmt.Errorf("latency_interval must be 0 (disabled) or between %s and %s", minimumLatencyInterval, maximumLatencyInterval)
	}
	if err := validateDomain(settings.LatencyCheckDomain); err != nil {
		return fmt.Errorf("latency_check_domain: %w", err)
	}
	if err := validateLatencyPath(settings.LatencyCheckPath); err != nil {
		return fmt.Errorf("latency_check_path: %w", err)
	}
	return nil
}

// Normalized returns settings with compatibility aliases and omitted optional
// values resolved to their canonical fields.
func (settings Settings) Normalized() Settings { return settings.normalized() }

func (settings Settings) normalized() Settings {
	legacyDomain := strings.TrimSpace(settings.HealthCheckDomain)
	canonicalDomain := strings.TrimSpace(settings.LatencyCheckDomain)
	if canonicalDomain == "" || (canonicalDomain == config.DefaultLatencyCheckDomain && legacyDomain != "" && legacyDomain != config.DefaultLatencyCheckDomain) {
		settings.LatencyCheckDomain = legacyDomain
	}
	if settings.LatencyCheckDomain == "" {
		settings.LatencyCheckDomain = config.DefaultLatencyCheckDomain
	}
	if strings.TrimSpace(settings.LatencyCheckPath) == "" {
		settings.LatencyCheckPath = config.DefaultLatencyCheckPath
	}
	settings.HealthCheckDomain = settings.LatencyCheckDomain
	return settings
}

func validateLatencyPath(value string) error {
	path := strings.TrimSpace(value)
	if path == "" || !strings.HasPrefix(path, "/") {
		return errors.New("must be an absolute URL path beginning with /")
	}
	parsed, err := url.Parse(path)
	if err != nil || parsed.Path != path || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("must be a path without query parameters or a fragment")
	}
	if len(path) > 512 {
		return errors.New("is too long")
	}
	return nil
}

func validateDoHURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("must use an absolute http or https URL")
	}
	if !parsed.IsAbs() || parsed.Hostname() == "" {
		return errors.New("must be absolute and include a hostname")
	}
	if parsed.User != nil {
		return errors.New("must not include user credentials")
	}
	if parsed.Fragment != "" {
		return errors.New("must not include a fragment")
	}
	return nil
}

func validateDomain(value string) error {
	domain := strings.TrimSuffix(strings.TrimSpace(value), ".")
	if domain == "" || domain == "." {
		return errors.New("must be a non-root domain")
	}
	if len(domain) > 253 {
		return errors.New("is longer than 253 characters")
	}
	if net.ParseIP(domain) != nil {
		return errors.New("must be a DNS domain, not an IP address")
	}

	for _, label := range strings.Split(domain, ".") {
		if label == "" || len(label) > 63 {
			return errors.New("contains an empty or overlong label")
		}
		for index, char := range label {
			last := index == len(label)-1
			if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') {
				continue
			}
			if char == '-' && index > 0 && !last {
				continue
			}
			if unicode.IsLetter(char) {
				return errors.New("must use ASCII or punycode labels")
			}
			return fmt.Errorf("contains invalid character %q", char)
		}
	}
	return nil
}

// MarshalJSON writes durations as human-readable strings such as "5s".
func (settings Settings) MarshalJSON() ([]byte, error) {
	type persistedSettings struct {
		SchemaVersion      int    `json:"schema_version"`
		DoHURL             string `json:"doh_url"`
		LatencyInterval    string `json:"latency_interval"`
		LatencyCheckDomain string `json:"latency_check_domain"`
		LatencyCheckPath   string `json:"latency_check_path"`
	}
	settings = settings.normalized()
	return json.Marshal(persistedSettings{
		SchemaVersion:      settings.SchemaVersion,
		DoHURL:             settings.DoHURL,
		LatencyInterval:    settings.LatencyInterval.String(),
		LatencyCheckDomain: settings.LatencyCheckDomain,
		LatencyCheckPath:   settings.LatencyCheckPath,
	})
}

// UnmarshalJSON reads human-readable duration strings while preserving
// defaults already present in the receiver for omitted fields.
func (settings *Settings) UnmarshalJSON(data []byte) error {
	if settings == nil {
		return errors.New("cannot unmarshal settings into nil receiver")
	}
	type persistedSettings struct {
		SchemaVersion      *int    `json:"schema_version"`
		DoHURL             *string `json:"doh_url"`
		LatencyInterval    *string `json:"latency_interval"`
		LatencyCheckDomain *string `json:"latency_check_domain"`
		LatencyCheckPath   *string `json:"latency_check_path"`
		HealthCheckDomain  *string `json:"health_check_domain"`
	}

	var persisted persistedSettings
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&persisted); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("settings must contain one JSON object")
	}

	if persisted.SchemaVersion != nil {
		settings.SchemaVersion = *persisted.SchemaVersion
	}
	if persisted.DoHURL != nil {
		settings.DoHURL = *persisted.DoHURL
	}
	if persisted.LatencyInterval != nil {
		duration, err := time.ParseDuration(strings.TrimSpace(*persisted.LatencyInterval))
		if err != nil {
			return fmt.Errorf("latency_interval: %w", err)
		}
		settings.LatencyInterval = duration
	}
	if persisted.LatencyCheckDomain != nil {
		settings.LatencyCheckDomain = *persisted.LatencyCheckDomain
	} else if persisted.HealthCheckDomain != nil {
		settings.LatencyCheckDomain = *persisted.HealthCheckDomain
	}
	if persisted.LatencyCheckPath != nil {
		settings.LatencyCheckPath = *persisted.LatencyCheckPath
	}
	*settings = settings.normalized()
	return nil
}

// ApplyEnvironment overlays supported process environment variables onto a
// base value.
func ApplyEnvironment(base Settings) (Settings, error) {
	return ApplyEnvironmentWithLookup(base, os.LookupEnv)
}

// ApplyEnvironmentWithLookup overlays supported environment values onto a
// base setting. The lookup function lets the application compose dotenv,
// process, and test environments without mutating global process state.
func ApplyEnvironmentWithLookup(base Settings, lookup func(string) (string, bool)) (Settings, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	result := base
	if value, ok := lookup(EnvDoHURL); ok {
		result.DoHURL = strings.TrimSpace(value)
	}
	if value, ok := lookup(EnvLatencyInterval); ok {
		duration, err := time.ParseDuration(strings.TrimSpace(value))
		if err != nil {
			return Settings{}, fmt.Errorf("%s: %w", EnvLatencyInterval, err)
		}
		result.LatencyInterval = duration
	}
	if value, ok := lookup(EnvLatencyDomain); ok {
		result.LatencyCheckDomain = strings.TrimSpace(value)
		// Keep the compatibility field synchronized even when the canonical
		// value is the built-in default. Otherwise normalized() can mistake a
		// dotenv override for an omitted canonical field and restore a saved
		// legacy value.
		result.HealthCheckDomain = result.LatencyCheckDomain
	} else if value, ok := lookup(EnvHealthDomain); ok {
		result.LatencyCheckDomain = strings.TrimSpace(value)
		result.HealthCheckDomain = result.LatencyCheckDomain
	}
	if value, ok := lookup(EnvLatencyPath); ok {
		result.LatencyCheckPath = strings.TrimSpace(value)
	}
	result = result.normalized()
	if err := result.Validate(); err != nil {
		return Settings{}, fmt.Errorf("environment settings: %w", err)
	}
	return result, nil
}

// Store persists settings at one explicit filesystem path.
type Store struct {
	path string
}

// NewStore creates a settings store for path.
func NewStore(path string) *Store {
	return &Store{path: filepath.Clean(path)}
}

// DefaultStore creates a settings store at the current platform's default path.
func DefaultStore() (*Store, error) {
	return DefaultStoreWithLookup(os.LookupEnv)
}

// DefaultStoreWithLookup creates a settings store using an injected
// environment lookup. This keeps dotenv values effective for the settings
// path while preserving process-environment precedence in the caller.
func DefaultStoreWithLookup(lookup func(string) (string, bool)) (*Store, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	if path, configured := lookup(EnvSettingsPath); configured && strings.TrimSpace(path) != "" {
		return NewStore(strings.TrimSpace(path)), nil
	}
	path, err := platform.SettingsPath()
	if err != nil {
		return nil, fmt.Errorf("resolve settings path: %w", err)
	}
	return NewStore(path), nil
}

// Path returns the store's settings file path.
func (store *Store) Path() string {
	if store == nil {
		return ""
	}
	return store.path
}

// Load reads and validates saved settings. A missing file returns defaults.
func (store *Store) Load() (Settings, error) {
	if err := store.validatePath(); err != nil {
		return Settings{}, err
	}
	file, err := os.Open(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("open settings: %w", err)
	}
	defer file.Close()

	settings := Default()
	decoder := json.NewDecoder(io.LimitReader(file, 1024*1024))
	if err := decoder.Decode(&settings); err != nil {
		return Settings{}, fmt.Errorf("decode settings: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return Settings{}, err
	}
	if err := settings.Validate(); err != nil {
		return Settings{}, fmt.Errorf("validate settings: %w", err)
	}
	return settings, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("settings file contains multiple JSON values")
		}
		return fmt.Errorf("decode trailing settings data: %w", err)
	}
	return nil
}

// Save validates and atomically writes settings using private permissions.
func (store *Store) Save(settings Settings) error {
	settings = settings.normalized()
	if err := store.validatePath(); err != nil {
		return err
	}
	if err := settings.Validate(); err != nil {
		return fmt.Errorf("validate settings: %w", err)
	}

	directory := filepath.Dir(store.path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create settings directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary settings file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)

	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return fmt.Errorf("set settings permissions: %w", err)
	}
	encoder := json.NewEncoder(temporary)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(settings); err != nil {
		temporary.Close()
		return fmt.Errorf("encode settings: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("sync settings: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close settings: %w", err)
	}
	if err := os.Rename(temporaryPath, store.path); err != nil {
		return fmt.Errorf("replace settings: %w", err)
	}
	return nil
}

func (store *Store) validatePath() error {
	if store == nil || store.path == "" || store.path == "." {
		return errors.New("settings path is empty")
	}
	return nil
}
