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
}

// Stats contains a race-free snapshot of proxy counters. Completion counters
// are mutually exclusive: each received query ends as succeeded, failed, or
// dropped.
type Stats struct {
	Received  uint64
	Succeeded uint64
	Failed    uint64
	Dropped   uint64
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
