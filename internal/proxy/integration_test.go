package proxy

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"netsieve/internal/blocklist"
	"netsieve/internal/dns"
	"netsieve/internal/storage"
)

// TestControllerEndToEndFiltersCachesAndForwards drives the real proxy through
// the real controller against a local DoH server. System DNS is never touched:
// the manager is a fake, so the test exercises the query path without needing
// privileges or changing the host.
func TestControllerEndToEndFiltersCachesAndForwards(t *testing.T) {
	var upstreamCalls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		body, err := io.ReadAll(io.LimitReader(request.Body, 4096))
		if err != nil {
			http.Error(writer, "bad request", http.StatusBadRequest)
			return
		}
		writer.Header().Set("Content-Type", "application/dns-message")
		_, _ = writer.Write(answerFor(body))
	}))
	defer upstream.Close()

	rules := filepath.Join(t.TempDir(), "blocklist.txt")
	if err := os.WriteFile(rules, []byte("0.0.0.0 ads.example.com\n||tracker.example.net^\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings := storage.Default()
	settings.DoHURL = upstream.URL + "/dns-query"
	// localhost resolves from the hosts file, so preparing the latency
	// transport needs no network and no DNS.
	settings.LatencyCheckDomain = "localhost"
	settings.LatencyInterval = 0
	settings.Blocking = storage.Blocking{
		Enabled:         true,
		Mode:            blocklist.ModeNXDomain,
		RefreshInterval: 0,
		Sources:         []string{rules},
	}
	if err := settings.Validate(); err != nil {
		t.Fatalf("settings: %v", err)
	}

	controller := newController(settings, nil, "127.0.0.1:0", "eth0",
		func(options dns.Options) proxy { return dns.NewProxy(options) },
		&fakeManager{state: StateOriginal})
	controller.startBlocklistRefresher()
	t.Cleanup(func() { _ = controller.Shutdown(context.Background()) })

	if err := controller.Connect(context.Background()); err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Skipf("sandbox does not permit a DNS listener: %v", err)
		}
		t.Fatalf("Connect: %v", err)
	}
	address := listenerAddress(t, controller)
	waitForRules(t, controller)

	// A listed domain is answered from local rules without any upstream call.
	blocked := exchange(t, address, 1, "sub.ads.example.com")
	if rcode := blocked[3] & 0x0f; rcode != 3 {
		t.Fatalf("blocked rcode = %d, want NXDOMAIN", rcode)
	}
	if calls := upstreamCalls.Load(); calls != 0 {
		t.Fatalf("upstream saw %d calls for a blocked name", calls)
	}

	// An Adblock-syntax rule from the same file behaves identically.
	if rcode := exchange(t, address, 2, "tracker.example.net")[3] & 0x0f; rcode != 3 {
		t.Fatalf("adblock rule did not block: rcode = %d", rcode)
	}

	// An unlisted domain is forwarded once, then served from cache.
	for id := uint16(3); id <= 5; id++ {
		if rcode := exchange(t, address, id, "example.com")[3] & 0x0f; rcode != 0 {
			t.Fatalf("forwarded query %d returned rcode %d", id, rcode)
		}
	}
	if calls := upstreamCalls.Load(); calls != 1 {
		t.Fatalf("upstream saw %d calls, want one followed by cache hits", calls)
	}

	snapshot := controller.Snapshot()
	if snapshot.Stats.Blocked != 2 {
		t.Fatalf("blocked stat = %d, want 2", snapshot.Stats.Blocked)
	}
	if snapshot.Stats.Succeeded != 3 || snapshot.Stats.Cache.Hits != 2 {
		t.Fatalf("stats = %+v, want three successes with two cache hits", snapshot.Stats)
	}

	// An allow rule must beat the list, take effect immediately, and be
	// reflected in the persisted settings.
	if err := controller.Allow(context.Background(), "sub.ads.example.com"); err != nil {
		t.Fatalf("Allow: %v", err)
	}
	waitFor(t, "allow rule to apply", func() bool {
		return !controller.filter.Match("sub.ads.example.com").Blocked
	})
	if rcode := exchange(t, address, 6, "sub.ads.example.com")[3] & 0x0f; rcode != 0 {
		t.Fatalf("allowed domain was still blocked")
	}
	if !controller.filter.Match("other.ads.example.com").Blocked {
		t.Fatal("the allow rule leaked to a sibling domain")
	}

	if err := controller.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
}

// answerFor builds a NOERROR response with one A record for the request's
// question, using a compression pointer to the echoed question name.
func answerFor(request []byte) []byte {
	const (
		typeA   = 1
		classIN = 1
	)
	answer := []byte{0xc0, 0x0c}
	answer = binary.BigEndian.AppendUint16(answer, typeA)
	answer = binary.BigEndian.AppendUint16(answer, classIN)
	answer = binary.BigEndian.AppendUint32(answer, 300)
	answer = binary.BigEndian.AppendUint16(answer, 4)
	answer = append(answer, 93, 184, 216, 34)

	response := append([]byte(nil), request[:12]...)
	questionEnd := 12
	for questionEnd < len(request) && request[questionEnd] != 0 {
		questionEnd += int(request[questionEnd]) + 1
	}
	questionEnd += 5 // root label plus type and class
	if questionEnd > len(request) {
		questionEnd = len(request)
	}
	response = append(response, request[12:questionEnd]...)
	response = append(response, answer...)

	binary.BigEndian.PutUint16(response[2:4], 0x8180) // response, RD, RA
	binary.BigEndian.PutUint16(response[4:6], 1)
	binary.BigEndian.PutUint16(response[6:8], 1)
	binary.BigEndian.PutUint16(response[8:10], 0)
	binary.BigEndian.PutUint16(response[10:12], 0)
	return response
}

func listenerAddress(t *testing.T, controller *Controller) string {
	t.Helper()
	controller.mu.RLock()
	current := controller.proxy
	controller.mu.RUnlock()
	real, ok := current.(*dns.Proxy)
	if !ok {
		t.Fatalf("proxy type = %T, want the real implementation", current)
	}
	address := real.Addr()
	if address == nil {
		t.Fatal("proxy reported no bound address")
	}
	return address.String()
}

func waitForRules(t *testing.T, controller *Controller) {
	t.Helper()
	waitFor(t, "blocklist to load", func() bool {
		return controller.BlockingStats().Deny > 0
	})
}

func waitFor(t *testing.T, what string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// exchange sends one UDP query and returns the response.
func exchange(t *testing.T, address string, id uint16, domain string) []byte {
	t.Helper()
	request := []byte{0, 0, 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(request[0:2], id)
	for _, label := range strings.Split(domain, ".") {
		request = append(request, byte(len(label)))
		request = append(request, label...)
	}
	request = append(request, 0)
	request = binary.BigEndian.AppendUint16(request, 1) // A
	request = binary.BigEndian.AppendUint16(request, 1) // IN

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
		t.Fatalf("read %s: %v", domain, err)
	}
	if got := binary.BigEndian.Uint16(buffer[0:2]); got != id {
		t.Fatalf("transaction ID = %#04x, want %#04x", got, id)
	}
	return buffer[:n]
}
