package config

import "time"

const (
	AppName        = "Netsieve"
	DefaultDoHURL  = "https://dns.thebamfams.web.id"
	DefaultUDPAddr = "127.0.0.1:53"

	DefaultTimeout       = 4 * time.Second
	HealthCheckTimeout   = 3 * time.Second
	HealthCheckInterval  = 2 * time.Second
	MaxDNSMessageSize    = 65535
	MaxConcurrentQueries = 32
)
