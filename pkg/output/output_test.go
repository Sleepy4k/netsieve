package output

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestSplitHeader(t *testing.T) {
	logo, info := SplitHeader(100)
	if logo != 25 || info != 73 {
		t.Fatalf("SplitHeader(100) = %d, %d; want 25, 73", logo, info)
	}

	logo, info = SplitHeader(40)
	if logo != 40 || info != 40 {
		t.Fatalf("SplitHeader(40) = %d, %d; want stacked width", logo, info)
	}
}

func TestResponsiveStylesFitRequestedWidth(t *testing.T) {
	const width = 48
	styles := []lipgloss.Style{
		HeaderCard(width),
		LogHeader(width),
		LogRow(width, false),
		LogRow(width, true),
		CommandBox(width, true),
		Footer(width),
		Modal(width),
		SettingsPanel(width),
		Suggestion(width),
	}
	for index, style := range styles {
		rendered := style.Render("content")
		if got := lipgloss.Width(rendered); got != width {
			t.Errorf("style %d rendered width = %d, want %d", index, got, width)
		}
	}
}

func TestRenderHeaderUsesResponsiveLayout(t *testing.T) {
	wide := RenderHeader(100, "NETSIEVE", "status")
	if got := lipgloss.Width(wide); got != 100 {
		t.Fatalf("wide header width = %d, want 100", got)
	}
	compact := RenderHeader(40, "NETSIEVE", "status")
	if got := lipgloss.Width(compact); got != 40 {
		t.Fatalf("compact header width = %d, want 40", got)
	}
	if !strings.Contains(compact, "NETSIEVE") || !strings.Contains(compact, "status") {
		t.Fatal("compact header omitted content")
	}
}
