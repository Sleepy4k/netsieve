// Package config contains Netsieve runtime defaults and environment helpers.
package config

import (
	"time"
)

const (
	DefaultDoHURL             = "https://dns.thebamfams.web.id"
	DefaultListenAddr         = "127.0.0.1:53"
	DefaultLatencyCheckDomain = "hole.thebamfams.web.id"
	DefaultLatencyCheckPath   = "/api/info/login"
	EnvListenAddr             = "NETSIEVE_LISTEN_ADDR"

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
