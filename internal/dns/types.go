// Package dns implements Netsieve's local DNS-over-HTTPS proxy.
package dns

import (
	"net"
	"time"
)

// QueryStatus describes the latest state of a query event.
type QueryStatus string

const (
	QueryPending QueryStatus = "pending"
	QuerySuccess QueryStatus = "success"
	QueryError   QueryStatus = "error"
	QueryDropped QueryStatus = "dropped"
	// QueryBlocked means a local rule answered the query. It is distinct from
	// an upstream filter's NXDOMAIN so the report can separate the two.
	QueryBlocked QueryStatus = "blocked"
)

// QueryEvent is an immutable snapshot of one query's state. A query normally
// emits one pending event followed by one completion event with the same ID.
type QueryEvent struct {
	ID           uint64
	Time         time.Time
	Domain       string
	Type         string
	Client       string
	Status       QueryStatus
	Duration     time.Duration
	Error        string
	RequestSize  int
	ResponseSize int
	RCode        *int
	// Rule and RuleSource are set when a local blocklist rule answered the
	// query, so a surprising block can be traced back to the entry and the list
	// that caused it.
	Rule       string
	RuleSource string
	// Cached reports that the answer came from the response cache.
	Cached bool
}

// Outcome is the display classification of a query.
type Outcome string

const (
	OutcomePending Outcome = "PENDING"
	OutcomePassed  Outcome = "PASSED"
	OutcomeBlocked Outcome = "BLOCKED"
	OutcomeDropped Outcome = "DROPPED"
	OutcomeError   Outcome = "ERROR"
)

// Outcome classifies a query for display and usage accounting. It lives beside
// the event rather than in the view because the report totals and the rendered
// log must agree on what counts as blocked.
//
// An upstream filter such as Pi-hole signals a block through NXDOMAIN or
// REFUSED rather than through a distinct status, so a successful exchange with
// either response code is reported as blocked.
func (event QueryEvent) Outcome() Outcome {
	switch event.Status {
	case QueryBlocked:
		return OutcomeBlocked
	case QuerySuccess:
		if event.RCode != nil && (*event.RCode == rcodeNXDomain || *event.RCode == rcodeRefused) {
			return OutcomeBlocked
		}
		return OutcomePassed
	case QueryPending:
		return OutcomePending
	case QueryDropped:
		return OutcomeDropped
	default:
		return OutcomeError
	}
}

// Stats contains a race-free snapshot of proxy counters. Completion counters
// are mutually exclusive: each received query ends as succeeded, blocked,
// failed, or dropped.
type Stats struct {
	Received  uint64
	Succeeded uint64
	Blocked   uint64
	Failed    uint64
	Dropped   uint64
	Cache     CacheStats
}

// Addr returns a defensive copy of address. It is kept here to make it hard
// for callers to accidentally retain and mutate an internal listener value.
func copyUDPAddr(address *net.UDPAddr) *net.UDPAddr {
	if address == nil {
		return nil
	}
	copyAddress := *address
	copyAddress.IP = append(net.IP(nil), address.IP...)
	return &copyAddress
}
