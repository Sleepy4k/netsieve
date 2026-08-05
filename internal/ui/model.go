// Package ui implements Netsieve's Bubble Tea terminal interface.
package ui

import (
	"context"
	"fmt"
	"strings"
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
	modeStatus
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

// settingsField describes one editable row of the settings form. Keeping the
// label, the value it is seeded with, and the way it is applied in a single
// entry means adding a setting is one addition here rather than four parallel
// edits across the model, the view, and the validator.
type settingsField struct {
	label string
	read  func(storage.Settings) string
	apply func(*storage.Settings, string) error
}

var settingsFields = []settingsField{
	{
		label: "DoH endpoint",
		read:  func(settings storage.Settings) string { return settings.DoHURL },
		apply: func(settings *storage.Settings, value string) error {
			settings.DoHURL = value
			return nil
		},
	},
	{
		label: "Latency interval",
		read:  func(settings storage.Settings) string { return settings.LatencyInterval.String() },
		apply: func(settings *storage.Settings, value string) error {
			interval, err := time.ParseDuration(value)
			if err != nil {
				return fmt.Errorf("latency interval: %w", err)
			}
			settings.LatencyInterval = interval
			return nil
		},
	},
	{
		label: "Latency-check domain",
		read:  func(settings storage.Settings) string { return settings.LatencyCheckDomain },
		apply: func(settings *storage.Settings, value string) error {
			settings.LatencyCheckDomain = value
			return nil
		},
	},
	{
		label: "Latency API path",
		read:  func(settings storage.Settings) string { return settings.LatencyCheckPath },
		apply: func(settings *storage.Settings, value string) error {
			settings.LatencyCheckPath = value
			return nil
		},
	},
}

type settingsForm struct {
	values []textBuffer
	active int
}

// field returns the buffer under the cursor, or nil when no form is open.
func (form *settingsForm) field() *textBuffer {
	if form.active < 0 || form.active >= len(form.values) {
		return nil
	}
	return &form.values[form.active]
}

func (form *settingsForm) moveField(delta int) {
	if len(form.values) == 0 {
		return
	}
	form.active = (form.active + delta + len(form.values)) % len(form.values)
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
	{name: "/status", description: "Open live usage charts and runtime details"},
	{name: "/clear", description: "Reset logs, reports, messages, and usage totals"},
	{name: "/help", description: "Show command reference"},
	{name: "/quit", description: "Restore DNS and exit immediately"},
}

func newSettingsForm(value storage.Settings) settingsForm {
	value = value.Normalized()
	values := make([]textBuffer, len(settingsFields))
	for index, field := range settingsFields {
		values[index] = newTextBuffer(field.read(value))
	}
	return settingsForm{values: values}
}

type usageSummary struct {
	startedAt     time.Time
	queries       uint64
	passed        uint64
	blocked       uint64
	failed        uint64
	dropped       uint64
	requestBytes  uint64
	responseBytes uint64
	latencyTotal  time.Duration
	latencyCount  uint64
	byType        map[string]uint64
	byDomain      map[string]uint64
	byClient      map[string]uint64
	pending       map[uint64]dns.QueryEvent
	finished      map[uint64]struct{}
}

func newUsageSummary(startedAt time.Time) usageSummary {
	return usageSummary{
		startedAt: startedAt,
		byType:    make(map[string]uint64),
		byDomain:  make(map[string]uint64),
		byClient:  make(map[string]uint64),
		pending:   make(map[uint64]dns.QueryEvent),
		finished:  make(map[uint64]struct{}),
	}
}

func (usage *usageSummary) record(event dns.QueryEvent) {
	defer usage.evictStalePending(event.ID)
	if _, finished := usage.finished[event.ID]; finished {
		return
	}
	if event.Status == dns.QueryPending {
		if _, exists := usage.pending[event.ID]; exists {
			usage.pending[event.ID] = event
			return
		}
		usage.addQuery(event)
		usage.pending[event.ID] = event
		return
	}

	if _, exists := usage.pending[event.ID]; exists {
		delete(usage.pending, event.ID)
	} else {
		// Completion events can still arrive when their pending event was skipped
		// by the nonblocking event stream. Count them as complete queries.
		usage.addQuery(event)
	}
	usage.finished[event.ID] = struct{}{}

	usage.responseBytes += uint64(max(0, event.ResponseSize))
	if event.Duration > 0 {
		usage.latencyTotal += event.Duration
		usage.latencyCount++
	}
	switch event.Outcome() {
	case dns.OutcomePassed:
		usage.passed++
	case dns.OutcomeBlocked:
		usage.blocked++
	case dns.OutcomeDropped:
		usage.dropped++
	case dns.OutcomeError:
		usage.failed++
	}
}

// evictStalePending drops pending entries whose completion event was discarded
// by the nonblocking event stream. Query IDs increase monotonically, so an entry
// far enough behind the newest ID can never be completed and would otherwise
// occupy the map for the rest of the session.
func (usage *usageSummary) evictStalePending(newestID uint64) {
	const horizon = config.MaxLogEntries
	if len(usage.pending) <= horizon || newestID <= horizon {
		return
	}
	oldest := newestID - horizon
	for id := range usage.pending {
		if id < oldest {
			delete(usage.pending, id)
		}
	}
}

func (usage *usageSummary) addQuery(event dns.QueryEvent) {
	usage.queries++
	usage.requestBytes += uint64(max(0, event.RequestSize))
	queryType := strings.ToUpper(strings.TrimSpace(event.Type))
	if queryType == "" {
		queryType = "UNKNOWN"
	}
	domain := strings.TrimSpace(event.Domain)
	if domain == "" {
		domain = "<unknown>"
	}
	client := strings.TrimSpace(event.Client)
	if client == "" {
		client = "<unknown>"
	}
	usage.byType[queryType]++
	usage.byDomain[domain]++
	usage.byClient[client]++
}

// Model is the complete terminal state. Query logs intentionally live only in
// this process and are never persisted.
type Model struct {
	controller Controller
	snapshot   proxy.Snapshot

	width         int
	height        int
	mode          mode
	returnMode    mode
	commandReturn mode

	logs       []dns.QueryEvent
	selected   int
	followTail bool

	command      textBuffer
	suggestion   int
	settings     settingsForm
	helpOpen     bool
	statusScroll int

	busy             bool
	checking         bool
	operation        string
	status           string
	err              error
	quitOnDone       bool
	pendingTerminate bool

	latencyGeneration uint64
	statsBaseline     dns.Stats
	eventBaseline     uint64
	usage             usageSummary
}

// NewModel returns a model ready for tea.NewProgram.
func NewModel(controller Controller) *Model {
	snapshot := controller.Snapshot()
	now := time.Now()
	return &Model{
		controller:        controller,
		snapshot:          snapshot,
		mode:              modeHome,
		selected:          -1,
		followTail:        true,
		status:            "Ready. Type / to open the command input.",
		latencyGeneration: 1,
		usage:             newUsageSummary(now),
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
