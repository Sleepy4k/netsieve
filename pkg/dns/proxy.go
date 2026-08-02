package dns

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"

	"netsieve/pkg/config"
)

// Proxy receives local UDP DNS queries and forwards them to a DNS-over-HTTPS
// endpoint.
type Proxy struct {
	dohURL     string
	udpAddr    string
	httpClient *http.Client
	slots      chan struct{}

	lifecycleMu sync.Mutex
	upstreamMu  sync.Mutex
	udpConn     *net.UDPConn
	ctx         context.Context
	cancel      context.CancelFunc
	listenerWG  sync.WaitGroup
	workerWG    sync.WaitGroup
	listening   atomic.Bool

	// QueryCount is kept exported for callers that want to display basic
	// statistics. Access it with atomic.LoadUint64/atomic.AddUint64.
	QueryCount uint64
	isRunning  atomic.Bool
}

// NewProxy creates a proxy using the default local DNS listening address.
func NewProxy(dohURL string) *Proxy {
	return newProxy(dohURL, config.DefaultUDPAddr, nil)
}

func newProxy(dohURL, udpAddr string, client *http.Client) *Proxy {
	if dohURL == "" {
		dohURL = config.DefaultDoHURL
	}
	if udpAddr == "" {
		udpAddr = config.DefaultUDPAddr
	}
	return &Proxy{
		dohURL:     dohURL,
		udpAddr:    udpAddr,
		httpClient: client,
		slots:      make(chan struct{}, config.MaxConcurrentQueries),
	}
}

// Start binds the local UDP listener and begins accepting DNS queries.
// Calling Start on an already running proxy is a no-op. Call Prepare before
// redirecting system DNS so the upstream endpoint is pinned first.
func (p *Proxy) Start() error {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()

	if p.isRunning.Load() {
		return nil
	}

	addr, err := net.ResolveUDPAddr("udp4", p.udpAddr)
	if err != nil {
		return err
	}

	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	p.udpConn = conn
	p.ctx = ctx
	p.cancel = cancel
	p.isRunning.Store(true)

	p.startListenerLocked(ctx, conn)
	return nil
}

func (p *Proxy) startListenerLocked(ctx context.Context, conn *net.UDPConn) {
	p.listening.Store(true)
	p.listenerWG.Add(1)
	go func() {
		defer p.listenerWG.Done()
		defer p.listening.Store(false)
		p.runListenLoop(ctx, conn)
	}()
}

// Prepare resolves the DoH endpoint and creates the pinned HTTP transport.
// It is safe to call repeatedly and while the proxy is stopped.
func (p *Proxy) Prepare(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	return p.prepareHTTPClient(ctx)
}

// ListenLoop starts the listener associated with an active proxy when one is
// not already running. Start launches it automatically.
func (p *Proxy) ListenLoop() {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()

	if p.listening.Load() || !p.isRunning.Load() {
		return
	}
	ctx, conn := p.ctx, p.udpConn
	if ctx != nil && conn != nil {
		p.startListenerLocked(ctx, conn)
	}
}

// Stop cancels pending upstream requests, closes the UDP listener, and waits
// for all proxy goroutines to exit. It is safe to call more than once.
func (p *Proxy) Stop() {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()

	if !p.isRunning.Swap(false) {
		return
	}

	if p.cancel != nil {
		p.cancel()
	}
	if p.udpConn != nil {
		_ = p.udpConn.Close()
	}

	p.cancel = nil
	p.ctx = nil
	p.udpConn = nil

	// The listener is the only routine that starts workers. Waiting for it
	// first makes it safe to wait on the worker group afterward.
	p.listenerWG.Wait()
	p.workerWG.Wait()

	p.upstreamMu.Lock()
	client := p.httpClient
	p.upstreamMu.Unlock()
	if client != nil {
		client.CloseIdleConnections()
	}
}

// IsRunning reports whether the UDP listener is active.
func (p *Proxy) IsRunning() bool {
	return p.isRunning.Load()
}

// QueriesSent returns the number of local DNS packets accepted by the proxy.
func (p *Proxy) QueriesSent() uint64 {
	return atomic.LoadUint64(&p.QueryCount)
}

// Addr returns the bound UDP address while the proxy is running.
func (p *Proxy) Addr() *net.UDPAddr {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()

	if p.udpConn == nil {
		return nil
	}
	addr, _ := p.udpConn.LocalAddr().(*net.UDPAddr)
	return addr
}
