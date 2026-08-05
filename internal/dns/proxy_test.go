package dns

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProxyForwardsAndEmitsPendingCompletion(t *testing.T) {
	query, _, err := buildQuery(0x4210, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	answer := append([]byte(nil), query...)
	answer[2] = 0x81
	answer[3] = 0x80

	server := newIPv4Server(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, readErr := io.ReadAll(request.Body)
		if readErr != nil {
			t.Errorf("read request: %v", readErr)
		}
		if request.Method != http.MethodPost || !bytes.Equal(body, query) {
			t.Errorf("unexpected DoH request: %s %x", request.Method, body)
		}
		writer.Header().Set("Content-Type", "application/dns-message")
		_, _ = writer.Write(answer)
	}))
	defer server.Close()

	proxy := NewProxy(Options{Endpoint: server.URL, ListenAddr: "127.0.0.1:0", LatencyDomain: "health.example"})
	proxy.client = server.Client()
	if err := proxy.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proxy.Stop()

	client, err := net.DialUDP("udp", nil, proxy.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := client.Write(query); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 512)
	n, err := client.Read(response)
	if err != nil {
		t.Fatalf("read DNS response: %v", err)
	}
	if !bytes.Equal(response[:n], answer) {
		t.Fatalf("response = %x, want %x", response[:n], answer)
	}

	pending := receiveEvent(t, proxy.Events())
	completion := receiveEvent(t, proxy.Events())
	if pending.ID != completion.ID || pending.Status != QueryPending || completion.Status != QuerySuccess {
		t.Fatalf("events = %#v, %#v", pending, completion)
	}
	if completion.Domain != "example.com" || completion.Type != "A" || completion.RCode == nil || *completion.RCode != 0 {
		t.Fatalf("completion event = %#v", completion)
	}
	if stats := proxy.Stats(); stats.Received != 1 || stats.Succeeded != 1 || stats.Failed != 0 || stats.Dropped != 0 {
		t.Fatalf("Stats = %+v", stats)
	}
}

func TestProxyCanRestart(t *testing.T) {
	proxy := NewProxy(Options{Endpoint: "http://127.0.0.1:1/dns-query", ListenAddr: "127.0.0.1:0", LatencyDomain: "example.com"})
	proxy.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.Canceled
	})}
	for range 3 {
		if err := proxy.Start(); err != nil {
			if strings.Contains(err.Error(), "operation not permitted") {
				t.Skipf("sandbox does not permit UDP listener: %v", err)
			}
			t.Fatal(err)
		}
		if !proxy.IsRunning() || proxy.Addr() == nil {
			t.Fatal("proxy is not running after Start")
		}
		proxy.Stop()
		if proxy.IsRunning() || proxy.Addr() != nil {
			t.Fatal("proxy is still running after Stop")
		}
	}
}

func TestFatalListenerExitClearsRunningAndEmitsError(t *testing.T) {
	proxy := NewProxy(Options{Endpoint: "http://127.0.0.1:1/dns-query", ListenAddr: "127.0.0.1:0", LatencyDomain: "example.com"})
	proxy.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.Canceled
	})}
	if err := proxy.Start(); err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Skipf("sandbox does not permit UDP listener: %v", err)
		}
		t.Fatal(err)
	}
	proxy.lifecycleMu.Lock()
	connection := proxy.run.listeners.udp[0]
	proxy.lifecycleMu.Unlock()
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-proxy.Errors():
		if err == nil || proxy.IsRunning() {
			t.Fatalf("error/running = %v/%v", err, proxy.IsRunning())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fatal listener notification")
	}
	proxy.Stop()
}

func TestMeasureLatencyValidatesAPIResponse(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet || request.Body != nil {
			t.Fatalf("request = %s body=%v", request.Method, request.Body)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(bytes.NewBufferString(`{"dns":false}`)),
		}, nil
	})}

	proxy := NewProxy(Options{Endpoint: "http://example.test/dns-query", ListenAddr: "127.0.0.1:0", LatencyDomain: "health.example.com"})
	proxy.client = client
	proxy.latencyClient = client
	if _, err := proxy.MeasureLatency(context.Background()); err == nil {
		t.Fatal("MeasureLatency accepted dns=false")
	}
}

func TestMeasureLatencyUsesConfiguredHTTPAPI(t *testing.T) {
	server := newIPv4Server(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/api/info/login" {
			t.Errorf("latency request = %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"dns":true,"https_port":443,"took":2.4}`)
	}))
	defer server.Close()

	proxy := NewProxy(Options{Endpoint: server.URL + "/dns-query", ListenAddr: "127.0.0.1:0", LatencyDomain: "127.0.0.1", LatencyPath: "/api/info/login"})
	latency, err := proxy.MeasureLatency(context.Background())
	if err != nil || latency <= 0 {
		t.Fatalf("MeasureLatency = %v, %v", latency, err)
	}
}

func TestNewDoHClientSurvivesReplacedDefaultTransport(t *testing.T) {
	original := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.Canceled
	})
	defer func() { http.DefaultTransport = original }()

	client, err := newDoHClient(context.Background(), "http://127.0.0.1:8053/dns-query", time.Second, nil)
	if err != nil {
		t.Fatalf("newDoHClient: %v", err)
	}
	if _, ok := client.Transport.(*http.Transport); !ok {
		t.Fatalf("transport = %T, want *http.Transport", client.Transport)
	}
}

func TestNewDoHClientRejectsRedirects(t *testing.T) {
	client, err := newDoHClient(context.Background(), "http://127.0.0.1:8053/dns-query", time.Second, nil)
	if err != nil {
		t.Fatalf("newDoHClient: %v", err)
	}
	err = client.CheckRedirect(&http.Request{}, []*http.Request{{}})
	if !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("CheckRedirect error = %v", err)
	}
}

func TestPrepareRejectsRootHealthDomainBeforeResolution(t *testing.T) {
	proxy := NewProxy(Options{Endpoint: "http://127.0.0.1:8053/dns-query", ListenAddr: "127.0.0.1:0", LatencyDomain: "."})
	if err := proxy.Prepare(context.Background()); err == nil {
		t.Fatal("Prepare accepted the DNS root health domain")
	}
}

func receiveEvent(t *testing.T, events <-chan QueryEvent) QueryEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for query event")
		return QueryEvent{}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func newIPv4Server(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("sandbox does not permit test listener: %v", err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.Listener = listener
	server.Start()
	return server
}
