// Package config contains Netsieve runtime defaults and environment helpers.
package config

import (
	"time"
)

const (
	DefaultDoHURL             = "https://dns.thebamfams.web.id"
	DefaultListenAddr         = "127.0.0.1:53,[::1]:53"
	DefaultLatencyCheckDomain = "hole.thebamfams.web.id"
	DefaultLatencyCheckPath   = "/api/info/login"

	EnvListenAddr    = "NETSIEVE_LISTEN_ADDR"
	EnvBootstrapDNS  = "NETSIEVE_BOOTSTRAP_DNS"
	EnvBlockSources  = "NETSIEVE_BLOCK_SOURCES"
	EnvBlockEnabled  = "NETSIEVE_BLOCK_ENABLED"
	EnvBlockMode     = "NETSIEVE_BLOCK_MODE"
	EnvBlockInterval = "NETSIEVE_BLOCK_REFRESH_INTERVAL"

	DefaultTimeout         = 4 * time.Second
	HealthCheckTimeout     = 3 * time.Second
	DefaultLatencyInterval = 10 * time.Second
	ShutdownTimeout        = 15 * time.Second
	AdapterPollInterval    = 3 * time.Second
	UIRefreshInterval      = time.Second

	// BootstrapTimeout bounds one plain-UDP bootstrap lookup. It is short
	// because the fallback only runs when the system resolver has already
	// failed and the user is waiting.
	BootstrapTimeout = 2 * time.Second

	// DefaultBlockRefreshInterval is how often remote blocklist sources are
	// re-fetched. Published lists change daily at most.
	DefaultBlockRefreshInterval = 24 * time.Hour
	// BlockFetchTimeout bounds one blocklist download.
	BlockFetchTimeout = 30 * time.Second

	MaxDNSMessageSize    = 65535
	MaxConcurrentQueries = 32
	MaxEventBuffer       = 256
	MaxLogEntries        = 1000

	// MaxBlockSourceBytes and MaxBlockSourceRules bound one blocklist source.
	// Truncation is always reported rather than applied silently.
	MaxBlockSourceBytes = 50 << 20
	MaxBlockSourceRules = 5_000_000

	// DefaultCacheEntries bounds the in-memory response cache. Entries are
	// small and never persisted, so this is a memory ceiling rather than a
	// tuning knob.
	DefaultCacheEntries = 4096
	// MaxNegativeCacheTTL caps how long a negative answer is cached, even when
	// the authority section asks for longer.
	MaxNegativeCacheTTL = 5 * time.Minute
	// MaxCacheTTL caps how long any answer is cached.
	MaxCacheTTL = time.Hour
)

// DefaultBootstrapServers resolve the DoH endpoint when the system resolver
// cannot: while NetSieve's own listener is the configured system resolver, or
// after an interrupted run left the host pointed at loopback. A function rather
// than a package variable so callers cannot mutate the shared default.
func DefaultBootstrapServers() []string {
	return []string{"1.1.1.1:53", "9.9.9.9:53"}
}
