package dns

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"

	"netsieve/pkg/config"
)

// ForwardToDoh forwards one DNS packet using the currently active proxy
// connection. The normal listener path uses the same forwarding logic.
func (p *Proxy) ForwardToDoh(dnsPacket []byte, clientAddr *net.UDPAddr) {
	p.lifecycleMu.Lock()
	if !p.isRunning.Load() || p.udpConn == nil || p.ctx == nil {
		p.lifecycleMu.Unlock()
		return
	}

	ctx := p.ctx
	conn := p.udpConn
	p.workerWG.Add(1)
	p.lifecycleMu.Unlock()

	defer p.workerWG.Done()
	p.forwardToDoH(ctx, conn, dnsPacket, clientAddr)
}

func (p *Proxy) forwardToDoH(
	ctx context.Context,
	conn *net.UDPConn,
	dnsPacket []byte,
	clientAddr *net.UDPAddr,
) {
	if len(dnsPacket) == 0 || clientAddr == nil {
		return
	}

	p.upstreamMu.Lock()
	client := p.httpClient
	p.upstreamMu.Unlock()
	if client == nil {
		if err := p.prepareHTTPClient(ctx); err != nil {
			return
		}
		p.upstreamMu.Lock()
		client = p.httpClient
		p.upstreamMu.Unlock()
	}
	if client == nil {
		return
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		p.dohURL,
		bytes.NewReader(dnsPacket),
	)
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxDNSMessageSize+1))
	if err != nil || len(body) < 12 || len(body) > config.MaxDNSMessageSize {
		return
	}

	select {
	case <-ctx.Done():
		return
	default:
		_, _ = conn.WriteToUDP(body, clientAddr)
	}
}
