package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"netsieve/internal/blocklist"
	"netsieve/internal/config"
	"netsieve/internal/dns"
	"netsieve/internal/proxy"
	"netsieve/internal/storage"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type fakeController struct {
	blocked     []string
	allowed     []string
	reloads     int
	blocking    blocklist.Stats
	snapshot    proxy.Snapshot
	events      chan dns.QueryEvent
	errors      chan error
	shutdownErr error
	shutdowns   int
	connected   int
	applied     []storage.Settings
}

func newFakeController() *fakeController {
	value := storage.Default()
	value.LatencyInterval = 0
	return &fakeController{
		snapshot: proxy.Snapshot{
			Endpoint:   value.DoHURL,
			ListenAddr: "127.0.0.1:53",
			Adapter:    "eth0",
			Settings:   value,
		},
		events: make(chan dns.QueryEvent, 16),
		errors: make(chan error, 4),
	}
}

func (fake *fakeController) Block(_ context.Context, domain string) error {
	fake.blocked = append(fake.blocked, domain)
	return nil
}
func (fake *fakeController) Allow(_ context.Context, domain string) error {
	fake.allowed = append(fake.allowed, domain)
	return nil
}
func (fake *fakeController) RefreshBlocklist()              { fake.reloads++ }
func (fake *fakeController) BlockingStats() blocklist.Stats { return fake.blocking }

func (fake *fakeController) Connect(context.Context) error {
	fake.connected++
	fake.snapshot.Connected = true
	return nil
}
func (fake *fakeController) Disconnect(context.Context) error {
	fake.snapshot.Connected = false
	return nil
}
func (fake *fakeController) Shutdown(context.Context) error {
	fake.shutdowns++
	if fake.shutdownErr != nil {
		return fake.shutdownErr
	}
	fake.snapshot.Connected = false
	return nil
}
func (fake *fakeController) RefreshLatency(context.Context) error { return nil }
func (fake *fakeController) ApplySettings(_ context.Context, value storage.Settings) error {
	fake.applied = append(fake.applied, value)
	fake.snapshot.Settings = value
	fake.snapshot.Endpoint = value.DoHURL
	return nil
}
func (fake *fakeController) Snapshot() proxy.Snapshot      { return fake.snapshot }
func (fake *fakeController) Events() <-chan dns.QueryEvent { return fake.events }
func (fake *fakeController) Errors() <-chan error          { return fake.errors }

func TestCtrlCConfirmsAndCanCancel(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	model = updated.(*Model)
	if model.mode != modeConfirmExit || command != nil {
		t.Fatalf("Ctrl+C mode = %v, command = %v", model.mode, command)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	model = updated.(*Model)
	if model.mode != modeHome {
		t.Fatalf("cancel mode = %v, want home", model.mode)
	}
}

func TestCtrlCConfirmPerformsSafeShutdownBeforeQuit(t *testing.T) {
	fake := newFakeController()
	model := NewModel(fake, nil, nil, "")
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	model = updated.(*Model)
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	model = updated.(*Model)
	message := command()
	updated, quit := model.Update(message)
	model = updated.(*Model)
	if fake.shutdowns != 1 || quit == nil {
		t.Fatalf("shutdowns = %d, quit = %v", fake.shutdowns, quit)
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("quit command returned %T", quit())
	}
}

func TestCleanupFailureKeepsUIOpen(t *testing.T) {
	fake := newFakeController()
	fake.shutdownErr = errors.New("restore failed")
	model := NewModel(fake, nil, nil, "")
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	model = updated.(*Model)
	updated, quit := model.Update(command())
	model = updated.(*Model)
	if quit != nil || model.err == nil {
		t.Fatalf("quit = %v, err = %v; want error and no quit", quit, model.err)
	}
}

func TestSlashInputTreatsNavigationLettersAsText(t *testing.T) {
	fake := newFakeController()
	model := NewModel(fake, nil, nil, "")
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	model = updated.(*Model)
	for _, runeValue := range []rune("connect") {
		updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{runeValue}})
		model = updated.(*Model)
	}
	if got := model.command.String(); got != "/connect" {
		t.Fatalf("command = %q", got)
	}
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(*Model)
	updated, _ = model.Update(command())
	model = updated.(*Model)
	if fake.connected != 1 || !model.snapshot.Connected {
		t.Fatalf("connect calls = %d, connected = %v", fake.connected, model.snapshot.Connected)
	}
}

func TestQIsTextWhileCommandInputFocused(t *testing.T) {
	fake := newFakeController()
	model := NewModel(fake, nil, nil, "")
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	model = updated.(*Model)
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	model = updated.(*Model)
	if command != nil || fake.shutdowns != 0 || model.command.String() != "/q" {
		t.Fatalf("command=%v shutdowns=%d input=%q", command, fake.shutdowns, model.command.String())
	}
}

func TestCommandAutocompleteCompletesBeforeExecution(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.mode = modeCommand
	model.command = newTextBuffer("/di")
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyTab})
	model = updated.(*Model)
	if command != nil || model.command.String() != "/disconnect" {
		t.Fatalf("command=%q cmd=%v", model.command.String(), command)
	}
}

func TestSettingsSave(t *testing.T) {
	fake := newFakeController()
	model := NewModel(fake, nil, nil, "")
	updated, _ := model.executeCommand("/settings")
	model = updated.(*Model)
	model.settings.values[0] = newTextBuffer("https://resolver.example/dns-query")
	model.settings.values[1] = newTextBuffer("12s")
	model.settings.values[2] = newTextBuffer("health.example")
	model.settings.values[3] = newTextBuffer("/api/info/login")
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	model = updated.(*Model)
	updated, _ = model.Update(command())
	model = updated.(*Model)
	if len(fake.applied) != 1 || fake.applied[0].LatencyInterval != 12*time.Second {
		t.Fatalf("applied = %#v", fake.applied)
	}
	if model.mode != modeHome {
		t.Fatalf("mode = %v, want home", model.mode)
	}
}

func TestViewAndScroll(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.width, model.height = 120, 30
	for index := 0; index < 30; index++ {
		model.upsertQuery(dns.QueryEvent{
			ID:     uint64(index + 1),
			Time:   time.Unix(int64(index), 0),
			Domain: "example.com",
			Type:   "A",
			Status: dns.QuerySuccess,
		})
	}
	view := model.View()
	for _, expected := range []string{"_____", "example.com", "Adapter:", "eth0", "Type / for commands"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("view missing %q:\n%s", expected, view)
		}
	}
	if got := strings.Count(view, "\n") + 1; got != model.height {
		t.Fatalf("view height = %d, want %d", got, model.height)
	}
	tail := model.selected
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	model = updated.(*Model)
	if model.selected >= tail || model.followTail {
		t.Fatalf("selected = %d, tail = %d, follow = %v", model.selected, tail, model.followTail)
	}
}

func TestResponsiveLogoSwitchesBetweenFullNameAndNS(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.height = 30
	model.width = 120
	wide := model.View()
	if !strings.Contains(wide, "_____") || strings.Contains(wide, "_  _ ___") {
		t.Fatalf("wide header did not use full NetSieve logo:\n%s", wide)
	}

	model.width = 72
	compact := model.View()
	if !strings.Contains(compact, "_  _ ___") {
		t.Fatalf("compact header did not use NS logo:\n%s", compact)
	}
}

func TestHeaderInformationStartsBesideLogo(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.width, model.height = 120, 30
	line := strings.Split(model.header(model.width), "\n")[1]
	endpointIndex := strings.Index(line, "Endpoint:")
	if endpointIndex < 0 {
		t.Fatalf("header omitted endpoint:\n%s", model.header(model.width))
	}
	if prefixWidth := lipgloss.Width(line[:endpointIndex]); prefixWidth >= model.width/2 {
		t.Fatalf("endpoint starts at column %d; want it directly after the logo:\n%s", prefixWidth, model.header(model.width))
	}
}

func TestCommandSuggestionsShowMultipleMatchesAndScroll(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.width, model.height = 100, 32
	model.focusCommand(modeHome)
	total := len(commandOptions)
	view := model.View()
	for _, expected := range []string{"/connect", "/disconnect", "/settings", fmt.Sprintf("[1/%d]", total)} {
		if !strings.Contains(view, expected) {
			t.Fatalf("suggestion view missing %q:\n%s", expected, view)
		}
	}
	for range total - 2 {
		model.moveSuggestion(1)
	}
	view = model.View()
	if strings.Contains(view, "/connect") || !strings.Contains(view, fmt.Sprintf("[%d/%d]", total-1, total)) {
		t.Fatalf("long recommendation list did not scroll:\n%s", view)
	}

	model.command = newTextBuffer("/s")
	model.suggestion = 0
	matches := model.commandMatches()
	if len(matches) != 2 || matches[0].name != "/settings" || matches[1].name != "/status" {
		t.Fatalf("/s matches = %#v", matches)
	}
	model.moveSuggestion(1)
	view = model.View()
	if !strings.Contains(view, "[2/2]") || !strings.Contains(view, "/status") {
		t.Fatalf("suggestion selection did not move:\n%s", view)
	}
}

func TestNotificationLivesImmediatelyAboveBottomInput(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.width, model.height = 90, 26
	model.status = "Moved notification"
	lines := strings.Split(model.View(), "\n")
	notice := -1
	inputTop := -1
	for index, line := range lines {
		if strings.Contains(line, "Moved notification") {
			notice = index
		}
		if notice >= 0 && index > notice && strings.HasPrefix(line, "╭") {
			inputTop = index
			break
		}
	}
	if notice < 0 || inputTop != notice+1 {
		t.Fatalf("notification/input positions = %d/%d:\n%s", notice, inputTop, model.View())
	}
	if !strings.Contains(lines[len(lines)-1], "NetSieve") {
		t.Fatalf("footer is not on the final terminal row: %q", lines[len(lines)-1])
	}
}

func TestViewFillsResponsiveWindow(t *testing.T) {
	for _, size := range []struct{ width, height int }{
		{20, 20}, {24, 20}, {30, 24}, {40, 24}, {60, 24}, {72, 24}, {90, 24}, {120, 30}, {160, 40},
	} {
		model := NewModel(newFakeController(), nil, nil, "")
		model.width, model.height = size.width, size.height
		for index := 0; index < 12; index++ {
			model.upsertQuery(dns.QueryEvent{
				ID: uint64(index + 1), Time: time.Now(), Domain: "responsive.example.com", Type: "AAAA", Status: dns.QuerySuccess,
			})
		}
		for _, state := range []string{"home", "command", "settings", "status"} {
			switch state {
			case "command":
				model.focusCommand(modeHome)
			case "settings":
				model.mode = modeSettings
				model.settings = newSettingsForm(model.snapshot.Settings)
			case "status":
				model.mode = modeStatus
			}
			view := model.View()
			for lineIndex, line := range strings.Split(view, "\n") {
				if got := lipgloss.Width(line); got != size.width {
					t.Fatalf("state %s size %dx%d line %d width = %d:\n%s", state, size.width, size.height, lineIndex, got, view)
				}
			}
			if got := lipgloss.Height(view); got != size.height {
				t.Fatalf("state %s size %dx%d height = %d", state, size.width, size.height, got)
			}
		}
	}
}

func TestStatusReportIncludesChartsAndRuntimeDetails(t *testing.T) {
	fake := newFakeController()
	fake.snapshot.Stats = dns.Stats{Received: 2, Succeeded: 2}
	fake.snapshot.QueryTotal = 2
	model := NewModel(fake, nil, nil, "")
	model.width, model.height = 110, 34
	rcodeBlocked := 3
	model.upsertQuery(dns.QueryEvent{
		ID: 1, Time: time.Now(), Domain: "example.com", Type: "A", Client: "127.0.0.1:53000",
		Status: dns.QuerySuccess, Duration: 12 * time.Millisecond, RequestSize: 32, ResponseSize: 64,
	})
	model.upsertQuery(dns.QueryEvent{
		ID: 2, Time: time.Now(), Domain: "blocked.example", Type: "AAAA", Client: "127.0.0.1:53000",
		Status: dns.QuerySuccess, RCode: &rcodeBlocked, Duration: 8 * time.Millisecond, RequestSize: 40, ResponseSize: 48,
	})
	model.snapshot = fake.snapshot
	updated, _ := model.executeCommand("/status")
	model = updated.(*Model)
	// The report is longer than one screen, so section coverage is asserted on
	// the full body while the rendered view proves the top of it is on screen.
	report := strings.Join(model.statusLines(model.width), "\n")
	for _, expected := range []string{
		"NETSIEVE STATUS", "USAGE SINCE LAST CLEAR", "FILTERING", "QUERY TYPES",
		"OUTCOMES", "TOP BLOCKED", "TOP DOMAINS", "TOP CLIENTS", "PASSED", "BLOCKED", "Adapter:", "eth0",
	} {
		if !strings.Contains(report, expected) {
			t.Fatalf("status report missing %q:\n%s", expected, report)
		}
	}
	view := model.View()
	if !strings.Contains(view, "NETSIEVE STATUS") || !strings.Contains(view, "RUNTIME") {
		t.Fatalf("status view did not render its first sections:\n%s", view)
	}
	model.scrollStatus(1000)
	if view = model.View(); !strings.Contains(view, "TOP CLIENTS") {
		t.Fatalf("status report did not scroll to its final report:\n%s", view)
	}
	model.focusCommand(modeStatus)
	if view = model.View(); !strings.Contains(view, "NETSIEVE STATUS") {
		t.Fatalf("status report disappeared while its command input was focused:\n%s", view)
	}
}

func TestClearResetsEveryPresentationSurfaceAndUsageBaseline(t *testing.T) {
	fake := newFakeController()
	fake.snapshot.QueryTotal = 9
	fake.snapshot.Stats = dns.Stats{Received: 9, Succeeded: 8, Failed: 1}
	model := NewModel(fake, nil, nil, "")
	model.width, model.height = 100, 30
	model.helpOpen = true
	model.mode = modeStatus
	model.status = "old status"
	model.err = errors.New("old error")
	model.settings = newSettingsForm(fake.snapshot.Settings)
	model.upsertQuery(dns.QueryEvent{ID: 9, Time: time.Now(), Domain: "old.example", Type: "A", Status: dns.QuerySuccess})
	updated, _ := model.executeCommand("/clear")
	model = updated.(*Model)

	if model.mode != modeHome || model.helpOpen || model.err != nil || model.status != "" || len(model.logs) != 0 {
		t.Fatalf("clear left presentation state: mode=%v help=%v err=%v status=%q logs=%d", model.mode, model.helpOpen, model.err, model.status, len(model.logs))
	}
	if model.displayedQueryTotal() != 0 || model.displayedStats().Received != 0 || model.usage.queries != 0 {
		t.Fatalf("clear did not reset usage: total=%d stats=%+v usage=%+v", model.displayedQueryTotal(), model.displayedStats(), model.usage)
	}
	if strings.Contains(model.View(), "old.example") || strings.Contains(model.View(), "old status") {
		t.Fatal("clear left old content visible")
	}
}

func TestUsageSummaryCountsOneQueryAcrossPendingAndCompletion(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	pending := dns.QueryEvent{
		ID: 1, Time: time.Now(), Domain: "example.com", Type: "A", Client: "127.0.0.1:53000",
		Status: dns.QueryPending, RequestSize: 32,
	}
	completed := pending
	completed.Status = dns.QuerySuccess
	completed.Duration = 5 * time.Millisecond
	completed.ResponseSize = 64
	model.upsertQuery(pending)
	model.upsertQuery(completed)
	model.upsertQuery(completed)
	if model.usage.queries != 1 || model.usage.passed != 1 || model.usage.requestBytes != 32 || model.usage.responseBytes != 64 {
		t.Fatalf("usage = %+v", model.usage)
	}
}

func TestUsageSummaryRetainsPendingQueryAfterLogEviction(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	pending := dns.QueryEvent{
		ID: 1, Time: time.Now(), Domain: "slow.example", Type: "AAAA", Client: "127.0.0.1:53000",
		Status: dns.QueryPending, RequestSize: 48,
	}
	model.upsertQuery(pending)
	for index := 0; index < config.MaxLogEntries; index++ {
		model.upsertQuery(dns.QueryEvent{
			ID: uint64(index + 2), Time: time.Now(), Domain: "fast.example", Type: "A",
			Status: dns.QuerySuccess, RequestSize: 32, ResponseSize: 64,
		})
	}
	if _, exists := model.usage.pending[pending.ID]; !exists {
		t.Fatal("pending usage entry was removed with its visible log row")
	}

	completed := pending
	completed.Status = dns.QuerySuccess
	completed.Duration = 5 * time.Millisecond
	completed.ResponseSize = 96
	model.upsertQuery(completed)
	if model.usage.queries != config.MaxLogEntries+1 || model.usage.passed != config.MaxLogEntries+1 {
		t.Fatalf("usage double-counted evicted pending query: %+v", model.usage)
	}
}
