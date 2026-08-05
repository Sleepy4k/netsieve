package app

import (
	"os"
	"os/signal"
	"sync"
	"syscall"

	"netsieve/internal/ui"

	tea "github.com/charmbracelet/bubbletea"
)

// Exit codes used when the terminal UI never came up. They follow the shell
// convention of 128 plus the signal number.
const (
	exitInterrupted = 130
	exitTerminated  = 143
)

// messageTarget receives translated signals. *tea.Program satisfies it.
type messageTarget interface {
	Send(tea.Msg)
}

// signalRelay translates operating-system signals into terminal messages so the
// UI can restore system DNS before the process exits.
//
// Capturing starts before the controller is built, because startup is not
// instant — terminal capability probing, endpoint resolution, and blocklist
// loading all happen first — and an interrupt in that window would otherwise
// kill the process outright.
type signalRelay struct {
	signals  chan os.Signal
	attached chan messageTarget
	done     chan struct{}
	stop     sync.Once
}

// startSignalRelay begins capturing interrupt and termination signals. On
// Windows SIGTERM is never delivered, so only the interrupt path is exercised
// there; both reach the same safe-shutdown code.
func startSignalRelay() *signalRelay {
	relay := &signalRelay{
		signals:  make(chan os.Signal, 4),
		attached: make(chan messageTarget, 1),
		done:     make(chan struct{}),
	}
	signal.Notify(relay.signals, os.Interrupt, syscall.SIGTERM)
	go relay.run()
	return relay
}

// Attach hands the relay the program that will receive signals from now on. Any
// signal received during startup is replayed, so an interrupt pressed while the
// UI was still loading is not lost.
func (relay *signalRelay) Attach(target messageTarget) {
	if relay == nil || target == nil {
		return
	}
	relay.attached <- target
}

func (relay *signalRelay) run() {
	defer close(relay.done)

	var target messageTarget
	var buffered []os.Signal
	for {
		select {
		case attached, ok := <-relay.attached:
			if !ok {
				return
			}
			target = attached
			// Sending blocks until the program starts reading, which it does
			// immediately after attaching, so this only ever pauses this
			// goroutine.
			for _, received := range buffered {
				send(target, received)
			}
			buffered = nil

		case received, ok := <-relay.signals:
			if !ok {
				return
			}
			if target != nil {
				send(target, received)
				continue
			}
			buffered = append(buffered, received)
			if len(buffered) >= 2 {
				// The UI never came up and the user has asked twice. Nothing
				// has been committed to the system yet, and anything a startup
				// restore left half-done is recorded in the recovery journal
				// for the next launch, so exiting here is safe.
				exitDuringStartup(received)
			}
		}
	}
}

func send(target messageTarget, received os.Signal) {
	if received == syscall.SIGTERM {
		target.Send(ui.TerminateMsg{})
		return
	}
	target.Send(ui.InterruptMsg{})
}

func exitDuringStartup(received os.Signal) {
	if received == syscall.SIGTERM {
		os.Exit(exitTerminated)
	}
	os.Exit(exitInterrupted)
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
		close(relay.attached)
	})
	<-relay.done
}
