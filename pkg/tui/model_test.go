package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestNavigationStaysInBounds(t *testing.T) {
	model := NewModel("http://127.0.0.1:1/dns-query")

	for range 10 {
		updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyUp})
		model = updated.(Model)
	}
	if model.cursor != 0 {
		t.Fatalf("cursor = %d, want 0", model.cursor)
	}

	for range 10 {
		updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyDown})
		model = updated.(Model)
	}
	if want := len(model.choices) - 1; model.cursor != want {
		t.Fatalf("cursor = %d, want %d", model.cursor, want)
	}
}

func TestLatencyMessageUpdatesView(t *testing.T) {
	model := NewModel("http://127.0.0.1:1/dns-query")
	updated, _ := model.Update(LatencyMsg{Duration: 12 * time.Millisecond})
	model = updated.(Model)

	view := model.View()
	if !strings.Contains(view, "12 ms") {
		t.Fatalf("View does not contain latency: %q", view)
	}
	if !strings.Contains(view, "DISCONNECTED") {
		t.Fatalf("View does not contain status: %q", view)
	}
}
