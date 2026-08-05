package dns

import (
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"syscall"
	"testing"
)

// stubNetError reports Temporary() == false the way *net.OpError does, which is
// exactly the case the old deprecated-API check got wrong.
type stubNetError struct{ timeout bool }

func (stubNetError) Error() string     { return "stub network error" }
func (err stubNetError) Timeout() bool { return err.timeout }
func (stubNetError) Temporary() bool   { return false }

// net.Error.Temporary is deprecated and reports false for the *net.OpError
// values a UDP read returns, so relying on it turned one bad datagram into a
// listener shutdown that left the host without DNS.
func TestIsRecoverableReadError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "interrupted syscall", err: fmt.Errorf("read udp: %w", syscall.EINTR), want: true},
		{name: "would block", err: fmt.Errorf("read udp: %w", syscall.EAGAIN), want: true},
		{name: "icmp port unreachable", err: fmt.Errorf("read udp: %w", syscall.ECONNREFUSED), want: true},
		{name: "oversized datagram", err: fmt.Errorf("read udp: %w", syscall.EMSGSIZE), want: true},
		{name: "no buffer space", err: fmt.Errorf("read udp: %w", syscall.ENOBUFS), want: true},
		{name: "deadline", err: os.ErrDeadlineExceeded, want: true},
		{name: "net timeout", err: net.Error(stubNetError{timeout: true}), want: true},
		{name: "net non-timeout", err: net.Error(stubNetError{}), want: false},
		{name: "closed socket", err: net.ErrClosed, want: false},
		{name: "unrelated", err: errors.New("boom"), want: false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := isRecoverableReadError(test.err); got != test.want {
				t.Fatalf("isRecoverableReadError(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}

// The dialer used to compute its starting index with int(uint32), which wraps
// negative past 2^31 on 32-bit architectures and panics on the slice index.
func TestUpstreamIndexStaysInRange(t *testing.T) {
	counters := []uint32{0, 1, 7, 1 << 30, 1 << 31, math.MaxUint32}
	for _, addresses := range []int{1, 2, 3, 5} {
		for _, counter := range counters {
			index := upstreamIndex(counter, addresses)
			if index < 0 || index >= addresses {
				t.Fatalf("upstreamIndex(%d, %d) = %d, outside [0,%d)", counter, addresses, index, addresses)
			}
		}
	}
	if got := upstreamIndex(9, 0); got != 0 {
		t.Fatalf("upstreamIndex with no addresses = %d, want 0", got)
	}
}

// Successive counters must visit every upstream so a failing address cannot
// monopolize the rotation.
func TestUpstreamIndexRotates(t *testing.T) {
	const addresses = 3
	seen := map[int]bool{}
	for counter := uint32(0); counter < addresses; counter++ {
		seen[upstreamIndex(counter, addresses)] = true
	}
	if len(seen) != addresses {
		t.Fatalf("rotation visited %d of %d addresses", len(seen), addresses)
	}
}
