package dns

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"netsieve/pkg/config"
)

// A minimal recursive query for the root NS records. Using a valid DNS
// message avoids relying on non-standard HEAD handling at DoH endpoints.
var healthCheckQuery = []byte{
	0x00, 0x00, // transaction ID
	0x01, 0x00, // recursion desired
	0x00, 0x01, // one question
	0x00, 0x00, // no answers
	0x00, 0x00, // no authority records
	0x00, 0x00, // no additional records
	0x00,       // root label
	0x00, 0x02, // NS
	0x00, 0x01, // IN
}

// MeasureLatency measures a complete RFC 8484 POST request. A negative
// duration means the endpoint was unreachable or returned an invalid status.
func MeasureLatency(dohURL string) time.Duration {
	if dohURL == "" {
		dohURL = config.DefaultDoHURL
	}

	ctx, cancel := context.WithTimeout(context.Background(), config.HealthCheckTimeout)
	defer cancel()

	client, err := newDoHClient(ctx, dohURL, config.HealthCheckTimeout)
	if err != nil {
		return -1
	}
	defer client.CloseIdleConnections()
	return measureLatency(ctx, client, dohURL)
}

// MeasureLatency checks the configured endpoint with the proxy's pinned HTTP
// transport, so it remains safe after system DNS is redirected.
func (p *Proxy) MeasureLatency() time.Duration {
	ctx, cancel := context.WithTimeout(context.Background(), config.HealthCheckTimeout)
	defer cancel()

	if err := p.prepareHTTPClient(ctx); err != nil {
		return -1
	}
	p.upstreamMu.Lock()
	client := p.httpClient
	p.upstreamMu.Unlock()
	if client == nil {
		return -1
	}
	return measureLatency(ctx, client, p.dohURL)
}

func measureLatency(ctx context.Context, client *http.Client, dohURL string) time.Duration {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		dohURL,
		bytes.NewReader(healthCheckQuery),
	)
	if err != nil {
		return -1
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("Cache-Control", "no-store")

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return -1
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return -1
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, config.MaxDNSMessageSize+1))
	return time.Since(start)
}
