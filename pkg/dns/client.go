package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"netsieve/pkg/config"
)

func (p *Proxy) prepareHTTPClient(ctx context.Context) error {
	p.upstreamMu.Lock()
	defer p.upstreamMu.Unlock()

	if p.httpClient != nil {
		return nil
	}

	client, err := newDoHClient(ctx, p.dohURL, config.DefaultTimeout)
	if err != nil {
		return err
	}
	p.httpClient = client
	return nil
}

// newDoHClient resolves the endpoint before system DNS is redirected and pins
// those addresses in the transport. This prevents recursive resolution of the
// DoH endpoint through Netsieve itself.
func newDoHClient(ctx context.Context, dohURL string, timeout time.Duration) (*http.Client, error) {
	endpoint, err := url.Parse(dohURL)
	if err != nil {
		return nil, fmt.Errorf("invalid DoH endpoint: %w", err)
	}
	if endpoint.Scheme != "https" && endpoint.Scheme != "http" {
		return nil, errors.New("DoH endpoint must use http or https")
	}
	if endpoint.Hostname() == "" {
		return nil, errors.New("DoH endpoint has no hostname")
	}

	host := endpoint.Hostname()
	port := endpoint.Port()
	if port == "" {
		if endpoint.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}

	ips, err := resolveEndpoint(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve DoH endpoint %q: %w", host, err)
	}

	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}
	var nextIP atomic.Uint32

	transport := defaultTransport()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.ForceAttemptHTTP2 = true
	transport.MaxIdleConns = 8
	transport.MaxIdleConnsPerHost = 8
	transport.IdleConnTimeout = 30 * time.Second
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		requestHost, requestPort, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(requestHost, host) || requestPort != port {
			return nil, fmt.Errorf("refusing unexpected redirect target %q", address)
		}

		start := int(nextIP.Add(1)-1) % len(ips)
		var dialErr error
		for offset := range ips {
			ip := ips[(start+offset)%len(ips)]
			conn, err := dialer.DialContext(
				ctx,
				network,
				net.JoinHostPort(ip.String(), requestPort),
			)
			if err == nil {
				return conn, nil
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

func defaultTransport() *http.Transport {
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		return transport.Clone()
	}
	return (&http.Transport{}).Clone()
}

func resolveEndpoint(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}

	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(resolved))
	ips := make([]net.IP, 0, len(resolved))
	for _, addr := range resolved {
		ip := addr.IP
		if ip == nil {
			continue
		}
		key := ip.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		ips = append(ips, ip)
	}
	if len(ips) == 0 {
		return nil, errors.New("hostname returned no IP addresses")
	}
	return ips, nil
}
