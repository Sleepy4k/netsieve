package output

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestHeaderColumnsUseLogoContentWidth(t *testing.T) {
	logo, info, stacked := HeaderColumns(100, "NETSIEVE")
	if logo != 8 || info != 90 || stacked {
		t.Fatalf("HeaderColumns(100) = %d, %d, %v; want 8, 90, false", logo, info, stacked)
	}

	logo, info, stacked = HeaderColumns(30, "NETSIEVE")
	if logo != 30 || info != 30 || !stacked {
		t.Fatalf("HeaderColumns(30) = %d, %d, %v; want stacked width", logo, info, stacked)
	}
}

func TestResponsiveStylesFitRequestedWidth(t *testing.T) {
	const width = 48
	styles := []lipgloss.Style{
		HeaderCard(width),
		LogHeader(width),
		LogRow(width, false),
		LogRow(width, true),
		DetailBar(width),
		CommandBox(width, true),
		Footer(width),
		Notification(width),
		Modal(width),
		SettingsPanel(width),
		StatusPanel(width),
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
