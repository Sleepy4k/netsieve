package ui

import (
	"strings"
	"testing"
	"time"

	"netsieve/internal/dns"
	"netsieve/pkg/output"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Every frame must exactly fill the terminal it was measured for. A frame that
// is one row too tall scrolls the alternate screen; one too short leaves
// artifacts from the previous render.
func TestEveryViewFillsItsTerminalExactly(t *testing.T) {
	sizes := []tea.WindowSizeMsg{
		{Width: 40, Height: 12},
		{Width: 62, Height: 20},
		{Width: 86, Height: 24},
		{Width: 124, Height: 40},
		{Width: 150, Height: 45},
		{Width: 220, Height: 60},
	}
	modes := map[string]func(*Model){
		"home":     func(*Model) {},
		"command":  func(model *Model) { model.focusCommand(modeHome) },
		"settings": func(model *Model) { _, _ = model.executeCommand("/settings") },
		"status":   func(model *Model) { _, _ = model.executeCommand("/status") },
		"help":     func(model *Model) { model.helpOpen = true },
		"confirm":  func(model *Model) { model.mode = modeConfirmExit },
	}

	for name, prepare := range modes {
		for _, size := range sizes {
			model := NewModel(newFakeController(), nil, nil, "")
			model.Update(size)
			seedQueries(model, 40)
			prepare(model)

			view := model.View()
			if got := lipgloss.Height(view); got != size.Height {
				t.Fatalf("%s at %dx%d: height = %d, want %d\n%s",
					name, size.Width, size.Height, got, size.Height, view)
			}
			for index, line := range strings.Split(view, "\n") {
				if got := lipgloss.Width(line); got > size.Width {
					t.Fatalf("%s at %dx%d: line %d is %d columns wide\n%s",
						name, size.Width, size.Height, index, got, view)
				}
			}
		}
	}
}

// The query table sheds detail from the right as the terminal narrows, and the
// domain column absorbs whatever is left.
func TestQueryTableRevealsColumnsAtItsBreakpoints(t *testing.T) {
	cases := []struct {
		width   int
		columns []string
	}{
		{width: 40, columns: []string{"TIME", "TYPE", "DOMAIN", "STATUS"}},
		{width: output.WidthLatency, columns: []string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY"}},
		{width: output.WidthClient, columns: []string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY", "CLIENT"}},
		{width: output.WidthDetailed, columns: []string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY", "CLIENT", "REQ/RESP"}},
		{width: output.WidthTrace, columns: []string{"TIME", "TYPE", "DOMAIN", "STATUS", "LATENCY", "CLIENT", "REQ/RESP", "SOURCE"}},
	}
	for _, test := range cases {
		layout := queryLogLayout(test.width)
		headings := layout.headings()
		if len(headings) != len(test.columns) {
			t.Fatalf("width %d: headings = %v, want %v", test.width, headings, test.columns)
		}
		for index, want := range test.columns {
			if headings[index] != want {
				t.Fatalf("width %d: headings = %v, want %v", test.width, headings, test.columns)
			}
		}
		for index, columnWidth := range layout.widths {
			if columnWidth < 1 {
				t.Fatalf("width %d: column %q has width %d", test.width, headings[index], columnWidth)
			}
		}
		// The rendered row must fit the content area exactly, so columns stay
		// aligned with the heading above them.
		row := formatColumns(headings, layout.widths)
		want := max(1, output.ContentWidth(output.LogRowStyle, test.width))
		if got := lipgloss.Width(row); got != want {
			t.Fatalf("width %d: row is %d columns, want %d", test.width, got, want)
		}
	}
}

// A blocked or cached answer has no meaningful round trip, so the latency cell
// reports where the answer came from instead of a misleading near-zero time.
func TestLogRowReportsAnswerSource(t *testing.T) {
	cases := []struct {
		name  string
		event dns.QueryEvent
		want  string
	}{
		{
			name:  "blocked by rule",
			event: dns.QueryEvent{Status: dns.QueryBlocked, Rule: "ads.example.com", Domain: "x.ads.example.com", Type: "A"},
			want:  "rule",
		},
		{
			name:  "served from cache",
			event: dns.QueryEvent{Status: dns.QuerySuccess, Cached: true, Domain: "example.com", Type: "A"},
			want:  "cache",
		},
		{
			name:  "forwarded",
			event: dns.QueryEvent{Status: dns.QuerySuccess, Duration: 12 * time.Millisecond, Domain: "example.com", Type: "A"},
			want:  "12ms",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := logCellValue("LATENCY", test.event); got != test.want {
				t.Fatalf("LATENCY cell = %q, want %q", got, test.want)
			}
		})
	}

	blocked := dns.QueryEvent{Status: dns.QueryBlocked, Rule: "ads.example.com"}
	if got := logCellValue("SOURCE", blocked); got != "ads.example.com" {
		t.Fatalf("SOURCE cell = %q, want the matching rule", got)
	}
}

// A blocked query is a completed query, and the report must attribute it to the
// local filter rather than to the upstream resolver.
func TestUsageSeparatesLocalAndUpstreamBlocks(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	model.Update(tea.WindowSizeMsg{Width: 120, Height: 40})

	upstreamRCode := 3
	model.upsertQuery(dns.QueryEvent{
		ID: 1, Time: time.Now(), Domain: "ads.example.com", Type: "A",
		Status: dns.QueryBlocked, Rule: "ads.example.com",
	})
	model.upsertQuery(dns.QueryEvent{
		ID: 2, Time: time.Now(), Domain: "tracker.example.net", Type: "A",
		Status: dns.QuerySuccess, RCode: &upstreamRCode,
	})
	model.upsertQuery(dns.QueryEvent{
		ID: 3, Time: time.Now(), Domain: "example.com", Type: "A",
		Status: dns.QuerySuccess, Cached: true,
	})

	if model.usage.blockedLocal != 1 || model.usage.blockedUpstream != 1 {
		t.Fatalf("local=%d upstream=%d, want one of each",
			model.usage.blockedLocal, model.usage.blockedUpstream)
	}
	if model.usage.blocked != 2 || model.usage.passed != 1 || model.usage.cached != 1 {
		t.Fatalf("usage = %+v", model.usage)
	}

	report := strings.Join(model.statusLines(model.contentWidth()), "\n")
	for _, expected := range []string{"FILTERING", "TOP BLOCKED", "ads.example.com", "Blocked by rules", "Cache answers"} {
		if !strings.Contains(report, expected) {
			t.Fatalf("report missing %q:\n%s", expected, report)
		}
	}
}

func seedQueries(model *Model, count int) {
	for id := 1; id <= count; id++ {
		model.upsertQuery(dns.QueryEvent{
			ID: uint64(id), Time: time.Now(), Domain: "example.com", Type: "A",
			Client: "127.0.0.1:53000", Status: dns.QuerySuccess,
			Duration: time.Millisecond, RequestSize: 32, ResponseSize: 64,
		})
	}
}
