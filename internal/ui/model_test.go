package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"netsieve/internal/dns"
	"netsieve/internal/proxy"
	"netsieve/internal/storage"

	tea "github.com/charmbracelet/bubbletea"
)

type fakeController struct {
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
	model := NewModel(newFakeController())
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
	model := NewModel(fake)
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
	model := NewModel(fake)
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
	model := NewModel(fake)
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
	model := NewModel(fake)
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	model = updated.(*Model)
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	model = updated.(*Model)
	if command != nil || fake.shutdowns != 0 || model.command.String() != "/q" {
		t.Fatalf("command=%v shutdowns=%d input=%q", command, fake.shutdowns, model.command.String())
	}
}

func TestCommandAutocompleteCompletesBeforeExecution(t *testing.T) {
	model := NewModel(newFakeController())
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
	model := NewModel(fake)
	updated, _ := model.executeCommand("/settings")
	model = updated.(*Model)
	model.settings.fields[0] = newTextBuffer("https://resolver.example/dns-query")
	model.settings.fields[1] = newTextBuffer("12s")
	model.settings.fields[2] = newTextBuffer("health.example")
	model.settings.fields[3] = newTextBuffer("/api/info/login")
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
	model := NewModel(newFakeController())
	model.width, model.height = 100, 28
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
	for _, expected := range []string{"_  _ ___", "example.com", "Type / for commands"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("view missing %q", expected)
		}
	}
	tail := model.selected
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	model = updated.(*Model)
	if model.selected >= tail || model.followTail {
		t.Fatalf("selected = %d, tail = %d, follow = %v", model.selected, tail, model.followTail)
	}
}
