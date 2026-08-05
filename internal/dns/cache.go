package dns

import (
	"container/list"
	"encoding/binary"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"netsieve/internal/config"
)

// cacheKey identifies a cacheable exchange. The DNSSEC OK bit is part of the
// key because a resolver returns different records with and without it, and
// serving one to a client that asked for the other would be wrong.
type cacheKey struct {
	name     string
	qtype    uint16
	class    uint16
	dnssecOK bool
}

type cacheEntry struct {
	key      cacheKey
	response []byte
	ttls     []recordTTL
	storedAt time.Time
	expires  time.Time
}

// cache is a bounded in-memory response cache. Like the query log, it is never
// written to disk: NetSieve keeps query data in process memory only.
type cache struct {
	mu       sync.Mutex
	entries  map[cacheKey]*list.Element
	order    *list.List
	capacity int

	hits      atomic.Uint64
	misses    atomic.Uint64
	evictions atomic.Uint64
}

func newCache(capacity int) *cache {
	if capacity <= 0 {
		return nil
	}
	return &cache{
		entries:  make(map[cacheKey]*list.Element, capacity),
		order:    list.New(),
		capacity: capacity,
	}
}

// keyFor derives the cache key from a request. It reports false when the
// request has no usable question.
func keyFor(request []byte, question dnsQuestion) (cacheKey, bool) {
	name := strings.ToLower(strings.TrimSuffix(question.name, "."))
	if name == "" {
		return cacheKey{}, false
	}
	return cacheKey{
		name:     name,
		qtype:    question.type_,
		class:    question.class,
		dnssecOK: requestDNSSECOK(request),
	}, true
}

// get returns a copy of the cached response with the requester's transaction ID
// and TTLs decremented by the time the entry has been held. Returning the
// stored TTL verbatim would let a client cache a record far past its lifetime.
func (c *cache) get(key cacheKey, request []byte, now time.Time) ([]byte, bool) {
	if c == nil || len(request) < dnsHeaderSize {
		return nil, false
	}
	c.mu.Lock()
	element, found := c.entries[key]
	if !found {
		c.mu.Unlock()
		c.misses.Add(1)
		return nil, false
	}
	entry, _ := element.Value.(*cacheEntry)
	if entry == nil || !now.Before(entry.expires) {
		c.removeElement(element)
		c.mu.Unlock()
		c.misses.Add(1)
		return nil, false
	}
	c.order.MoveToFront(element)
	response := append([]byte(nil), entry.response...)
	ttls := entry.ttls
	elapsed := uint32(now.Sub(entry.storedAt) / time.Second)
	c.mu.Unlock()

	binary.BigEndian.PutUint16(response[0:2], binary.BigEndian.Uint16(request[0:2]))
	applyRemainingTTL(response, ttls, elapsed)
	c.hits.Add(1)
	return response, true
}

// put stores a response when it is safe and useful to reuse.
//
// Truncated responses are never stored: the client will retry over TCP and must
// not be handed the same truncated answer. A zero minimum TTL means the
// authority asked for no caching. Negative answers use the SOA MINIMUM from the
// authority section, which is what RFC 2308 defines the lifetime to be.
func (c *cache) put(key cacheKey, response []byte, now time.Time) {
	if c == nil || len(response) < dnsHeaderSize {
		return
	}
	records, err := parseRecords(response)
	if err != nil || records.truncated {
		return
	}

	rcode := int(binary.BigEndian.Uint16(response[2:4]) & 0x000f)
	lifetime := records.minimumTTL
	if rcode != rcodeNoError || records.answers == 0 {
		lifetime = min(records.soaMinimum, uint32(config.MaxNegativeCacheTTL/time.Second))
	}
	if lifetime == 0 {
		return
	}
	lifetime = min(lifetime, uint32(config.MaxCacheTTL/time.Second))

	entry := &cacheEntry{
		key:      key,
		response: append([]byte(nil), response...),
		ttls:     append([]recordTTL(nil), records.ttls...),
		storedAt: now,
		expires:  now.Add(time.Duration(lifetime) * time.Second),
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, found := c.entries[key]; found {
		existing.Value = entry
		c.order.MoveToFront(existing)
		return
	}
	c.entries[key] = c.order.PushFront(entry)
	for c.order.Len() > c.capacity {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.removeElement(oldest)
		c.evictions.Add(1)
	}
}

// removeElement must be called with the mutex held.
func (c *cache) removeElement(element *list.Element) {
	if entry, ok := element.Value.(*cacheEntry); ok {
		delete(c.entries, entry.key)
	}
	c.order.Remove(element)
}

// reset discards every entry, used when the upstream changes and previous
// answers can no longer be attributed to it.
func (c *cache) reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[cacheKey]*list.Element, c.capacity)
	c.order.Init()
}

// CacheStats reports cache effectiveness for the status report.
type CacheStats struct {
	Enabled   bool
	Entries   int
	Capacity  int
	Hits      uint64
	Misses    uint64
	Evictions uint64
}

func (c *cache) stats() CacheStats {
	if c == nil {
		return CacheStats{}
	}
	c.mu.Lock()
	entries := c.order.Len()
	c.mu.Unlock()
	return CacheStats{
		Enabled:   true,
		Entries:   entries,
		Capacity:  c.capacity,
		Hits:      c.hits.Load(),
		Misses:    c.misses.Load(),
		Evictions: c.evictions.Load(),
	}
}

// applyRemainingTTL rewrites every record TTL to the time the entry has left.
// A record whose lifetime has already elapsed is served with 1 second rather
// than 0, so clients treat it as usable-but-expiring instead of uncacheable.
func applyRemainingTTL(response []byte, ttls []recordTTL, elapsed uint32) {
	for _, record := range ttls {
		if record.offset+4 > len(response) {
			continue
		}
		remaining := uint32(1)
		if record.ttl > elapsed {
			remaining = record.ttl - elapsed
		}
		binary.BigEndian.PutUint32(response[record.offset:record.offset+4], remaining)
	}
}
