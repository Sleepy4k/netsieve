package proxy

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"netsieve/internal/dns"
	"netsieve/internal/storage"
)

type fakeProxy struct {
	mu         sync.Mutex
	endpoint   string
	running    bool
	prepareErr error
	startErr   error
	latency    time.Duration
	latencyErr error
	stats      dns.Stats
	events     chan dns.QueryEvent
	errors     chan error
	starts     int
	stops      int
	rebinds    int
	rebindErr  error
}

func (proxy *fakeProxy) RebindNetwork(context.Context) error {
	proxy.rebinds++
	return proxy.rebindErr
}

func newFakeProxy(endpoint string) *fakeProxy {
	return &fakeProxy{
		endpoint: endpoint,
		events:   make(chan dns.QueryEvent, 8),
		errors:   make(chan error, 8),
	}
}
func (proxy *fakeProxy) Prepare(context.Context) error { return proxy.prepareErr }
func (proxy *fakeProxy) Start() error {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	proxy.starts++
	if proxy.startErr != nil {
		return proxy.startErr
	}
	proxy.running = true
	return nil
}
func (proxy *fakeProxy) Stop() {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	proxy.stops++
	proxy.running = false
}
func (proxy *fakeProxy) IsRunning() bool {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	return proxy.running
}
func (proxy *fakeProxy) Stats() dns.Stats              { return proxy.stats }
func (proxy *fakeProxy) Events() <-chan dns.QueryEvent { return proxy.events }
func (proxy *fakeProxy) Errors() <-chan error          { return proxy.errors }
func (proxy *fakeProxy) MeasureLatency(context.Context) (time.Duration, error) {
	return proxy.latency, proxy.latencyErr
}

type fakeManager struct {
	state       State
	redirectErr error
	restoreErr  error
	redirects   int
	restores    int
}

func (manager *fakeManager) Redirect(context.Context) error {
	manager.redirects++
	if manager.redirectErr == nil {
		manager.state = StateRedirected
	}
	return manager.redirectErr
}
func (manager *fakeManager) Restore(context.Context) error {
	manager.restores++
	if manager.restoreErr == nil {
		manager.state = StateOriginal
	}
	return manager.restoreErr
}
func (manager *fakeManager) State() State { return manager.state }

type fakeStore struct {
	values []storage.Settings
	err    error
}

func (store *fakeStore) Save(value storage.Settings) error {
	store.values = append(store.values, value)
	return store.err
}

func TestDisconnectKeepsProxyRunningWhenRestoreFails(t *testing.T) {
	initial := storage.Default()
	activeProxy := newFakeProxy(initial.DoHURL)
	activeProxy.running = true
	manager := &fakeManager{state: StateRedirected, restoreErr: errors.New("no permission")}
	controller := newController(initial, nil, "127.0.0.1:0", "eth0",
		func(string, string, string, string) proxy { return activeProxy }, manager)
	controller.connected = true
	t.Cleanup(func() {
		manager.restoreErr = nil
		_ = controller.Shutdown(context.Background())
	})

	if err := controller.Disconnect(context.Background()); err == nil {
		t.Fatal("Disconnect returned nil")
	}
	if !activeProxy.IsRunning() || activeProxy.stops != 0 {
		t.Fatalf("running = %v, stops = %d; listener must remain active", activeProxy.IsRunning(), activeProxy.stops)
	}
}

func TestShutdownStopsProxyAfterSuccessfulRestore(t *testing.T) {
	initial := storage.Default()
	activeProxy := newFakeProxy(initial.DoHURL)
	activeProxy.running = true
	manager := &fakeManager{state: StateRedirected}
	controller := newController(initial, nil, "127.0.0.1:0", "eth0",
		func(string, string, string, string) proxy { return activeProxy }, manager)
	controller.connected = true

	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if activeProxy.IsRunning() || activeProxy.stops != 1 || manager.restores != 1 {
		t.Fatalf("running=%v stops=%d restores=%d", activeProxy.IsRunning(), activeProxy.stops, manager.restores)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatalf("second Shutdown: %v", err)
	}
}

func TestApplySettingsWhileDisconnectedDoesNotStartListener(t *testing.T) {
	initial := storage.Default()
	oldProxy := newFakeProxy(initial.DoHURL)
	newProxy := newFakeProxy("https://resolver.example/dns-query")
	manager := &fakeManager{state: StateOriginal}
	store := &fakeStore{}
	controller := newController(initial, store, "127.0.0.1:53", "eth0",
		func(endpoint, _, _, _ string) proxy {
			if endpoint == initial.DoHURL {
				return oldProxy
			}
			return newProxy
		}, manager)
	t.Cleanup(func() { _ = controller.Shutdown(context.Background()) })

	next := initial
	next.DoHURL = "https://resolver.example/dns-query"
	if err := controller.ApplySettings(context.Background(), next); err != nil {
		t.Fatal(err)
	}
	if newProxy.starts != 0 || newProxy.IsRunning() {
		t.Fatalf("starts=%d running=%v", newProxy.starts, newProxy.IsRunning())
	}
	if got := controller.Snapshot().Endpoint; got != next.DoHURL {
		t.Fatalf("endpoint=%q", got)
	}
}

func TestSnapshotPreservesAllStatsAcrossProxyReplacement(t *testing.T) {
	initial := storage.Default()
	oldProxy := newFakeProxy(initial.DoHURL)
	oldProxy.stats = dns.Stats{Received: 7, Succeeded: 5, Failed: 1, Dropped: 1}
	newProxy := newFakeProxy("https://resolver.example/dns-query")
	newProxy.stats = dns.Stats{Received: 3, Succeeded: 2, Failed: 1}
	manager := &fakeManager{state: StateOriginal}
	controller := newController(initial, nil, "127.0.0.1:53", "eth0",
		func(endpoint, _, _, _ string) proxy {
			if endpoint == initial.DoHURL {
				return oldProxy
			}
			return newProxy
		}, manager)
	t.Cleanup(func() { _ = controller.Shutdown(context.Background()) })

	next := initial
	next.DoHURL = "https://resolver.example/dns-query"
	if err := controller.ApplySettings(context.Background(), next); err != nil {
		t.Fatal(err)
	}
	snapshot := controller.Snapshot()
	want := dns.Stats{Received: 10, Succeeded: 7, Failed: 2, Dropped: 1}
	if snapshot.Stats != want || snapshot.QueryTotal != want.Received {
		t.Fatalf("snapshot stats = %+v total=%d, want %+v", snapshot.Stats, snapshot.QueryTotal, want)
	}
}

func TestFatalListenerRestoresSystemDNS(t *testing.T) {
	initial := storage.Default()
	activeProxy := newFakeProxy(initial.DoHURL)
	activeProxy.running = true
	manager := &fakeManager{state: StateRedirected}
	controller := newController(initial, nil, "127.0.0.1:0", "eth0",
		func(string, string, string, string) proxy { return activeProxy }, manager)
	controller.connected = true

	activeProxy.mu.Lock()
	activeProxy.running = false
	activeProxy.mu.Unlock()
	activeProxy.errors <- errors.New("listener failed")
	select {
	case <-controller.Errors():
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for lifecycle error")
	}
	if manager.State() != StateOriginal || controller.Snapshot().Connected {
		t.Fatalf("state=%v snapshot=%+v", manager.State(), controller.Snapshot())
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAdapterChangeRestoresThenRedirectsNewAdapter(t *testing.T) {
	initial := storage.Default()
	activeProxy := newFakeProxy(initial.DoHURL)
	activeProxy.running = true
	oldManager := &fakeManager{state: StateRedirected}
	newManager := &fakeManager{state: StateOriginal}
	controller := newController(initial, nil, "127.0.0.1:0", "wifi0",
		func(string, string, string, string) proxy { return activeProxy }, oldManager)
	controller.newManager = func(adapter string) dnsManager {
		if adapter != "eth0" {
			t.Fatalf("new manager adapter = %q", adapter)
		}
		return newManager
	}
	controller.connected = true

	controller.rebindAdapter("eth0")
	if oldManager.restores != 1 || newManager.redirects != 1 || activeProxy.rebinds != 1 {
		t.Fatalf("restores=%d redirects=%d rebinds=%d", oldManager.restores, newManager.redirects, activeProxy.rebinds)
	}
	snapshot := controller.Snapshot()
	if snapshot.Adapter != "eth0" || !snapshot.Connected {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAdapterChangeWhileDisconnectedRefreshesTransport(t *testing.T) {
	initial := storage.Default()
	inactiveProxy := newFakeProxy(initial.DoHURL)
	manager := &fakeManager{state: StateOriginal}
	controller := newController(initial, nil, "127.0.0.1:0", "wifi0",
		func(string, string, string, string) proxy { return inactiveProxy }, manager)
	controller.newManager = func(string) dnsManager { return &fakeManager{state: StateOriginal} }

	controller.rebindAdapter("eth0")
	if inactiveProxy.rebinds != 1 || controller.Snapshot().Adapter != "eth0" {
		t.Fatalf("rebinds=%d snapshot=%+v", inactiveProxy.rebinds, controller.Snapshot())
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}
