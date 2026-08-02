package dns

import (
	"context"
	"errors"
	"net"
	"sync/atomic"

	"netsieve/pkg/config"
)

func (p *Proxy) runListenLoop(ctx context.Context, conn *net.UDPConn) {
	buf := make([]byte, config.MaxDNSMessageSize)
	for {
		n, clientAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return
			}
			if netErr, ok := err.(net.Error); ok && netErr.Temporary() {
				continue
			}
			return
		}
		if n == 0 {
			continue
		}

		packet := append([]byte(nil), buf[:n]...)
		atomic.AddUint64(&p.QueryCount, 1)

		select {
		case p.slots <- struct{}{}:
			p.workerWG.Add(1)
			go func() {
				defer p.workerWG.Done()
				defer func() { <-p.slots }()
				p.forwardToDoH(ctx, conn, packet, clientAddr)
			}()
		default:
			// Bound the number of in-flight HTTPS requests. UDP clients will
			// naturally retry if the local proxy is temporarily saturated.
		}
	}
}
