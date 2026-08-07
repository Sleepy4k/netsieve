package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// The help modal has no scrollbar, so a command that does not fit is a command
// the user cannot discover. It must shed spacing and its explanatory note
// before it sheds any of the list.
func TestHelpModalNeverClipsACommand(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{
		{Width: 90, Height: 22},
		{Width: 110, Height: 24},
		{Width: 150, Height: 26},
		{Width: 120, Height: 50},
	} {
		model := NewModel(newFakeController(), nil, nil, "")
		model.Update(size)
		model.helpOpen = true
		view := model.View()

		for _, command := range commandOptions {
			if !strings.Contains(view, command.name) {
				t.Fatalf("%dx%d: help modal omitted %s:\n%s",
					size.Width, size.Height, command.name, view)
			}
		}
	}
}

// On a roomy terminal the modal keeps the note explaining what DNS-layer
// filtering can and cannot do, since that is the most common misconception
// about a DNS-based ad blocker.
func TestHelpModalKeepsItsNoteWhenThereIsRoom(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.Update(tea.WindowSizeMsg{Width: 140, Height: 50})
	model.helpOpen = true
	if view := model.View(); !strings.Contains(view, "browser extension") {
		t.Fatalf("help modal dropped its filtering note despite the room:\n%s", view)
	}
}
