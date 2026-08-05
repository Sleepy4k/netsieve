package dns

import (
	"encoding/binary"
	"testing"
	"time"

	"netsieve/internal/blocklist"
)

// buildTestResponse assembles a response for domain with one A record so cache
// behaviour can be exercised without a network.
func buildTestResponse(t *testing.T, id uint16, domain string, ttl uint32, rcode int, answers int) []byte {
	t.Helper()
	request, _, err := buildQuery(id, domain, typeA)
	if err != nil {
		t.Fatalf("buildQuery: %v", err)
	}
	var answer []byte
	if answers > 0 {
		answer = append(answer, 0xc0, 0x0c)
		answer = binary.BigEndian.AppendUint16(answer, typeA)
		answer = binary.BigEndian.AppendUint16(answer, classIN)
		answer = binary.BigEndian.AppendUint32(answer, ttl)
		answer = binary.BigEndian.AppendUint16(answer, 4)
		answer = append(answer, 93, 184, 216, 34)
	}
	return buildSyntheticResponse(request, rcode, answer, uint16(answers))
}

func testRequest(t *testing.T, id uint16, domain string) ([]byte, dnsQuestion) {
	t.Helper()
	request, question, err := buildQuery(id, domain, typeA)
	if err != nil {
		t.Fatalf("buildQuery: %v", err)
	}
	return request, question
}

func TestCacheServesStoredResponseWithTheRequestersIDAndRemainingTTL(t *testing.T) {
	cache := newCache(8)
	stored := buildTestResponse(t, 0x1234, "example.com", 300, rcodeNoError, 1)
	request, question := testRequest(t, 0x1234, "example.com")
	key, ok := keyFor(request, question)
	if !ok {
		t.Fatal("keyFor rejected a valid question")
	}

	base := time.Unix(1_700_000_000, 0)
	cache.put(key, stored, base)

	// A different client asks the same question ten seconds later.
	laterRequest, _ := testRequest(t, 0xbeef, "example.com")
	response, hit := cache.get(key, laterRequest, base.Add(10*time.Second))
	if !hit {
		t.Fatal("a live entry was not served from cache")
	}
	if id := binary.BigEndian.Uint16(response[0:2]); id != 0xbeef {
		t.Fatalf("transaction ID = %#04x, want the requester's %#04x", id, 0xbeef)
	}
	records, err := parseRecords(response)
	if err != nil {
		t.Fatalf("parseRecords: %v", err)
	}
	if records.minimumTTL != 290 {
		t.Fatalf("served TTL = %d, want 290 after ten seconds", records.minimumTTL)
	}
	// The stored copy must not have been mutated by serving it.
	if original, _ := parseRecords(stored); original.minimumTTL != 300 {
		t.Fatalf("stored TTL = %d, want the entry left intact", original.minimumTTL)
	}
}

func TestCacheExpiresEntriesAtTheirTTL(t *testing.T) {
	cache := newCache(8)
	request, question := testRequest(t, 1, "example.com")
	key, _ := keyFor(request, question)
	base := time.Unix(1_700_000_000, 0)
	cache.put(key, buildTestResponse(t, 1, "example.com", 5, rcodeNoError, 1), base)

	if _, hit := cache.get(key, request, base.Add(4*time.Second)); !hit {
		t.Fatal("entry expired before its TTL")
	}
	if _, hit := cache.get(key, request, base.Add(6*time.Second)); hit {
		t.Fatal("entry served after its TTL")
	}
}

// A zero TTL is the authority saying "do not cache this".
func TestCacheRefusesUncacheableResponses(t *testing.T) {
	cache := newCache(8)
	request, question := testRequest(t, 1, "example.com")
	key, _ := keyFor(request, question)
	now := time.Unix(1_700_000_000, 0)

	cache.put(key, buildTestResponse(t, 1, "example.com", 0, rcodeNoError, 1), now)
	if _, hit := cache.get(key, request, now); hit {
		t.Fatal("a zero-TTL response was cached")
	}

	// A truncated response must not be cached: the client will retry over TCP
	// and must not be handed the same truncated answer.
	truncated := buildTestResponse(t, 1, "example.com", 300, rcodeNoError, 1)
	binary.BigEndian.PutUint16(truncated[2:4], binary.BigEndian.Uint16(truncated[2:4])|flagTruncated)
	cache.put(key, truncated, now)
	if _, hit := cache.get(key, request, now); hit {
		t.Fatal("a truncated response was cached")
	}

	// A negative answer without an SOA has no defined lifetime.
	cache.put(key, buildTestResponse(t, 1, "example.com", 0, rcodeNXDomain, 0), now)
	if _, hit := cache.get(key, request, now); hit {
		t.Fatal("a negative answer without an SOA was cached")
	}
}

func TestCacheEvictsLeastRecentlyUsedEntries(t *testing.T) {
	cache := newCache(2)
	now := time.Unix(1_700_000_000, 0)
	keys := make([]cacheKey, 0, 3)
	requests := make([][]byte, 0, 3)
	for index, domain := range []string{"one.example", "two.example", "three.example"} {
		request, question := testRequest(t, uint16(index+1), domain)
		key, _ := keyFor(request, question)
		keys = append(keys, key)
		requests = append(requests, request)
		cache.put(key, buildTestResponse(t, uint16(index+1), domain, 300, rcodeNoError, 1), now)
	}
	if _, hit := cache.get(keys[0], requests[0], now); hit {
		t.Fatal("the oldest entry was not evicted at capacity")
	}
	if _, hit := cache.get(keys[2], requests[2], now); !hit {
		t.Fatal("the newest entry was evicted")
	}
	if stats := cache.stats(); stats.Entries != 2 || stats.Capacity != 2 {
		t.Fatalf("stats = %+v, want two entries at capacity two", stats)
	}
}

// Responses differ with the DNSSEC OK bit, so serving one to a client that
// asked for the other would be wrong.
func TestCacheKeySeparatesDNSSECRequests(t *testing.T) {
	plain, question := testRequest(t, 1, "example.com")
	plainKey, _ := keyFor(plain, question)

	withOPT := append([]byte(nil), plain...)
	binary.BigEndian.PutUint16(withOPT[10:12], 1) // one additional record
	withOPT = append(withOPT, 0)                  // root owner name
	withOPT = binary.BigEndian.AppendUint16(withOPT, typeOPT)
	withOPT = binary.BigEndian.AppendUint16(withOPT, 4096) // payload size
	withOPT = binary.BigEndian.AppendUint32(withOPT, dnssecOKBit)
	withOPT = binary.BigEndian.AppendUint16(withOPT, 0)

	dnssecKey, ok := keyFor(withOPT, question)
	if !ok {
		t.Fatal("keyFor rejected an EDNS0 request")
	}
	if !dnssecKey.dnssecOK || plainKey.dnssecOK {
		t.Fatalf("DO bit not reflected in the key: plain=%v dnssec=%v", plainKey.dnssecOK, dnssecKey.dnssecOK)
	}
	if plainKey == dnssecKey {
		t.Fatal("requests with and without the DO bit share a cache key")
	}
	if size := requestUDPPayloadSize(withOPT); size != 4096 {
		t.Fatalf("advertised UDP payload size = %d, want 4096", size)
	}
	if size := requestUDPPayloadSize(plain); size != 512 {
		t.Fatalf("payload size without EDNS0 = %d, want 512", size)
	}
}

func TestBuildBlockedResponsePerMode(t *testing.T) {
	request, _, err := buildQuery(0x2222, "ads.example.com", typeA)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[blocklist.Mode]struct {
		rcode   int
		answers uint16
	}{
		blocklist.ModeNXDomain: {rcode: rcodeNXDomain, answers: 0},
		blocklist.ModeRefused:  {rcode: rcodeRefused, answers: 0},
		blocklist.ModeZeroIP:   {rcode: rcodeNoError, answers: 1},
	}
	for mode, want := range cases {
		response := buildBlockedResponse(request, mode, typeA)
		if len(response) < dnsHeaderSize {
			t.Fatalf("%s: response too short", mode)
		}
		if got := int(binary.BigEndian.Uint16(response[2:4]) & 0x000f); got != want.rcode {
			t.Fatalf("%s: rcode = %d, want %d", mode, got, want.rcode)
		}
		if got := binary.BigEndian.Uint16(response[6:8]); got != want.answers {
			t.Fatalf("%s: answers = %d, want %d", mode, got, want.answers)
		}
		if got := binary.BigEndian.Uint16(response[4:6]); got != 1 {
			t.Fatalf("%s: question count = %d, want the question echoed", mode, got)
		}
		if _, err := validateDNSResponse(request, response); err != nil {
			t.Fatalf("%s: response failed validation: %v", mode, err)
		}
	}

	// ModeZeroIP has no address for a non-address question, so the correct
	// answer is an empty NOERROR rather than a fabricated record.
	response := buildBlockedResponse(request, blocklist.ModeZeroIP, 16 /* TXT */)
	if got := binary.BigEndian.Uint16(response[6:8]); got != 0 {
		t.Fatalf("TXT answers = %d, want none", got)
	}
}

// A response larger than the client's buffer must come back empty with TC set,
// which is how a client is told to retry over TCP. Sending it oversized leaves
// the client waiting for a reply its stack may drop.
func TestTruncateForUDPSetsTheTruncatedBit(t *testing.T) {
	request, _, err := buildQuery(7, "example.com", typeA)
	if err != nil {
		t.Fatal(err)
	}
	small := buildTestResponse(t, 7, "example.com", 300, rcodeNoError, 1)
	if got := truncateForUDP(request, small); len(got) != len(small) {
		t.Fatalf("a response within the limit was altered")
	}

	oversized := append(append([]byte(nil), small...), make([]byte, 700)...)
	truncated := truncateForUDP(request, oversized)
	if len(truncated) > 512 {
		t.Fatalf("truncated response is %d bytes, want it within the 512-byte limit", len(truncated))
	}
	if binary.BigEndian.Uint16(truncated[2:4])&flagTruncated == 0 {
		t.Fatal("TC bit was not set on a truncated response")
	}
	if got := binary.BigEndian.Uint16(truncated[4:6]); got != 1 {
		t.Fatalf("question count = %d, want the question echoed so the client can match it", got)
	}
}

func TestParseListenAddresses(t *testing.T) {
	addresses, err := parseListenAddresses(" 127.0.0.1:53 , [::1]:53 ,, 127.0.0.1:53 ")
	if err != nil {
		t.Fatalf("parseListenAddresses: %v", err)
	}
	if len(addresses) != 2 || addresses[0] != "127.0.0.1:53" || addresses[1] != "[::1]:53" {
		t.Fatalf("addresses = %v, want the pair de-duplicated in order", addresses)
	}
	if _, err := parseListenAddresses(""); err == nil {
		t.Fatal("an empty specification was accepted")
	}
	if _, err := parseListenAddresses("127.0.0.1"); err == nil {
		t.Fatal("an address without a port was accepted")
	}
}

func TestNormalizeBootstrapServers(t *testing.T) {
	got := NormalizeServers([]string{" 1.1.1.1 ", "9.9.9.9:5353", "1.1.1.1:53", "not-an-ip", ""})
	want := []string{"1.1.1.1:53", "9.9.9.9:5353"}
	if len(got) != len(want) {
		t.Fatalf("servers = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("servers = %v, want %v", got, want)
		}
	}
	// A hostname would need DNS to resolve, which is what the bootstrap
	// resolver stands in for, so it cannot be accepted here.
	if resolver := NewBootstrapResolver([]string{"dns.example.com"}); resolver != nil {
		t.Fatal("a hostname was accepted as a bootstrap server")
	}
	if resolver := NewBootstrapResolver([]string{"1.1.1.1"}); resolver == nil {
		t.Fatal("a valid bootstrap server produced no resolver")
	}
}
