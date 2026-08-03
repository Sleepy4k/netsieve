// Package ui implements Netsieve's Bubble Tea terminal interface.
package ui

import (
	"context"
	"time"

	"netsieve/internal/config"
	"netsieve/internal/dns"
	"netsieve/internal/proxy"
	"netsieve/internal/storage"

	tea "github.com/charmbracelet/bubbletea"
)

// InterruptMsg asks the UI to confirm an interactive Ctrl+C exit.
type InterruptMsg struct{}

// TerminateMsg requests a safe, non-interactive SIGTERM shutdown.
type TerminateMsg struct{}

// Controller is the application surface consumed by the terminal model.
type Controller interface {
	Connect(context.Context) error
	Disconnect(context.Context) error
	Shutdown(context.Context) error
	RefreshLatency(context.Context) error
	ApplySettings(context.Context, storage.Settings) error
	Snapshot() proxy.Snapshot
	Events() <-chan dns.QueryEvent
	Errors() <-chan error
}

type mode uint8

const (
	modeHome mode = iota
	modeCommand
	modeSettings
	modeConfirmExit
)

type textBuffer struct {
	runes  []rune
	cursor int
}

func newTextBuffer(value string) textBuffer {
	runes := []rune(value)
	return textBuffer{runes: runes, cursor: len(runes)}
}

func (buffer *textBuffer) insert(runes ...rune) {
	if len(runes) == 0 {
		return
	}
	left := append([]rune(nil), buffer.runes[:buffer.cursor]...)
	left = append(left, runes...)
	buffer.runes = append(left, buffer.runes[buffer.cursor:]...)
	buffer.cursor += len(runes)
}

func (buffer *textBuffer) backspace() {
	if buffer.cursor == 0 {
		return
	}
	buffer.runes = append(buffer.runes[:buffer.cursor-1], buffer.runes[buffer.cursor:]...)
	buffer.cursor--
}

func (buffer *textBuffer) delete() {
	if buffer.cursor >= len(buffer.runes) {
		return
	}
	buffer.runes = append(buffer.runes[:buffer.cursor], buffer.runes[buffer.cursor+1:]...)
}

func (buffer *textBuffer) move(delta int) {
	buffer.cursor += delta
	if buffer.cursor < 0 {
		buffer.cursor = 0
	}
	if buffer.cursor > len(buffer.runes) {
		buffer.cursor = len(buffer.runes)
	}
}

func (buffer textBuffer) String() string { return string(buffer.runes) }

type settingsForm struct {
	fields [4]textBuffer
	active int
}

type commandOption struct {
	name        string
	description string
}

var commandOptions = []commandOption{
	{name: "/connect", description: "Start proxy and route system DNS"},
	{name: "/disconnect", description: "Stop proxy and restore default DNS"},
	{name: "/settings", description: "Edit persistent endpoint and latency settings"},
	{name: "/refresh", description: "Measure the configured API endpoint now"},
	{name: "/status", description: "Refresh controller status"},
	{name: "/clear", description: "Clear the in-memory query log"},
	{name: "/help", description: "Show command reference"},
	{name: "/quit", description: "Restore DNS and exit immediately"},
}

func newSettingsForm(value storage.Settings) settingsForm {
	value = value.Normalized()
	return settingsForm{fields: [4]textBuffer{
		newTextBuffer(value.DoHURL),
		newTextBuffer(value.LatencyInterval.String()),
		newTextBuffer(value.LatencyCheckDomain),
		newTextBuffer(value.LatencyCheckPath),
	}}
}

// Model is the complete terminal state. Query logs intentionally live only in
// this process and are never persisted.
type Model struct {
	controller Controller
	snapshot   proxy.Snapshot

	width      int
	height     int
	mode       mode
	returnMode mode

	logs       []dns.QueryEvent
	selected   int
	followTail bool

	command    textBuffer
	suggestion int
	settings   settingsForm
	helpOpen   bool

	busy             bool
	checking         bool
	operation        string
	status           string
	err              error
	quitOnDone       bool
	pendingTerminate bool

	latencyGeneration uint64
}

// NewModel returns a model ready for tea.NewProgram.
func NewModel(controller Controller) *Model {
	snapshot := controller.Snapshot()
	return &Model{
		controller:        controller,
		snapshot:          snapshot,
		mode:              modeHome,
		selected:          -1,
		followTail:        true,
		status:            "Ready. Type / to open the command input.",
		latencyGeneration: 1,
	}
}

// Init subscribes to controller streams and starts the configured health timer.
func (model *Model) Init() tea.Cmd {
	commands := []tea.Cmd{
		waitForQuery(model.controller.Events()),
		waitForControllerError(model.controller.Errors()),
		snapshotTimer(),
	}
	if model.snapshot.Settings.LatencyInterval > 0 {
		commands = append(commands, latencyTimer(
			model.snapshot.Settings.LatencyInterval,
			model.latencyGeneration,
		))
	}
	return tea.Batch(commands...)
}

type queryMsg dns.QueryEvent
type queryStreamClosedMsg struct{}
type controllerErrorMsg struct{ err error }
type controllerErrorStreamClosedMsg struct{}
type latencyTickMsg struct{ generation uint64 }
type snapshotTickMsg struct{}
type operationDoneMsg struct {
	name       string
	err        error
	snapshot   proxy.Snapshot
	quit       bool
	generation uint64
}

func waitForQuery(events <-chan dns.QueryEvent) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-events
		if !ok {
			return queryStreamClosedMsg{}
		}
		return queryMsg(event)
	}
}

func waitForControllerError(failures <-chan error) tea.Cmd {
	return func() tea.Msg {
		err, ok := <-failures
		if !ok {
			return controllerErrorStreamClosedMsg{}
		}
		return controllerErrorMsg{err: err}
	}
}

func latencyTimer(interval time.Duration, generation uint64) tea.Cmd {
	return tea.Tick(interval, func(time.Time) tea.Msg {
		return latencyTickMsg{generation: generation}
	})
}

func snapshotTimer() tea.Cmd {
	return tea.Tick(config.UIRefreshInterval, func(time.Time) tea.Msg {
		return snapshotTickMsg{}
	})
}

func runOperation(
	controller Controller,
	name string,
	quit bool,
	generation uint64,
	operation func(context.Context) error,
) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
		defer cancel()
		err := operation(ctx)
		return operationDoneMsg{
			name:       name,
			err:        err,
			snapshot:   controller.Snapshot(),
			quit:       quit,
			generation: generation,
		}
	}
}
