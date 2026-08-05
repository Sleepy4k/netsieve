package dns

import (
	"context"
	"encoding/binary"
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

	"netsieve/internal/blocklist"
	"netsieve/internal/config"
)

// Proxy receives local UDP DNS queries and forwards them to one pinned
// RFC 8484 endpoint. Construct a new Proxy to change endpoints.
type Proxy struct {
	endpoint      string
	listenAddr    string
	latencyDomain string
	latencyPath   string
	bootstrap     *net.Resolver
	filter        Filter
	cache         *cache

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
	blocked   atomic.Uint64
	failed    atomic.Uint64
	dropped   atomic.Uint64
}

type proxyRun struct {
	ctx          context.Context
	cancel       context.CancelFunc
	listeners    *boundListeners
	slots        chan struct{}
	listenerDone chan struct{}
	workers      sync.WaitGroup
	workersMu    sync.Mutex
	accepting    bool
	stopOnce     sync.Once
	done         chan struct{}
}

// trackWorker registers a goroutine that must finish before the run is
// considered stopped. It reports false once the run has stopped accepting, so a
// caller knows to abandon the work rather than start it.
func (run *proxyRun) trackWorker() bool {
	run.workersMu.Lock()
	defer run.workersMu.Unlock()
	if !run.accepting {
		return false
	}
	run.workers.Add(1)
	return true
}

// Filter decides whether a query is answered locally instead of forwarded. It
// is satisfied by *blocklist.Engine; the interface keeps internal/dns free of a
// dependency on the rule syntaxes.
type Filter interface {
	Match(domain string) blocklist.Decision
	Mode() blocklist.Mode
	Enabled() bool
}

// Options configures a Proxy. Empty fields select the matching runtime default.
type Options struct {
	// Endpoint is the RFC 8484 DNS-over-HTTPS endpoint.
	Endpoint string
	// ListenAddr is a comma-separated list of local listen addresses.
	ListenAddr string
	// LatencyDomain and LatencyPath address the HTTP health probe. They are
	// deliberately separate from Endpoint so latency checks never generate DNS
	// questions, and in particular never query the DNS root.
	LatencyDomain string
	LatencyPath   string
	// BootstrapServers resolve Endpoint when the system resolver cannot.
	BootstrapServers []string
	// Filter, when set, is consulted before a query is forwarded.
	Filter Filter
	// CacheEntries bounds the response cache; zero selects the default and a
	// negative value disables caching.
	CacheEntries int
}

func (options Options) withDefaults() Options {
	if options.Endpoint == "" {
		options.Endpoint = config.DefaultDoHURL
	}
	if options.ListenAddr == "" {
		options.ListenAddr = config.DefaultListenAddr
	}
	if options.LatencyDomain == "" {
		options.LatencyDomain = config.DefaultLatencyCheckDomain
	}
	if options.LatencyPath == "" {
		options.LatencyPath = config.DefaultLatencyCheckPath
	}
	if len(options.BootstrapServers) == 0 {
		options.BootstrapServers = config.DefaultBootstrapServers()
	}
	if options.CacheEntries == 0 {
		options.CacheEntries = config.DefaultCacheEntries
	}
	return options
}

// NewProxy returns a stopped proxy. Construct a new Proxy to change endpoints.
func NewProxy(options Options) *Proxy {
	options = options.withDefaults()
	proxy := &Proxy{
		endpoint:      options.Endpoint,
		listenAddr:    options.ListenAddr,
		latencyDomain: options.LatencyDomain,
		latencyPath:   options.LatencyPath,
		bootstrap:     NewBootstrapResolver(options.BootstrapServers),
		filter:        options.Filter,
		events:        make(chan QueryEvent, config.MaxEventBuffer),
		errors:        make(chan error, 4),
	}
	if options.CacheEntries > 0 {
		proxy.cache = newCache(options.CacheEntries)
	}
	return proxy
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
	doh, err := newDoHClient(ctx, p.endpoint, config.DefaultTimeout, p.bootstrap)
	if err != nil {
		return transports{}, err
	}
	probeURL, err := p.latencyURL()
	if err != nil {
		doh.CloseIdleConnections()
		return transports{}, err
	}
	latency, err := newDoHClient(ctx, probeURL, config.HealthCheckTimeout, p.bootstrap)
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

		addresses, err := parseListenAddresses(p.listenAddr)
		if err != nil {
			p.lifecycleMu.Unlock()
			return err
		}
		listeners, err := bind(addresses)
		if err != nil {
			p.lifecycleMu.Unlock()
			return fmt.Errorf("listen for DNS queries: %w", err)
		}
		ctx, cancelRun := context.WithCancel(context.Background())
		run := &proxyRun{
			ctx:          ctx,
			cancel:       cancelRun,
			listeners:    listeners,
			slots:        make(chan struct{}, config.MaxConcurrentQueries),
			listenerDone: make(chan struct{}),
			done:         make(chan struct{}),
			accepting:    true,
		}
		p.run = run
		p.running.Store(true)
		p.lifecycleMu.Unlock()

		// A partially bound run still serves DNS. Report what was skipped so the
		// user learns that, say, IPv6 clients are not being intercepted.
		for _, skipped := range listeners.skipped {
			p.emitError(fmt.Errorf("DNS listener not started: %w", skipped))
		}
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
		run.listeners.closeAll()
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

// listen runs every socket's accept loop and returns once they have all
// stopped. The first unexpected failure is reported; the rest follow from
// closing the run.
func (p *Proxy) listen(run *proxyRun) {
	var listenerErr error
	var listenerMu sync.Mutex
	var loops sync.WaitGroup

	record := func(err error) {
		if err == nil {
			return
		}
		listenerMu.Lock()
		if listenerErr == nil {
			listenerErr = err
		}
		listenerMu.Unlock()
		// A run is all-or-nothing: losing one socket tears down the rest so the
		// controller sees a single clean failure rather than a half-listening
		// proxy. Closing is what unblocks the sibling accept loops; canceling
		// the context alone does not interrupt a blocked Accept or ReadFromUDP.
		run.cancel()
		run.listeners.closeAll()
	}
	for _, connection := range run.listeners.udp {
		loops.Add(1)
		go func(connection *net.UDPConn) {
			defer loops.Done()
			record(p.serveUDP(run, connection))
		}(connection)
	}
	for _, listener := range run.listeners.tcp {
		loops.Add(1)
		go func(listener *net.TCPListener) {
			defer loops.Done()
			record(p.serveTCP(run, listener))
		}(listener)
	}
	loops.Wait()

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

func (p *Proxy) accept(run *proxyRun, packet []byte, client *clientConn) {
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
		Client:      client.address,
		Status:      QueryPending,
		RequestSize: len(packet),
	}
	p.counts.received.Add(1)
	p.emit(event)

	if parseErr != nil {
		p.completeWithFailure(event, packet, client, QueryError, parseErr.Error())
		return
	}

	// Filtering and cache hits are answered on the listener goroutine: both are
	// pure in-memory work, so dispatching a worker would cost more than the
	// answer itself, and neither consumes a concurrency slot.
	if p.filter != nil {
		if decision := p.filter.Match(question.name); decision.Blocked {
			p.completeAsBlocked(event, packet, client, question, decision)
			return
		}
	}
	if key, ok := keyFor(packet, question); ok && p.cache != nil {
		if response, hit := p.cache.get(key, packet, now); hit {
			p.completeFromCache(event, packet, response, client)
			return
		}
	}

	select {
	case run.slots <- struct{}{}:
		if !run.trackWorker() {
			<-run.slots
			p.completeWithFailure(event, packet, client, QueryError, "proxy listener is stopping")
			return
		}
		go func() {
			defer run.workers.Done()
			defer func() { <-run.slots }()
			p.forward(run, packet, client, event)
		}()
	default:
		p.completeWithFailure(event, packet, client, QueryDropped,
			"proxy is at its concurrent query limit")
	}
}

// completeAsBlocked answers a filtered query from local rules. The question is
// never sent upstream, so a blocked name costs no network round trip and leaks
// nothing about what the client asked for.
func (p *Proxy) completeAsBlocked(
	event QueryEvent,
	packet []byte,
	client *clientConn,
	question dnsQuestion,
	decision blocklist.Decision,
) {
	response := buildBlockedResponse(packet, p.filter.Mode(), question.type_)
	p.counts.blocked.Add(1)
	event.Status = QueryBlocked
	event.Duration = time.Since(event.Time)
	event.Rule = decision.Rule
	event.RuleSource = decision.Source

	written, err := client.respond(packet, response)
	event.ResponseSize = written
	if err != nil {
		event.Error = fmt.Sprintf("write blocked DNS response: %v", err)
	}
	p.emit(event)
}

// completeFromCache serves a still-valid response without contacting the
// upstream.
func (p *Proxy) completeFromCache(
	event QueryEvent,
	packet, response []byte,
	client *clientConn,
) {
	rcode := int(binary.BigEndian.Uint16(response[2:4]) & 0x000f)
	written, err := client.respond(packet, response)
	if err != nil {
		event.ResponseSize = len(response)
		p.completeWithFailure(event, nil, nil, QueryError,
			fmt.Sprintf("write cached DNS response: %v", err))
		return
	}
	p.counts.succeeded.Add(1)
	event.Status = QuerySuccess
	event.Duration = time.Since(event.Time)
	event.ResponseSize = written
	event.RCode = &rcode
	event.Cached = true
	p.emit(event)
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
	event QueryEvent,
	packet []byte,
	client *clientConn,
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
	if packet != nil && client != nil {
		responseSize, writeErr := client.respond(packet, buildServerFailure(packet))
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
		Blocked:   p.counts.blocked.Load(),
		Failed:    p.counts.failed.Load(),
		Dropped:   p.counts.dropped.Load(),
		Cache:     p.cache.stats(),
	}
}

// IsRunning reports whether the current listener is active.
func (p *Proxy) IsRunning() bool { return p.running.Load() }

// Addr returns the currently bound UDP address, or nil while stopped.
func (p *Proxy) Addr() *net.UDPAddr {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	if p.run == nil || len(p.run.listeners.udp) == 0 {
		return nil
	}
	address, _ := p.run.listeners.udp[0].LocalAddr().(*net.UDPAddr)
	return copyUDPAddr(address)
}
