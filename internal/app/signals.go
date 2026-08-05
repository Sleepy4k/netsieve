package app

import (
	"os"
	"os/signal"
	"sync"
	"syscall"

	"netsieve/internal/ui"

	tea "github.com/charmbracelet/bubbletea"
)

// messageTarget receives translated signals. *tea.Program satisfies it.
type messageTarget interface {
	Send(tea.Msg)
}

// signalRelay translates operating-system signals into terminal messages so the
// UI can restore system DNS before the process exits.
type signalRelay struct {
	signals chan os.Signal
	done    chan struct{}
	stop    sync.Once
}

// startSignalRelay begins forwarding interrupt and termination signals. On
// Windows SIGTERM is never delivered, so only the interrupt path is exercised
// there; both paths reach the same safe-shutdown code.
func startSignalRelay(target messageTarget) *signalRelay {
	relay := &signalRelay{
		signals: make(chan os.Signal, 2),
		done:    make(chan struct{}),
	}
	signal.Notify(relay.signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		defer close(relay.done)
		for received := range relay.signals {
			if received == syscall.SIGTERM {
				target.Send(ui.TerminateMsg{})
				continue
			}
			target.Send(ui.InterruptMsg{})
		}
	}()
	return relay
}

// Stop detaches from the signal package and waits for the forwarding goroutine.
// It is idempotent, so the normal return path and the deferred guard can both
// call it. signal.Stop happens before the close, which is what makes closing the
// channel safe: the runtime can no longer send to it.
func (relay *signalRelay) Stop() {
	if relay == nil {
		return
	}
	relay.stop.Do(func() {
		signal.Stop(relay.signals)
		close(relay.signals)
	})
	<-relay.done
}
