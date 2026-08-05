package dns

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"netsieve/internal/config"
)

func newDoHClient(ctx context.Context, endpoint string, timeout time.Duration, bootstrap *net.Resolver) (*http.Client, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid DoH endpoint: %w", err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("DoH endpoint must use http or https")
	}
	if parsed.Hostname() == "" {
		return nil, errors.New("DoH endpoint has no hostname")
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return nil, errors.New("DoH endpoint must not contain credentials or a fragment")
	}

	host := parsed.Hostname()
	port := parsed.Port()
	if port == "" {
		if parsed.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	ips, err := resolveEndpoint(ctx, host, bootstrap)
	if err != nil {
		return nil, fmt.Errorf("resolve DoH endpoint %q: %w", host, err)
	}

	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	var nextIP atomic.Uint32
	transport := defaultTransport()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.ForceAttemptHTTP2 = true
	transport.MaxIdleConns = 8
	transport.MaxIdleConnsPerHost = 8
	transport.IdleConnTimeout = 30 * time.Second
	if parsed.Scheme == "https" {
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		} else {
			transport.TLSClientConfig = transport.TLSClientConfig.Clone()
			transport.TLSClientConfig.MinVersion = tls.VersionTLS12
		}
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		requestHost, requestPort, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(requestHost, host) || requestPort != port {
			return nil, fmt.Errorf("refusing unexpected upstream target %q", address)
		}

		start := upstreamIndex(nextIP.Add(1)-1, len(ips))
		var dialErr error
		for offset := range ips {
			ip := ips[(start+offset)%len(ips)]
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), requestPort))
			if err == nil {
				return connection, nil
			}
			dialErr = err
		}
		return nil, dialErr
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

// upstreamIndex reduces the round-robin counter to a valid address index. The
// modulus is taken in uint32 because int(uint32) wraps negative past 2^31 on
// 32-bit architectures, which would produce a negative slice index.
func upstreamIndex(counter uint32, addresses int) int {
	if addresses <= 0 {
		return 0
	}
	return int(counter % uint32(addresses))
}

func defaultTransport() *http.Transport {
	if transport, ok := http.DefaultTransport.(*http.Transport); ok && transport != nil {
		return transport.Clone()
	}
	return (&http.Transport{}).Clone()
}

// resolveEndpoint pins the endpoint's current addresses. It prefers the system
// resolver and falls back to the bootstrap servers, because the system resolver
// may be NetSieve's own listener — either the one about to start, or a stale
// loopback entry left behind by an interrupted run.
func resolveEndpoint(ctx context.Context, host string, bootstrap *net.Resolver) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	ips, systemErr := lookupIPs(ctx, net.DefaultResolver, host)
	if systemErr == nil {
		return ips, nil
	}
	if bootstrap == nil {
		return nil, systemErr
	}

	bootstrapCtx, cancel := context.WithTimeout(ctx, config.BootstrapTimeout)
	defer cancel()
	ips, bootstrapErr := lookupIPs(bootstrapCtx, bootstrap, host)
	if bootstrapErr != nil {
		return nil, fmt.Errorf("system resolver and bootstrap resolver both failed: %w",
			errors.Join(systemErr, bootstrapErr))
	}
	return ips, nil
}

func lookupIPs(ctx context.Context, resolver *net.Resolver, host string) ([]net.IP, error) {
	addresses, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(addresses))
	ips := make([]net.IP, 0, len(addresses))
	for _, address := range addresses {
		if address.IP == nil {
			continue
		}
		key := address.IP.String()
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		ips = append(ips, append(net.IP(nil), address.IP...))
	}
	if len(ips) == 0 {
		return nil, errors.New("hostname returned no IP addresses")
	}
	return ips, nil
}
