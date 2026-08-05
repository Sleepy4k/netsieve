package dns

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"netsieve/internal/config"
	"netsieve/pkg/platform"
)

// tcpIdleTimeout bounds how long an idle DNS-over-TCP connection is held open.
// RFC 7766 asks resolvers to reuse connections, so this is generous enough for
// a client to send follow-up queries without pinning a goroutine indefinitely.
const tcpIdleTimeout = 10 * time.Second

// clientConn is the return path for one query. UDP and TCP frame responses
// differently and only UDP has a size limit, so the listener that accepted the
// query supplies the writer rather than the query path guessing.
type clientConn struct {
	address string
	overUDP bool
	write   func([]byte) error
}

// respond writes a response, applying UDP truncation when the transport needs
// it. Over TCP the response is length-prefixed and never truncated.
func (client *clientConn) respond(request, response []byte) (int, error) {
	if client == nil || len(response) == 0 {
		return 0, nil
	}
	if client.overUDP {
		response = truncateForUDP(request, response)
	}
	if err := client.write(response); err != nil {
		return 0, err
	}
	return len(response), nil
}

func udpClient(connection *net.UDPConn, address *net.UDPAddr) *clientConn {
	return &clientConn{
		address: address.String(),
		overUDP: true,
		write: func(payload []byte) error {
			_, err := connection.WriteToUDP(payload, address)
			return err
		},
	}
}

func tcpClient(connection net.Conn) *clientConn {
	return &clientConn{
		address: connection.RemoteAddr().String(),
		write: func(payload []byte) error {
			if len(payload) > 0xffff {
				return errors.New("DNS response exceeds the TCP length prefix")
			}
			framed := make([]byte, 2, 2+len(payload))
			binary.BigEndian.PutUint16(framed, uint16(len(payload)))
			framed = append(framed, payload...)
			_, err := connection.Write(framed)
			return err
		},
	}
}

// parseListenAddresses expands a comma-separated listen specification. Blank
// entries and duplicates are dropped so a stray comma cannot fail startup.
func parseListenAddresses(spec string) ([]string, error) {
	seen := make(map[string]struct{})
	addresses := make([]string, 0, 2)
	for _, field := range strings.Split(spec, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(field); err != nil {
			return nil, fmt.Errorf("invalid listen address %q: %w", field, err)
		}
		if _, exists := seen[field]; exists {
			continue
		}
		seen[field] = struct{}{}
		addresses = append(addresses, field)
	}
	if len(addresses) == 0 {
		return nil, errors.New("no DNS listen address was configured")
	}
	return addresses, nil
}

// boundListeners is the set of sockets one proxy run owns.
type boundListeners struct {
	udp []*net.UDPConn
	tcp []*net.TCPListener
	// skipped records addresses that could not be bound but were not fatal,
	// typically an IPv6 loopback on a host with IPv6 disabled.
	skipped []error
}

func (listeners *boundListeners) closeAll() {
	for _, connection := range listeners.udp {
		_ = connection.Close()
	}
	for _, listener := range listeners.tcp {
		_ = listener.Close()
	}
}

// bind opens UDP and TCP sockets for every address.
//
// A per-address failure is tolerated as long as one UDP listener came up: a
// host with IPv6 disabled must still get a working proxy rather than an error.
// Losing every address is fatal, and a permission failure is reported with the
// elevation hint because binding port 53 needs privileges.
func bind(addresses []string) (*boundListeners, error) {
	listeners := &boundListeners{}
	var failures []error
	for _, address := range addresses {
		udpAddr, err := net.ResolveUDPAddr("udp", address)
		if err != nil {
			failures = append(failures, fmt.Errorf("resolve %s: %w", address, err))
			continue
		}
		connection, err := net.ListenUDP("udp", udpAddr)
		if err != nil {
			failures = append(failures, bindError(address, err))
			continue
		}
		listeners.udp = append(listeners.udp, connection)

		// TCP is required by RFC 7766 and is the fallback a client uses after a
		// truncated UDP answer. Losing it degrades large responses but does not
		// stop the proxy, so it is recorded rather than treated as fatal.
		//
		// The TCP address comes from the bound UDP socket rather than from the
		// requested one: with port 0 the two would otherwise land on different
		// ephemeral ports and a client could not retry on the port it just used.
		bound, ok := connection.LocalAddr().(*net.UDPAddr)
		if !ok {
			listeners.skipped = append(listeners.skipped, fmt.Errorf("resolve %s over TCP: unexpected UDP address type", address))
			continue
		}
		tcpAddr := &net.TCPAddr{IP: bound.IP, Port: bound.Port, Zone: bound.Zone}
		tcpListener, err := net.ListenTCP("tcp", tcpAddr)
		if err != nil {
			listeners.skipped = append(listeners.skipped, bindError(address+" (TCP)", err))
			continue
		}
		listeners.tcp = append(listeners.tcp, tcpListener)
	}

	if len(listeners.udp) == 0 {
		listeners.closeAll()
		return nil, errors.Join(failures...)
	}
	listeners.skipped = append(listeners.skipped, failures...)
	return listeners, nil
}

func bindError(address string, err error) error {
	if platform.IsPermissionError(err) {
		return fmt.Errorf("listen on %s: %w (binding a port below 1024 needs elevated privileges; %s)",
			address, err, platform.ElevationHint())
	}
	return fmt.Errorf("listen on %s: %w", address, err)
}

// serveUDP reads datagrams until the socket closes.
func (p *Proxy) serveUDP(run *proxyRun, connection *net.UDPConn) error {
	buffer := make([]byte, config.MaxDNSMessageSize)
	consecutiveErrors := 0
	for {
		n, clientAddress, err := connection.ReadFromUDP(buffer)
		if err != nil {
			if run.ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			if !isRecoverableReadError(err) {
				return err
			}
			consecutiveErrors++
			if consecutiveErrors >= maxConsecutiveReadErrors {
				return fmt.Errorf("%d consecutive DNS read failures: %w", consecutiveErrors, err)
			}
			continue
		}
		consecutiveErrors = 0
		if n == 0 || clientAddress == nil {
			continue
		}
		packet := append([]byte(nil), buffer[:n]...)
		p.accept(run, packet, udpClient(connection, clientAddress))
	}
}

// serveTCP accepts connections until the listener closes. TCP exists so a
// client that received a truncated UDP answer has somewhere to retry; without
// it those lookups fail outright.
func (p *Proxy) serveTCP(run *proxyRun, listener *net.TCPListener) error {
	for {
		connection, err := listener.Accept()
		if err != nil {
			if run.ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			if isRecoverableReadError(err) {
				continue
			}
			return err
		}
		if !run.trackWorker() {
			_ = connection.Close()
			continue
		}
		go func() {
			defer run.workers.Done()
			defer connection.Close()
			p.serveTCPConn(run, connection)
		}()
	}
}

func (p *Proxy) serveTCPConn(run *proxyRun, connection net.Conn) {
	client := tcpClient(connection)
	header := make([]byte, 2)
	for {
		if err := connection.SetReadDeadline(time.Now().Add(tcpIdleTimeout)); err != nil {
			return
		}
		if _, err := io.ReadFull(connection, header); err != nil {
			return
		}
		length := int(binary.BigEndian.Uint16(header))
		if length == 0 || length > config.MaxDNSMessageSize {
			return
		}
		packet := make([]byte, length)
		if _, err := io.ReadFull(connection, packet); err != nil {
			return
		}
		if run.ctx.Err() != nil {
			return
		}
		p.accept(run, packet, client)
	}
}
