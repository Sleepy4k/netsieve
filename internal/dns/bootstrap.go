package dns

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"

	"netsieve/internal/config"
)

// NewBootstrapResolver returns a resolver pinned to plain-UDP DNS servers, or
// nil when no servers are configured.
//
// It exists to break a genuine chicken-and-egg problem: once the host's DNS is
// pointed at NetSieve's own listener, resolving the DoH endpoint through the
// system resolver would have to go through the listener that is not up yet. The
// same applies after a crash leaves the host on loopback, which is exactly when
// recovery needs to work.
func NewBootstrapResolver(servers []string) *net.Resolver {
	servers = NormalizeServers(servers)
	if len(servers) == 0 {
		return nil
	}
	dialer := &net.Dialer{Timeout: config.BootstrapTimeout}
	var next atomic.Uint32
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			// The requested address is ignored on purpose: these servers are the
			// whole point of the bootstrap path.
			start := upstreamIndex(next.Add(1)-1, len(servers))
			var dialErr error
			for offset := range servers {
				server := servers[(start+offset)%len(servers)]
				connection, err := dialer.DialContext(ctx, network, server)
				if err == nil {
					return connection, nil
				}
				dialErr = err
			}
			if dialErr == nil {
				dialErr = errors.New("no bootstrap DNS server was reachable")
			}
			return nil, dialErr
		},
	}
}

// NormalizeServers trims and validates host:port bootstrap entries, defaulting
// the port to 53. Invalid entries are dropped rather than failing startup,
// because the bootstrap path is a fallback and must never be the reason
// NetSieve refuses to run.
func NormalizeServers(servers []string) []string {
	normalized := make([]string, 0, len(servers))
	seen := make(map[string]struct{}, len(servers))
	for _, server := range servers {
		server = strings.TrimSpace(server)
		if server == "" {
			continue
		}
		host, port, err := net.SplitHostPort(server)
		if err != nil {
			host, port = server, "53"
		}
		host = strings.TrimSpace(host)
		if host == "" || net.ParseIP(host) == nil {
			// A hostname here would need DNS to resolve, which is the very
			// thing the bootstrap resolver is standing in for.
			continue
		}
		address := net.JoinHostPort(host, port)
		if _, exists := seen[address]; exists {
			continue
		}
		seen[address] = struct{}{}
		normalized = append(normalized, address)
	}
	return normalized
}

// ParseServerList splits a comma or space separated bootstrap server list.
func ParseServerList(value string) []string {
	fields := strings.FieldsFunc(value, func(char rune) bool {
		return char == ',' || char == ' ' || char == '\t' || char == '\n'
	})
	return NormalizeServers(fields)
}
