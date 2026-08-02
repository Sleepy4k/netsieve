package dns

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxyForwardsUDPQueryOverDoH(t *testing.T) {
	query := validDNSMessage(0x42, 0x10)
	answer := validDNSMessage(0x42, 0x10)
	answer[2] = 0x81
	answer[3] = 0x80

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/dns-message" {
			t.Errorf("Content-Type = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/dns-message" {
			t.Errorf("Accept = %q", got)
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			http.Error(w, "read failed", http.StatusInternalServerError)
			return
		}
		if !bytes.Equal(body, query) {
			t.Errorf("request body = %x, want %x", body, query)
		}

		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(answer)
	}))
	defer server.Close()

	proxy := newProxy(server.URL, "127.0.0.1:0", server.Client())
	if err := proxy.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proxy.Stop()

	client, err := net.DialUDP("udp4", nil, proxy.Addr())
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}

	if _, err := client.Write(query); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got := make([]byte, 512)
	n, err := client.Read(got)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !bytes.Equal(got[:n], answer) {
		t.Fatalf("response = %x, want %x", got[:n], answer)
	}
	if got := proxy.QueriesSent(); got != 1 {
		t.Fatalf("QueriesSent = %d, want 1", got)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

func TestProxyStartStopCanRepeat(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, context.Canceled
		}),
	}
	proxy := newProxy("https://example.test/dns-query", "127.0.0.1:0", client)

	for range 3 {
		if err := proxy.Start(); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if !proxy.IsRunning() {
			t.Fatal("proxy should be running")
		}
		proxy.Stop()
		if proxy.IsRunning() {
			t.Fatal("proxy should be stopped")
		}
	}
	proxy.Stop()
}

func TestMeasureLatencyUsesDNSMessagePost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if !bytes.Equal(body, healthCheckQuery) {
			t.Errorf("health body = %x, want %x", body, healthCheckQuery)
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(validDNSMessage(0, 0))
	}))
	defer server.Close()

	if got := MeasureLatency(server.URL); got < 0 {
		t.Fatalf("MeasureLatency = %s, want non-negative", got)
	}
}

func TestNewDoHClientRejectsUnsupportedScheme(t *testing.T) {
	if _, err := newDoHClient(
		context.Background(),
		"ftp://example.test/dns-query",
		time.Second,
	); err == nil {
		t.Fatal("newDoHClient returned nil error")
	}
}

func validDNSMessage(idHigh, idLow byte) []byte {
	return []byte{
		idHigh, idLow,
		0x01, 0x00,
		0x00, 0x01,
		0x00, 0x00,
		0x00, 0x00,
		0x00, 0x00,
		0x00,
		0x00, 0x01,
		0x00, 0x01,
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
