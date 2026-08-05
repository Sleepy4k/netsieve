package dns

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"netsieve/internal/blocklist"
)

// staticFilter blocks exactly the domains it is given.
type staticFilter struct {
	blocked map[string]string
	mode    blocklist.Mode
}

func (filter staticFilter) Match(domain string) blocklist.Decision {
	rule, found := filter.blocked[strings.ToLower(strings.TrimSuffix(domain, "."))]
	if !found {
		return blocklist.Decision{}
	}
	return blocklist.Decision{Blocked: true, Rule: rule, Source: "test"}
}

func (filter staticFilter) Mode() blocklist.Mode {
	if filter.mode == "" {
		return blocklist.DefaultMode
	}
	return filter.mode
}

func (staticFilter) Enabled() bool { return true }

// startTestProxy binds a proxy on an ephemeral loopback port and returns its
// address along with a counter of upstream requests.
func startTestProxy(t *testing.T, filter Filter) (*Proxy, string, *atomic.Int64) {
	t.Helper()
	var upstreamCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		body, err := io.ReadAll(io.LimitReader(request.Body, 4096))
		if err != nil {
			http.Error(writer, "bad request", http.StatusBadRequest)
			return
		}
		question, err := firstQuestion(body)
		if err != nil {
			http.Error(writer, "bad question", http.StatusBadRequest)
			return
		}
		answer := append([]byte(nil), 0xc0, 0x0c)
		answer = binary.BigEndian.AppendUint16(answer, question.type_)
		answer = binary.BigEndian.AppendUint16(answer, classIN)
		answer = binary.BigEndian.AppendUint32(answer, 300)
		answer = binary.BigEndian.AppendUint16(answer, 4)
		answer = append(answer, 93, 184, 216, 34)
		writer.Header().Set("Content-Type", "application/dns-message")
		_, _ = writer.Write(buildSyntheticResponse(body, rcodeNoError, answer, 1))
	}))
	t.Cleanup(server.Close)

	proxy := NewProxy(Options{
		Endpoint:   server.URL + "/dns-query",
		ListenAddr: "127.0.0.1:0",
		// An IP literal keeps the test hermetic: no name has to resolve.
		LatencyDomain: "127.0.0.1",
		Filter:        filter,
	})
	if err := proxy.Start(); err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Skipf("sandbox does not permit a DNS listener: %v", err)
		}
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(proxy.Stop)

	address := proxy.Addr()
	if address == nil {
		t.Fatal("proxy reported no bound address")
	}
	return proxy, address.String(), &upstreamCalls
}

func exchangeUDP(t *testing.T, address string, request []byte) []byte {
	t.Helper()
	connection, err := net.Dial("udp", address)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Write(request); err != nil {
		t.Fatalf("write: %v", err)
	}
	buffer := make([]byte, 4096)
	n, err := connection.Read(buffer)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return buffer[:n]
}

// A blocked query must be answered locally: no upstream request, so the lookup
// costs no round trip and never tells the resolver what was asked.
func TestBlockedQueryIsAnsweredLocallyWithoutContactingUpstream(t *testing.T) {
	filter := staticFilter{blocked: map[string]string{"ads.example.com": "ads.example.com"}}
	proxy, address, upstreamCalls := startTestProxy(t, filter)

	request, _, err := buildQuery(0x4242, "ads.example.com", typeA)
	if err != nil {
		t.Fatal(err)
	}
	response := exchangeUDP(t, address, request)

	if rcode := int(binary.BigEndian.Uint16(response[2:4]) & 0x000f); rcode != rcodeNXDomain {
		t.Fatalf("rcode = %d, want NXDOMAIN", rcode)
	}
	if _, err := validateDNSResponse(request, response); err != nil {
		t.Fatalf("blocked response failed validation: %v", err)
	}
	if calls := upstreamCalls.Load(); calls != 0 {
		t.Fatalf("upstream received %d requests for a blocked name", calls)
	}
	if stats := proxy.Stats(); stats.Blocked != 1 || stats.Succeeded != 0 {
		t.Fatalf("stats = %+v, want one blocked and no successes", stats)
	}

	event := waitForCompletion(t, proxy)
	if event.Status != QueryBlocked || event.Outcome() != OutcomeBlocked {
		t.Fatalf("event status = %v outcome = %v", event.Status, event.Outcome())
	}
	if event.Rule != "ads.example.com" {
		t.Fatalf("event rule = %q, want the matching rule recorded", event.Rule)
	}
}

// A repeated question is answered from cache, so the upstream sees it once.
func TestRepeatedQueryIsServedFromCache(t *testing.T) {
	proxy, address, upstreamCalls := startTestProxy(t, nil)

	for id := uint16(1); id <= 3; id++ {
		request, _, err := buildQuery(id, "example.com", typeA)
		if err != nil {
			t.Fatal(err)
		}
		response := exchangeUDP(t, address, request)
		if got := binary.BigEndian.Uint16(response[0:2]); got != id {
			t.Fatalf("transaction ID = %#04x, want %#04x", got, id)
		}
		if _, err := validateDNSResponse(request, response); err != nil {
			t.Fatalf("response %d failed validation: %v", id, err)
		}
	}
	if calls := upstreamCalls.Load(); calls != 1 {
		t.Fatalf("upstream received %d requests, want one followed by cache hits", calls)
	}
	if cache := proxy.Stats().Cache; cache.Hits != 2 {
		t.Fatalf("cache = %+v, want two hits", cache)
	}
}

// TCP is the transport a client retries on after a truncated UDP answer;
// without it those lookups fail outright.
func TestProxyServesDNSOverTCP(t *testing.T) {
	_, address, _ := startTestProxy(t, nil)

	connection, err := net.Dial("tcp", address)
	if err != nil {
		t.Skipf("TCP listener unavailable in this environment: %v", err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}

	request, _, err := buildQuery(0x9999, "example.com", typeA)
	if err != nil {
		t.Fatal(err)
	}
	framed := make([]byte, 2, 2+len(request))
	binary.BigEndian.PutUint16(framed, uint16(len(request)))
	framed = append(framed, request...)
	if _, err := connection.Write(framed); err != nil {
		t.Fatalf("write: %v", err)
	}

	header := make([]byte, 2)
	if _, err := io.ReadFull(connection, header); err != nil {
		t.Fatalf("read length prefix: %v", err)
	}
	response := make([]byte, binary.BigEndian.Uint16(header))
	if _, err := io.ReadFull(connection, response); err != nil {
		t.Fatalf("read response: %v", err)
	}
	if _, err := validateDNSResponse(request, response); err != nil {
		t.Fatalf("TCP response failed validation: %v", err)
	}
}

func waitForCompletion(t *testing.T, proxy *Proxy) QueryEvent {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case event := <-proxy.Events():
			if event.Status != QueryPending {
				return event
			}
		case <-deadline:
			t.Fatal("timed out waiting for a completion event")
		}
	}
}
