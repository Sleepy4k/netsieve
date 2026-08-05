package dns

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"netsieve/internal/config"
)

func (p *Proxy) forward(run *proxyRun, packet []byte, client *clientConn, event QueryEvent) {
	body, rcode, err := p.forwardDNS(run.ctx, packet)
	if err != nil {
		p.completeWithFailure(event, packet, client, QueryError, err.Error())
		return
	}
	// Cache the untruncated answer: the full response is what a later TCP
	// client, or one advertising a larger EDNS0 buffer, should receive.
	if p.cache != nil {
		if question, questionErr := firstQuestion(packet); questionErr == nil {
			if key, ok := keyFor(packet, question); ok {
				p.cache.put(key, body, time.Now())
			}
		}
	}
	written, err := client.respond(packet, body)
	if err != nil {
		// The write already failed, so a SERVFAIL would fail the same way.
		event.ResponseSize = len(body)
		p.completeWithFailure(event, nil, nil, QueryError,
			fmt.Sprintf("write DNS response: %v", err))
		return
	}
	p.counts.succeeded.Add(1)
	event.Status = QuerySuccess
	event.Duration = time.Since(event.Time)
	event.ResponseSize = written
	event.RCode = &rcode
	p.emit(event)
}

// forwardDNS performs one upstream exchange. It deliberately returns the DNS
// payload rather than writing it, so validation is shared by proxy and health
// checks and outcomes remain easy to test.
func (p *Proxy) forwardDNS(ctx context.Context, packet []byte) ([]byte, int, error) {
	p.clientMu.Lock()
	client := p.client
	p.clientMu.Unlock()
	if client == nil {
		return nil, 0, fmt.Errorf("DoH upstream has not been prepared")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(packet))
	if err != nil {
		return nil, 0, fmt.Errorf("create DoH request: %w", err)
	}
	request.Header.Set("Content-Type", "application/dns-message")
	request.Header.Set("Accept", "application/dns-message")
	request.Header.Set("Cache-Control", "no-store")

	response, err := client.Do(request)
	if err != nil {
		return nil, 0, fmt.Errorf("send DoH request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, 0, fmt.Errorf("DoH endpoint returned HTTP %s", response.Status)
	}
	contentType := response.Header.Get("Content-Type")
	if contentType != "" {
		mediaType, _, parseErr := mime.ParseMediaType(contentType)
		if parseErr != nil || mediaType != "application/dns-message" {
			return nil, 0, fmt.Errorf("DoH endpoint returned unexpected content type %q", contentType)
		}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(config.MaxDNSMessageSize)+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read DoH response: %w", err)
	}
	if len(body) > config.MaxDNSMessageSize {
		return nil, 0, fmt.Errorf("DoH response exceeds %d bytes", config.MaxDNSMessageSize)
	}
	rcode, err := validateDNSResponse(packet, body)
	if err != nil {
		return nil, 0, err
	}
	return body, rcode, nil
}

// MeasureLatency performs a lightweight GET against the configured API health
// route. It never sends a DNS question (and in particular never queries ".").
// A successful probe accepts the service's JSON health response, including
// the `{dns:true, ...}` shape exposed by the default endpoint.
func (p *Proxy) MeasureLatency(ctx context.Context) (time.Duration, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, config.HealthCheckTimeout)
	defer cancel()
	if err := p.Prepare(ctx); err != nil {
		return 0, err
	}
	p.clientMu.Lock()
	client := p.latencyClient
	p.clientMu.Unlock()
	if client == nil {
		return 0, fmt.Errorf("latency client has not been prepared")
	}
	probeURL, err := p.latencyURL()
	if err != nil {
		return 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return 0, fmt.Errorf("create latency request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-store")
	started := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return 0, fmt.Errorf("send latency request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return 0, fmt.Errorf("latency endpoint returned HTTP %s", response.Status)
	}
	var health struct {
		DNS *bool `json:"dns"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64*1024))
	if err := decoder.Decode(&health); err != nil {
		return 0, fmt.Errorf("decode latency response: %w", err)
	}
	if health.DNS == nil {
		return 0, fmt.Errorf("latency endpoint response is missing dns status")
	}
	if !*health.DNS {
		return 0, fmt.Errorf("latency endpoint reports DNS unavailable")
	}
	return time.Since(started), nil
}
