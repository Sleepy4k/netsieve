package app

import (
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"netsieve/internal/ui"

	tea "github.com/charmbracelet/bubbletea"
)

type recordingTarget struct {
	mu       sync.Mutex
	received []tea.Msg
	delivery chan struct{}
}

func newRecordingTarget() *recordingTarget {
	return &recordingTarget{delivery: make(chan struct{}, 8)}
}

func (target *recordingTarget) Send(message tea.Msg) {
	target.mu.Lock()
	target.received = append(target.received, message)
	target.mu.Unlock()
	target.delivery <- struct{}{}
}

func (target *recordingTarget) messages() []tea.Msg {
	target.mu.Lock()
	defer target.mu.Unlock()
	return append([]tea.Msg(nil), target.received...)
}

func (target *recordingTarget) awaitDelivery(t *testing.T, count int) {
	t.Helper()
	for range count {
		select {
		case <-target.delivery:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for a signal to be delivered")
		}
	}
}

func TestSignalRelayTranslatesSignals(t *testing.T) {
	relay := startSignalRelay()
	t.Cleanup(relay.Stop)
	target := newRecordingTarget()
	relay.Attach(target)

	relay.signals <- syscall.SIGTERM
	relay.signals <- os.Interrupt
	target.awaitDelivery(t, 2)

	messages := target.messages()
	if len(messages) != 2 {
		t.Fatalf("messages = %#v", messages)
	}
	if _, ok := messages[0].(ui.TerminateMsg); !ok {
		t.Fatalf("SIGTERM produced %T, want ui.TerminateMsg", messages[0])
	}
	if _, ok := messages[1].(ui.InterruptMsg); !ok {
		t.Fatalf("interrupt produced %T, want ui.InterruptMsg", messages[1])
	}
}

// Startup is not instant — terminal probing, endpoint resolution, and blocklist
// loading all precede the first frame — so an interrupt in that window must
// reach the safe-shutdown path once the UI appears rather than being lost.
func TestSignalRelayReplaysSignalsReceivedBeforeAttach(t *testing.T) {
	relay := startSignalRelay()
	t.Cleanup(relay.Stop)

	relay.signals <- os.Interrupt
	// Give the relay a moment to buffer it before a target exists.
	time.Sleep(50 * time.Millisecond)

	target := newRecordingTarget()
	relay.Attach(target)
	target.awaitDelivery(t, 1)

	messages := target.messages()
	if len(messages) != 1 {
		t.Fatalf("messages = %#v, want the buffered interrupt replayed", messages)
	}
	if _, ok := messages[0].(ui.InterruptMsg); !ok {
		t.Fatalf("replayed message is %T, want ui.InterruptMsg", messages[0])
	}
}

// Stop is called from both the normal return path and the deferred guard.
func TestSignalRelayStopIsIdempotent(t *testing.T) {
	relay := startSignalRelay()
	relay.Attach(newRecordingTarget())
	relay.Stop()
	relay.Stop()

	var nilRelay *signalRelay
	nilRelay.Stop()
	nilRelay.Attach(newRecordingTarget())
}
