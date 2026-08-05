// Package proxy coordinates the DNS proxy, operating-system DNS routing, and
// persisted user settings. It deliberately contains no terminal UI code.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"netsieve/internal/blocklist"
	"netsieve/internal/config"
	"netsieve/internal/dns"
	"netsieve/internal/storage"
	"netsieve/pkg/platform"
)

// Snapshot is an immutable view of the controller state for presentation.
type Snapshot struct {
	Connected  bool
	Running    bool
	Endpoint   string
	ListenAddr string
	Adapter    string
	Latency    time.Duration
	LatencyErr error
	QueryTotal uint64
	Stats      dns.Stats
	Settings   storage.Settings
	DNSState   State
}

// SettingsStore is the persistence surface used by Controller.
type SettingsStore interface {
	Save(storage.Settings) error
}

type proxy interface {
	Prepare(context.Context) error
	Start() error
	Stop()
	IsRunning() bool
	Stats() dns.Stats
	Events() <-chan dns.QueryEvent
	Errors() <-chan error
	MeasureLatency(context.Context) (time.Duration, error)
}

type networkRebinder interface {
	RebindNetwork(context.Context) error
}

type dnsManager interface {
	Redirect(context.Context) error
	Restore(context.Context) error
	State() State
}

type proxyFactory func(dns.Options) proxy

// Config contains the runtime dependencies and initial settings.
type Config struct {
	Settings   storage.Settings
	Store      SettingsStore
	ListenAddr string
	Adapter    string
	// BootstrapServers resolve the DoH endpoint and remote blocklist sources
	// when the system resolver cannot. Empty selects the built-in defaults.
	BootstrapServers []string
}

// Controller serializes lifecycle changes and exposes a stable event stream
// even when settings cause the underlying proxy to be replaced.
type Controller struct {
	opMu sync.Mutex
	mu   sync.RWMutex

	settings   storage.Settings
	store      SettingsStore
	listenAddr string
	adapter    string
	proxy      proxy
	manager    dnsManager
	newProxy   proxyFactory
	newManager func(string) dnsManager
	filter     *blocklist.Engine

	bootstrapServers []string

	blocklistCancel context.CancelFunc
	blocklistWG     sync.WaitGroup
	blocklistWake   chan struct{}

	connected  bool
	shutdown   bool
	latency    time.Duration
	latencyErr error
	statsBase  dns.Stats

	events        chan dns.QueryEvent
	errors        chan error
	relay         *eventRelay
	adapterCancel context.CancelFunc
	adapterWG     sync.WaitGroup
}

// eventRelay forwards one proxy's event and error streams onto the controller's
// stable streams. Each relay owns its own context and completion channel, so a
// replacement can be started while the previous one is still draining. Sharing a
// single WaitGroup across successive relays would risk adding to it while a
// concurrent Shutdown was waiting on it.
type eventRelay struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// stop cancels the relay and waits for both goroutines to finish. It must only
// be called with opMu released: the error goroutine takes opMu to recover from a
// fatal listener failure, so waiting for it while holding opMu would deadlock.
func (relay *eventRelay) stop() {
	if relay == nil {
		return
	}
	relay.cancel()
	<-relay.done
}

// New constructs a production controller without changing system DNS.
func New(runtime Config) (*Controller, error) {
	if err := runtime.Settings.Validate(); err != nil {
		return nil, fmt.Errorf("invalid settings: %w", err)
	}
	listenAddr := strings.TrimSpace(runtime.ListenAddr)
	if listenAddr == "" {
		listenAddr = config.DefaultListenAddr
	}
	adapter := strings.TrimSpace(runtime.Adapter)
	if adapter == "" {
		adapter = platform.PrimaryAdapter()
	}

	bootstrap := runtime.BootstrapServers
	if len(bootstrap) == 0 {
		bootstrap = config.DefaultBootstrapServers()
	}
	newProxy := func(options dns.Options) proxy {
		options.BootstrapServers = bootstrap
		return dns.NewProxy(options)
	}
	controller := newController(runtime.Settings, runtime.Store, listenAddr, adapter,
		newProxy, NewManager(adapter))
	controller.bootstrapServers = bootstrap
	controller.startAdapterWatcher()
	controller.startBlocklistRefresher()
	return controller, nil
}

func newController(
	initial storage.Settings,
	store SettingsStore,
	listenAddr, adapter string,
	newProxy proxyFactory,
	manager dnsManager,
) *Controller {
	controller := &Controller{
		settings:   initial,
		store:      store,
		listenAddr: listenAddr,
		adapter:    adapter,
		manager:    manager,
		newProxy:   newProxy,
		newManager: func(adapter string) dnsManager { return NewManager(adapter) },
		filter:     blocklist.New(),
		events:     make(chan dns.QueryEvent, config.MaxEventBuffer),
		errors:     make(chan error, 8),
	}
	canonical := initial.Normalized()
	controller.settings = canonical
	controller.filter.SetEnabled(canonical.Blocking.Enabled)
	controller.filter.SetMode(canonical.Blocking.Mode)
	controller.proxy = newProxy(controller.proxyOptions(canonical))
	controller.relay = controller.startRelay(controller.proxy, 0)
	return controller
}

// proxyOptions builds the proxy configuration for one settings generation. The
// filter is shared across proxy replacements so a rule set survives an endpoint
// change without being reloaded.
func (controller *Controller) proxyOptions(settings storage.Settings) dns.Options {
	return dns.Options{
		Endpoint:      settings.DoHURL,
		ListenAddr:    controller.listenAddr,
		LatencyDomain: settings.LatencyCheckDomain,
		LatencyPath:   settings.LatencyCheckPath,
		Filter:        controller.filter,
	}
}

// Events returns the controller's stable query event stream.
func (controller *Controller) Events() <-chan dns.QueryEvent {
	return controller.events
}

// Errors returns a stable stream of asynchronous proxy lifecycle failures.
func (controller *Controller) Errors() <-chan error {
	return controller.errors
}

// Snapshot returns a race-free copy of current application state.
func (controller *Controller) Snapshot() Snapshot {
	controller.mu.RLock()
	defer controller.mu.RUnlock()

	stats := controller.statsBase
	if controller.proxy != nil {
		stats = addStats(stats, controller.proxy.Stats())
	}
	state := StateOriginal
	if controller.manager != nil {
		state = controller.manager.State()
	}
	listenerRunning := controller.proxy != nil && controller.proxy.IsRunning()
	return Snapshot{
		Connected:  controller.connected && listenerRunning,
		Running:    listenerRunning,
		Endpoint:   controller.settings.DoHURL,
		ListenAddr: controller.listenAddr,
		Adapter:    controller.adapter,
		Latency:    controller.latency,
		LatencyErr: controller.latencyErr,
		QueryTotal: stats.Received,
		Stats:      stats,
		Settings:   controller.settings,
		DNSState:   state,
	}
}

// Connect starts the local listener before redirecting operating-system DNS.
func (controller *Controller) Connect(ctx context.Context) error {
	controller.opMu.Lock()
	defer controller.opMu.Unlock()

	controller.mu.RLock()
	if controller.shutdown {
		controller.mu.RUnlock()
		return errors.New("controller is shut down")
	}
	current := controller.proxy
	if controller.connected && current.IsRunning() {
		controller.mu.RUnlock()
		return nil
	}
	controller.mu.RUnlock()

	if err := current.Prepare(ctx); err != nil {
		return fmt.Errorf("prepare DoH endpoint: %w", err)
	}
	if err := current.Start(); err != nil {
		return fmt.Errorf("start local DNS proxy at %s: %w", controller.listenAddr, err)
	}
	if err := controller.manager.Redirect(ctx); err != nil {
		// An uncertain redirect may already point the OS at loopback. In that
		// state the listener is the user's only working DNS path.
		if controller.manager.State() == StateOriginal {
			current.Stop()
		}
		controller.mu.Lock()
		controller.connected = controller.manager.State() != StateOriginal
		controller.mu.Unlock()
		return fmt.Errorf("redirect system DNS (proxy kept active when state is uncertain): %w", err)
	}

	controller.mu.Lock()
	controller.connected = true
	controller.mu.Unlock()
	return nil
}

// Disconnect restores system DNS before stopping the proxy. On any restore
// failure the listener stays alive so a loopback-configured host keeps DNS.
func (controller *Controller) Disconnect(ctx context.Context) error {
	controller.opMu.Lock()
	defer controller.opMu.Unlock()
	return controller.disconnectLocked(ctx, false)
}

func (controller *Controller) disconnectLocked(ctx context.Context, shuttingDown bool) error {
	controller.mu.RLock()
	current := controller.proxy
	connected := controller.connected
	alreadyShutdown := controller.shutdown
	controller.mu.RUnlock()

	if alreadyShutdown {
		return nil
	}
	if connected || controller.manager.State() != StateOriginal {
		if err := controller.manager.Restore(ctx); err != nil {
			return fmt.Errorf("restore system DNS; local proxy remains active: %w", err)
		}
	}

	if current != nil {
		current.Stop()
	}
	controller.mu.Lock()
	controller.connected = false
	if shuttingDown {
		controller.shutdown = true
	}
	controller.mu.Unlock()
	return nil
}

// Shutdown safely restores DNS and releases resources. It is idempotent. A
// failed restore intentionally leaves the controller live so callers can retry.
func (controller *Controller) Shutdown(ctx context.Context) error {
	controller.opMu.Lock()
	err := controller.disconnectLocked(ctx, true)
	controller.opMu.Unlock()
	if err != nil {
		return err
	}
	controller.stopAdapterWatcher()
	controller.stopBlocklistRefresher()
	controller.stopRelay()
	return nil
}

func (controller *Controller) startAdapterWatcher() {
	ctx, cancel := context.WithCancel(context.Background())
	controller.mu.Lock()
	controller.adapterCancel = cancel
	controller.mu.Unlock()

	controller.adapterWG.Add(1)
	go func() {
		defer controller.adapterWG.Done()
		ticker := time.NewTicker(config.AdapterPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				adapter, err := platform.DetectPrimaryAdapter()
				if err != nil || strings.TrimSpace(adapter) == "" {
					continue
				}
				controller.rebindAdapter(adapter)
			}
		}
	}()
}

func (controller *Controller) stopAdapterWatcher() {
	controller.mu.Lock()
	cancel := controller.adapterCancel
	controller.adapterCancel = nil
	controller.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	controller.adapterWG.Wait()
}

func (controller *Controller) rebindAdapter(nextAdapter string) {
	nextAdapter = strings.TrimSpace(nextAdapter)
	if nextAdapter == "" {
		return
	}

	controller.opMu.Lock()
	defer controller.opMu.Unlock()

	controller.mu.RLock()
	if controller.shutdown || nextAdapter == controller.adapter {
		controller.mu.RUnlock()
		return
	}
	currentAdapter := controller.adapter
	currentProxy := controller.proxy
	currentManager := controller.manager
	wasConnected := controller.connected || currentManager.State() != StateOriginal
	newManager := controller.newManager
	controller.mu.RUnlock()

	if !wasConnected {
		if rebinder, ok := currentProxy.(networkRebinder); ok {
			ctx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
			err := rebinder.RebindNetwork(ctx)
			cancel()
			if err != nil {
				controller.emitError(fmt.Errorf("active adapter changed from %s to %s; refresh upstream before the next connection: %w", currentAdapter, nextAdapter, err))
				return
			}
		}
		controller.mu.Lock()
		controller.adapter = nextAdapter
		controller.manager = newManager(nextAdapter)
		controller.mu.Unlock()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
	defer cancel()
	if err := currentManager.Restore(ctx); err != nil {
		controller.mu.Lock()
		controller.connected = false
		controller.mu.Unlock()
		controller.emitError(fmt.Errorf("active adapter changed from %s to %s; restore old adapter before rebinding: %w", currentAdapter, nextAdapter, err))
		return
	}

	if rebinder, ok := currentProxy.(networkRebinder); ok {
		if err := rebinder.RebindNetwork(ctx); err != nil {
			currentProxy.Stop()
			controller.mu.Lock()
			controller.connected = false
			controller.mu.Unlock()
			controller.emitError(fmt.Errorf("active adapter changed from %s to %s; upstream refresh failed and system DNS was left original: %w", currentAdapter, nextAdapter, err))
			return
		}
	}
	if !currentProxy.IsRunning() {
		if err := currentProxy.Start(); err != nil {
			controller.mu.Lock()
			controller.connected = false
			controller.mu.Unlock()
			controller.emitError(fmt.Errorf("active adapter changed from %s to %s; restart local proxy before redirecting: %w", currentAdapter, nextAdapter, err))
			return
		}
	}

	candidateManager := newManager(nextAdapter)
	if err := candidateManager.Redirect(ctx); err != nil {
		state := candidateManager.State()
		if state == StateOriginal {
			currentProxy.Stop()
			controller.mu.Lock()
			controller.connected = false
			controller.mu.Unlock()
		} else {
			controller.mu.Lock()
			controller.adapter = nextAdapter
			controller.manager = candidateManager
			controller.connected = currentProxy.IsRunning()
			controller.mu.Unlock()
		}
		controller.emitError(fmt.Errorf("active adapter changed from %s to %s; redirect new adapter: %w", currentAdapter, nextAdapter, err))
		return
	}

	controller.mu.Lock()
	controller.adapter = nextAdapter
	controller.manager = candidateManager
	controller.connected = currentProxy.IsRunning()
	controller.mu.Unlock()
}

// RefreshLatency performs an immediate HTTP health probe using the active proxy.
func (controller *Controller) RefreshLatency(ctx context.Context) error {
	controller.opMu.Lock()
	defer controller.opMu.Unlock()

	controller.mu.RLock()
	if controller.shutdown {
		controller.mu.RUnlock()
		return errors.New("controller is shut down")
	}
	current := controller.proxy
	controller.mu.RUnlock()

	latency, err := current.MeasureLatency(ctx)
	controller.mu.Lock()
	if controller.proxy == current {
		controller.latency = latency
		controller.latencyErr = err
	}
	controller.mu.Unlock()
	if err != nil {
		return fmt.Errorf("measure endpoint latency: %w", err)
	}
	return nil
}

// ApplySettings validates, activates, and persists a new configuration. When
// connected, endpoint changes use a restore/recreate/reconnect transaction.
func (controller *Controller) ApplySettings(ctx context.Context, next storage.Settings) error {
	if err := next.Validate(); err != nil {
		return err
	}

	controller.opMu.Lock()
	defer controller.opMu.Unlock()

	controller.mu.RLock()
	if controller.shutdown {
		controller.mu.RUnlock()
		return errors.New("controller is shut down")
	}
	previous := controller.settings
	current := controller.proxy
	connected := controller.connected
	controller.mu.RUnlock()

	next = next.Normalized()
	if !upstreamChanged(previous, next) {
		return controller.applySettingsInPlace(previous, next)
	}
	defer controller.applyBlocking(previous.Blocking, next.Blocking)

	// The pinned upstream changed, so the proxy must be replaced. System DNS is
	// restored first when it is redirected: the replacement transport has to
	// resolve and dial without routing through the listener being torn down.
	if connected || controller.manager.State() != StateOriginal {
		if err := controller.manager.Restore(ctx); err != nil {
			return fmt.Errorf("restore system DNS before applying settings; existing proxy remains active: %w", err)
		}
	}

	candidate := controller.newProxy(controller.proxyOptions(next))
	if !connected {
		return controller.swapIdleProxy(ctx, current, candidate, next)
	}
	return controller.swapConnectedProxy(ctx, current, candidate, previous, next)
}

// upstreamChanged reports whether new settings require a different proxy
// instance. Only the pinned upstream identity does; the latency interval is a
// scheduling concern applied to the running proxy.
func upstreamChanged(previous, next storage.Settings) bool {
	return previous.DoHURL != next.DoHURL ||
		previous.LatencyCheckDomain != next.LatencyCheckDomain ||
		previous.LatencyCheckPath != next.LatencyCheckPath
}

func (controller *Controller) applySettingsInPlace(previous, next storage.Settings) error {
	if err := controller.saveSettings(next); err != nil {
		return err
	}
	controller.mu.Lock()
	controller.settings = next
	if previous.LatencyInterval != next.LatencyInterval {
		controller.latency = 0
		controller.latencyErr = nil
	}
	controller.mu.Unlock()
	controller.applyBlocking(previous.Blocking, next.Blocking)
	return nil
}

// applyBlocking pushes filter changes to the engine. Enabled and mode take
// effect immediately; rule sources are reloaded in the background.
func (controller *Controller) applyBlocking(previous, next storage.Blocking) {
	controller.filter.SetEnabled(next.Enabled)
	controller.filter.SetMode(next.Mode)
	if blockingChanged(previous, next) {
		controller.RefreshBlocklist()
	}
}

// swapIdleProxy replaces a proxy that is not listening. Nothing is bound, so the
// candidate only has to be preparable and no rollback is needed: the previous
// stopped proxy has no state left to restore.
func (controller *Controller) swapIdleProxy(
	ctx context.Context,
	current, candidate proxy,
	next storage.Settings,
) error {
	if err := candidate.Prepare(ctx); err != nil {
		return fmt.Errorf("prepare new DoH endpoint: %w", err)
	}
	if err := controller.saveSettings(next); err != nil {
		return err
	}
	current.Stop()
	controller.installProxy(candidate, next, current.Stats(), false)
	return nil
}

// swapConnectedProxy replaces a live proxy transactionally. Any failure returns
// the host to the previous proxy, the previous settings, and its original DNS
// route; settings are saved only once the swap has succeeded.
func (controller *Controller) swapConnectedProxy(
	ctx context.Context,
	current, candidate proxy,
	previous, next storage.Settings,
) error {
	current.Stop()
	oldStats := current.Stats()
	if err := candidate.Prepare(ctx); err != nil {
		return controller.rollbackSettings(ctx, current, previous,
			fmt.Errorf("prepare new DoH endpoint: %w", err), true)
	}
	if err := candidate.Start(); err != nil {
		return controller.rollbackSettings(ctx, current, previous,
			fmt.Errorf("start reconfigured proxy: %w", err), true)
	}
	if err := controller.manager.Redirect(ctx); err != nil {
		if controller.manager.State() != StateOriginal {
			// The OS may already point at loopback. Keep this working candidate
			// alive and expose the uncertain connected state accurately.
			controller.installProxy(candidate, next, oldStats, true)
			return fmt.Errorf("redirect system DNS after applying settings; new proxy kept active: %w", err)
		}
		candidate.Stop()
		return controller.rollbackSettings(ctx, current, previous,
			fmt.Errorf("redirect system DNS after applying settings: %w", err), true)
	}

	controller.installProxy(candidate, next, oldStats, true)
	if err := controller.saveSettings(next); err != nil {
		return fmt.Errorf("settings applied but could not be saved: %w", err)
	}
	return nil
}

func (controller *Controller) saveSettings(settings storage.Settings) error {
	if controller.store == nil {
		return nil
	}
	if err := controller.store.Save(settings); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	return nil
}

func (controller *Controller) rollbackSettings(
	ctx context.Context,
	previousProxy proxy,
	previous storage.Settings,
	cause error,
	wasConnected bool,
) error {
	if !wasConnected {
		// The previous stopped proxy is still a valid future listener. It is
		// installed again without binding until the next Connect call.
		controller.mu.Lock()
		controller.settings = previous
		controller.connected = false
		controller.mu.Unlock()
		return cause
	}

	startErr := previousProxy.Start()
	var redirectErr error
	if startErr == nil {
		redirectErr = controller.manager.Redirect(ctx)
	}
	state := controller.manager.State()
	if redirectErr != nil && state == StateOriginal && startErr == nil {
		previousProxy.Stop()
	}
	controller.mu.Lock()
	controller.connected = startErr == nil && state != StateOriginal
	controller.settings = previous
	controller.mu.Unlock()
	if startErr != nil || redirectErr != nil {
		rollbackErrors := []error{cause}
		if startErr != nil {
			rollbackErrors = append(rollbackErrors, fmt.Errorf("restart previous proxy: %w", startErr))
		}
		if redirectErr != nil {
			rollbackErrors = append(rollbackErrors, fmt.Errorf("restore previous system DNS route: %w", redirectErr))
		}
		return errors.Join(rollbackErrors...)
	}
	return cause
}

func (controller *Controller) installProxy(next proxy, nextSettings storage.Settings, oldStats dns.Stats, connected bool) {
	controller.mu.Lock()
	previous := controller.relay
	controller.proxy = next
	controller.settings = nextSettings
	controller.statsBase = addStats(controller.statsBase, oldStats)
	controller.connected = connected
	controller.latency = 0
	controller.latencyErr = nil
	controller.relay = controller.startRelay(next, controller.statsBase.Received)
	controller.mu.Unlock()

	// Cancel without waiting. installProxy runs under opMu, and the outgoing
	// relay's error goroutine may be blocked acquiring opMu inside
	// recoverFatalListener; waiting here would deadlock. The goroutines observe
	// the canceled context and exit on their own.
	if previous != nil {
		previous.cancel()
	}
}

// startRelay forwards source's streams onto the controller's stable streams.
// eventBase offsets query IDs so they keep increasing across proxy replacements.
func (controller *Controller) startRelay(source proxy, eventBase uint64) *eventRelay {
	ctx, cancel := context.WithCancel(context.Background())
	relay := &eventRelay{cancel: cancel, done: make(chan struct{})}

	var running sync.WaitGroup
	running.Add(2)
	go func(events <-chan dns.QueryEvent) {
		defer running.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				event.ID += eventBase
				select {
				case controller.events <- event:
				default:
					// Query forwarding must never block on a slow terminal.
				}
			}
		}
	}(source.Events())
	go func(failures <-chan error) {
		defer running.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case err, ok := <-failures:
				if !ok {
					return
				}
				controller.recoverFatalListener(source, err)
			}
		}
	}(source.Errors())
	go func() {
		running.Wait()
		close(relay.done)
	}()
	return relay
}

// addStats accumulates counters across proxy replacements so a settings change
// does not appear to reset the session's totals.
func addStats(left, right dns.Stats) dns.Stats {
	return dns.Stats{
		Received:  left.Received + right.Received,
		Succeeded: left.Succeeded + right.Succeeded,
		Blocked:   left.Blocked + right.Blocked,
		Failed:    left.Failed + right.Failed,
		Dropped:   left.Dropped + right.Dropped,
		// The cache belongs to the live proxy, so its counters are taken from
		// the current snapshot rather than summed with a replaced proxy's.
		Cache: right.Cache,
	}
}

func (controller *Controller) recoverFatalListener(source proxy, listenerErr error) {
	controller.opMu.Lock()
	defer controller.opMu.Unlock()

	controller.mu.RLock()
	current := controller.proxy
	shutdown := controller.shutdown
	controller.mu.RUnlock()
	if shutdown || current != source {
		return
	}

	fatalErr := fmt.Errorf("local DNS listener stopped unexpectedly: %w", listenerErr)
	if controller.manager.State() == StateOriginal {
		controller.mu.Lock()
		controller.connected = false
		controller.mu.Unlock()
		controller.emitError(fatalErr)
		return
	}

	// Restore host connectivity transactionally. Restart first so DNS keeps
	// working while restoration commands run; stop only after restore succeeds.
	restartErr := source.Start()
	restoreCtx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
	restoreErr := controller.manager.Restore(restoreCtx)
	cancel()
	if restoreErr == nil {
		if restartErr == nil {
			source.Stop()
		}
		controller.mu.Lock()
		controller.connected = false
		controller.mu.Unlock()
		controller.emitError(errors.Join(fatalErr,
			errors.New("system DNS was restored and Netsieve was disconnected")))
		return
	}

	controller.mu.Lock()
	controller.connected = source.IsRunning()
	controller.mu.Unlock()
	recoveryErrors := []error{fatalErr, fmt.Errorf("restore system DNS: %w", restoreErr)}
	if restartErr != nil {
		recoveryErrors = append(recoveryErrors, fmt.Errorf("restart safety listener: %w", restartErr))
	}
	controller.emitError(errors.Join(recoveryErrors...))
}

func (controller *Controller) emitError(err error) {
	if err == nil {
		return
	}
	select {
	case controller.errors <- err:
	default:
	}
}

// stopRelay must be called with opMu released; see eventRelay.stop.
func (controller *Controller) stopRelay() {
	controller.mu.Lock()
	relay := controller.relay
	controller.relay = nil
	controller.mu.Unlock()
	relay.stop()
}
