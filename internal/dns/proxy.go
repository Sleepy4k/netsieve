package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"netsieve/internal/config"
	"netsieve/pkg/platform"
)

// Proxy receives local UDP DNS queries and forwards them to one pinned
// RFC 8484 endpoint. Construct a new Proxy to change endpoints.
type Proxy struct {
	endpoint      string
	listenAddr    string
	latencyDomain string
	latencyPath   string

	clientMu      sync.Mutex
	client        *http.Client
	latencyClient *http.Client

	lifecycleMu sync.Mutex
	run         *proxyRun
	cleanup     <-chan struct{}
	running     atomic.Bool

	events chan QueryEvent
	errors chan error
	nextID atomic.Uint64
	counts proxyCounters
}

type proxyCounters struct {
	received  atomic.Uint64
	succeeded atomic.Uint64
	failed    atomic.Uint64
	dropped   atomic.Uint64
}

type proxyRun struct {
	ctx          context.Context
	cancel       context.CancelFunc
	connection   *net.UDPConn
	slots        chan struct{}
	listenerDone chan struct{}
	workers      sync.WaitGroup
	workersMu    sync.Mutex
	accepting    bool
	stopOnce     sync.Once
	done         chan struct{}
}

// NewProxy returns a stopped proxy. An empty argument selects the related
// runtime default. latencyDomain must identify a real host, not the DNS root.
func NewProxy(endpoint, listenAddr, latencyDomain string) *Proxy {
	return NewProxyWithLatency(endpoint, listenAddr, latencyDomain, config.DefaultLatencyCheckPath)
}

// NewProxyWithLatency returns a stopped proxy with an explicit HTTP health
// target. The health target is intentionally separate from the RFC 8484 DoH
// endpoint so latency checks never generate DNS queries or root lookups.
func NewProxyWithLatency(endpoint, listenAddr, latencyDomain, latencyPath string) *Proxy {
	if endpoint == "" {
		endpoint = config.DefaultDoHURL
	}
	if listenAddr == "" {
		listenAddr = config.DefaultListenAddr
	}
	if latencyDomain == "" {
		latencyDomain = config.DefaultLatencyCheckDomain
	}
	if latencyPath == "" {
		latencyPath = config.DefaultLatencyCheckPath
	}
	return &Proxy{
		endpoint:      endpoint,
		listenAddr:    listenAddr,
		latencyDomain: latencyDomain,
		latencyPath:   latencyPath,
		events:        make(chan QueryEvent, config.MaxEventBuffer),
		errors:        make(chan error, 4),
	}
}

// transports is one generation of pinned upstream clients.
type transports struct {
	doh     *http.Client
	latency *http.Client
}

func (set transports) closeIdle() {
	if set.doh != nil {
		set.doh.CloseIdleConnections()
	}
	if set.latency != nil && set.latency != set.doh {
		set.latency.CloseIdleConnections()
	}
}

// buildTransports resolves and pins both upstream clients. They are built as a
// pair so a half-configured proxy is never installed: if the latency client
// cannot be prepared, the DoH client is discarded with it.
func (p *Proxy) buildTransports(ctx context.Context) (transports, error) {
	doh, err := newDoHClient(ctx, p.endpoint, config.DefaultTimeout)
	if err != nil {
		return transports{}, err
	}
	probeURL, err := p.latencyURL()
	if err != nil {
		doh.CloseIdleConnections()
		return transports{}, err
	}
	latency, err := newDoHClient(ctx, probeURL, config.HealthCheckTimeout)
	if err != nil {
		doh.CloseIdleConnections()
		return transports{}, fmt.Errorf("prepare latency endpoint: %w", err)
	}
	return transports{doh: doh, latency: latency}, nil
}

// Prepare resolves and pins the endpoint's current addresses. Call it before
// redirecting system DNS. It is safe and inexpensive to call repeatedly.
func (p *Proxy) Prepare(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := encodeDNSName(p.latencyDomain); err != nil {
		return fmt.Errorf("invalid latency-check domain %q: %w", p.latencyDomain, err)
	}
	p.clientMu.Lock()
	defer p.clientMu.Unlock()
	if p.client != nil {
		return nil
	}
	built, err := p.buildTransports(ctx)
	if err != nil {
		return err
	}
	p.client, p.latencyClient = built.doh, built.latency
	return nil
}

// RebindNetwork refreshes the pinned upstream transports after the host's
// active network adapter changes. The replacements are prepared before the old
// transports are discarded, so in-flight requests can complete safely.
func (p *Proxy) RebindNetwork(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	built, err := p.buildTransports(ctx)
	if err != nil {
		return fmt.Errorf("refresh upstream transports: %w", err)
	}

	p.clientMu.Lock()
	previous := transports{doh: p.client, latency: p.latencyClient}
	p.client, p.latencyClient = built.doh, built.latency
	p.clientMu.Unlock()

	previous.closeIdle()
	return nil
}

func (p *Proxy) latencyURL() (string, error) {
	parsed, err := url.Parse(p.endpoint)
	if err != nil || parsed.Scheme == "" {
		return "", fmt.Errorf("invalid DoH endpoint for latency probe: %w", err)
	}
	if _, err := url.ParseRequestURI(p.latencyPath); err != nil || !strings.HasPrefix(p.latencyPath, "/") {
		return "", fmt.Errorf("invalid latency probe path %q", p.latencyPath)
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(p.latencyDomain, port)
	} else {
		parsed.Host = p.latencyDomain
	}
	parsed.Path = p.latencyPath
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

// Start prepares the upstream, binds the UDP address, and starts listening.
// It is idempotent and safe to use after Stop.
func (p *Proxy) Start() error {
	prepareCtx, cancel := context.WithTimeout(context.Background(), config.DefaultTimeout)
	err := p.Prepare(prepareCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("prepare DoH upstream: %w", err)
	}

	for {
		p.lifecycleMu.Lock()
		if p.run != nil {
			p.lifecycleMu.Unlock()
			return nil
		}
		cleanup := p.cleanup
		if cleanup != nil {
			p.lifecycleMu.Unlock()
			<-cleanup
			continue
		}

		address, err := net.ResolveUDPAddr("udp", p.listenAddr)
		if err != nil {
			p.lifecycleMu.Unlock()
			return fmt.Errorf("resolve DNS listen address: %w", err)
		}
		connection, err := net.ListenUDP("udp", address)
		if err != nil {
			p.lifecycleMu.Unlock()
			if platform.IsPermissionError(err) {
				return fmt.Errorf("listen for DNS queries on %s: %w (binding a port below 1024 needs elevated privileges; %s)",
					p.listenAddr, err, platform.ElevationHint())
			}
			return fmt.Errorf("listen for DNS queries on %s: %w", p.listenAddr, err)
		}
		ctx, cancelRun := context.WithCancel(context.Background())
		run := &proxyRun{
			ctx:          ctx,
			cancel:       cancelRun,
			connection:   connection,
			slots:        make(chan struct{}, config.MaxConcurrentQueries),
			listenerDone: make(chan struct{}),
			done:         make(chan struct{}),
			accepting:    true,
		}
		p.run = run
		p.running.Store(true)
		p.lifecycleMu.Unlock()

		go p.listen(run)
		return nil
	}
}

// Stop cancels pending requests, closes the listener, and waits for all
// listener and worker goroutines. It is safe to call repeatedly.
func (p *Proxy) Stop() {
	p.lifecycleMu.Lock()
	run := p.run
	if run == nil {
		cleanup := p.cleanup
		p.lifecycleMu.Unlock()
		if cleanup != nil {
			<-cleanup
		}
		p.closeIdleClients()
		return
	}
	p.run = nil
	p.running.Store(false)
	p.cleanup = run.done
	p.lifecycleMu.Unlock()

	p.stopRun(run)
	<-run.done
}

func (p *Proxy) stopRun(run *proxyRun) {
	run.stopOnce.Do(func() {
		run.cancel()
		_ = run.connection.Close()
		go func() {
			<-run.listenerDone
			run.workers.Wait()
			p.closeIdleClients()
			close(run.done)

			p.lifecycleMu.Lock()
			if p.cleanup == run.done {
				p.cleanup = nil
			}
			p.lifecycleMu.Unlock()
		}()
	})
}

func (p *Proxy) closeIdleClients() {
	p.clientMu.Lock()
	current := transports{doh: p.client, latency: p.latencyClient}
	p.clientMu.Unlock()
	current.closeIdle()
}

func (p *Proxy) listen(run *proxyRun) {
	listenerErr := p.runListenLoop(run)
	run.workersMu.Lock()
	run.accepting = false
	run.workersMu.Unlock()
	close(run.listenerDone)

	// A fatal listener error transitions the proxy to stopped even without an
	// explicit Stop call. The same cleanup path also cancels its workers.
	p.lifecycleMu.Lock()
	ownsLifecycle := p.run == run
	if ownsLifecycle {
		p.run = nil
		p.running.Store(false)
		p.cleanup = run.done
	}
	p.lifecycleMu.Unlock()
	if ownsLifecycle {
		if listenerErr != nil {
			p.emitError(fmt.Errorf("DNS listener stopped unexpectedly: %w", listenerErr))
		}
		p.stopRun(run)
	}
}

// maxConsecutiveReadErrors bounds retries of per-datagram read failures so a
// permanently broken socket cannot spin the listener in a hot loop.
const maxConsecutiveReadErrors = 32

func (p *Proxy) runListenLoop(run *proxyRun) error {
	buffer := make([]byte, config.MaxDNSMessageSize)
	consecutiveErrors := 0
	for {
		n, clientAddress, err := run.connection.ReadFromUDP(buffer)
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
		p.accept(run, packet, clientAddress)
	}
}

// isRecoverableReadError reports failures that affect a single datagram rather
// than the socket itself. net.Error.Temporary is deprecated and reports false
// for the *net.OpError values returned here, so relying on it turned one bad
// read into a listener shutdown and left the host without DNS.
func isRecoverableReadError(err error) bool {
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded),
		errors.Is(err, syscall.EINTR),
		errors.Is(err, syscall.EAGAIN),
		errors.Is(err, syscall.ECONNREFUSED),
		errors.Is(err, syscall.EMSGSIZE),
		errors.Is(err, syscall.ENOBUFS):
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (p *Proxy) accept(run *proxyRun, packet []byte, clientAddress *net.UDPAddr) {
	now := time.Now()
	id := p.nextID.Add(1)
	question, parseErr := firstQuestion(packet)
	domain, queryType := "<invalid>", "UNKNOWN"
	if parseErr == nil {
		domain = question.name
		queryType = qtypeName(question.type_)
	}
	event := QueryEvent{
		ID:          id,
		Time:        now,
		Domain:      domain,
		Type:        queryType,
		Client:      clientAddress.String(),
		Status:      QueryPending,
		RequestSize: len(packet),
	}
	p.counts.received.Add(1)
	p.emit(event)

	if parseErr != nil {
		p.completeWithFailure(run, event, packet, clientAddress, QueryError, parseErr.Error())
		return
	}

	select {
	case run.slots <- struct{}{}:
		run.workersMu.Lock()
		if !run.accepting {
			run.workersMu.Unlock()
			<-run.slots
			p.completeWithFailure(run, event, packet, clientAddress, QueryError, "proxy listener is stopping")
			return
		}
		run.workers.Add(1)
		run.workersMu.Unlock()
		go func() {
			defer run.workers.Done()
			defer func() { <-run.slots }()
			p.forward(run, packet, clientAddress, event)
		}()
	default:
		p.completeWithFailure(run, event, packet, clientAddress, QueryDropped,
			"proxy is at its concurrent query limit")
	}
}

// completeWithFailure finalizes a failed query in one place: it counts the
// outcome, answers the client with SERVFAIL so the resolver fails fast instead
// of waiting for a timeout, and emits the completion event. Routing every
// failure through here keeps the counters, the client response, and the log
// entry from drifting apart.
//
// Pass a nil packet when no response should be written, for example after the
// write itself has already failed.
func (p *Proxy) completeWithFailure(
	run *proxyRun,
	event QueryEvent,
	packet []byte,
	clientAddress *net.UDPAddr,
	status QueryStatus,
	cause string,
) {
	if status == QueryDropped {
		p.counts.dropped.Add(1)
	} else {
		status = QueryError
		p.counts.failed.Add(1)
	}
	event.Status = status
	event.Duration = time.Since(event.Time)
	event.Error = cause
	if packet != nil && clientAddress != nil {
		responseSize, writeErr := p.writeServerFailure(run, packet, clientAddress)
		event.ResponseSize = responseSize
		if writeErr != nil {
			event.Error += "; write DNS error response: " + writeErr.Error()
		}
	}
	p.emit(event)
}

func (p *Proxy) emit(event QueryEvent) {
	select {
	case p.events <- event:
	default:
	}
}

func (p *Proxy) emitError(err error) {
	select {
	case p.errors <- err:
	default:
	}
}

func (p *Proxy) writeServerFailure(run *proxyRun, packet []byte, clientAddress *net.UDPAddr) (int, error) {
	response := buildServerFailure(packet)
	if len(response) == 0 {
		return 0, nil
	}
	_, err := run.connection.WriteToUDP(response, clientAddress)
	if err != nil {
		return 0, err
	}
	return len(response), nil
}

// Events returns a stable, process-lifetime stream. Delivery never blocks DNS
// forwarding; consumers should drain it continuously while displaying logs.
func (p *Proxy) Events() <-chan QueryEvent { return p.events }

// Errors returns a stable stream of fatal listener errors. When a value is
// received IsRunning has already transitioned to false. Delivery is buffered
// and nonblocking so error reporting can never stall cleanup.
func (p *Proxy) Errors() <-chan error { return p.errors }

// Stats returns a consistent snapshot of atomic counters.
func (p *Proxy) Stats() Stats {
	return Stats{
		Received:  p.counts.received.Load(),
		Succeeded: p.counts.succeeded.Load(),
		Failed:    p.counts.failed.Load(),
		Dropped:   p.counts.dropped.Load(),
	}
}

// IsRunning reports whether the current listener is active.
func (p *Proxy) IsRunning() bool { return p.running.Load() }

// Addr returns the currently bound UDP address, or nil while stopped.
func (p *Proxy) Addr() *net.UDPAddr {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	if p.run == nil {
		return nil
	}
	address, _ := p.run.connection.LocalAddr().(*net.UDPAddr)
	return copyUDPAddr(address)
}
