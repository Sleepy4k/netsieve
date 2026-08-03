// Package config contains Netsieve runtime defaults and environment helpers.
package config

import (
	"os"
	"time"
)

const (
	DefaultDoHURL             = "https://dns.thebamfams.web.id"
	DefaultListenAddr         = "127.0.0.1:53"
	DefaultLatencyCheckDomain = "hole.thebamfams.web.id"
	DefaultLatencyCheckPath   = "/api/info/login"

	DefaultTimeout         = 4 * time.Second
	HealthCheckTimeout     = 3 * time.Second
	DefaultLatencyInterval = 10 * time.Second
	ShutdownTimeout        = 15 * time.Second
	AdapterPollInterval    = 3 * time.Second
	UIRefreshInterval      = time.Second

	MaxDNSMessageSize    = 65535
	MaxConcurrentQueries = 32
	MaxEventBuffer       = 256
	MaxLogEntries        = 1000
)

// EnvString returns an environment string, or fallback when it is unset.
func EnvString(key, fallback string) string {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	return value
}
