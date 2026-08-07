package ui

import (
	"testing"
	"time"

	"netsieve/internal/config"
	"netsieve/internal/dns"

	tea "github.com/charmbracelet/bubbletea"
)

// Completion events are dropped when the nonblocking event stream is full, and
// their pending entries used to stay in the map for the rest of the session.
func TestUsageEvictsPendingWithoutCompletion(t *testing.T) {
	usage := newUsageSummary(time.Now())
	const abandoned = config.MaxLogEntries * 3
	for id := uint64(1); id <= abandoned; id++ {
		usage.record(dns.QueryEvent{ID: id, Status: dns.QueryPending, Domain: "a.example", Type: "A"})
	}
	if len(usage.pending) > config.MaxLogEntries+1 {
		t.Fatalf("pending holds %d entries, want it bounded near %d", len(usage.pending), config.MaxLogEntries)
	}
	if usage.queries != abandoned {
		t.Fatalf("queries = %d, want every query still counted", usage.queries)
	}
}

// Eviction must not drop entries that can still be completed, otherwise their
// completion would be double-counted as a fresh query.
func TestUsageKeepsRecentPendingEntries(t *testing.T) {
	usage := newUsageSummary(time.Now())
	for id := uint64(1); id <= 50; id++ {
		usage.record(dns.QueryEvent{ID: id, Status: dns.QueryPending, Domain: "a.example", Type: "A"})
	}
	if len(usage.pending) != 50 {
		t.Fatalf("pending = %d, want 50 in-flight queries retained", len(usage.pending))
	}
	for id := uint64(1); id <= 50; id++ {
		usage.record(dns.QueryEvent{ID: id, Status: dns.QuerySuccess, Domain: "a.example", Type: "A", RCode: new(int)})
	}
	if len(usage.pending) != 0 {
		t.Fatalf("pending = %d after every completion, want 0", len(usage.pending))
	}
	if usage.queries != 50 {
		t.Fatalf("queries = %d, want 50 (completions must not re-count)", usage.queries)
	}
}

// The page-scroll step was a hardcoded height-12, which mismeasured whenever the
// header stacked on a narrow terminal. It must now follow the rendered chrome.
func TestLogViewportHeightFollowsRenderedChrome(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	sizes := []tea.WindowSizeMsg{
		{Width: 40, Height: 20},
		{Width: 80, Height: 24},
		{Width: 140, Height: 50},
	}
	previous := 0
	for _, size := range sizes {
		model.Update(size)
		screen := model.measureFrame()
		height := model.logViewportHeight()
		if height < 1 {
			t.Fatalf("%dx%d: viewport height = %d", size.Width, size.Height, height)
		}
		if height > screen.mainHeight {
			t.Fatalf("%dx%d: viewport %d exceeds the main area %d",
				size.Width, size.Height, height, screen.mainHeight)
		}
		if size.Height > 24 && height <= previous {
			t.Fatalf("%dx%d: viewport %d did not grow with the terminal (previous %d)",
				size.Width, size.Height, height, previous)
		}
		previous = height
	}
}

// A terminal too small for any chrome must still render without panicking and
// without claiming a negative number of visible rows.
func TestLayoutSurvivesTinyTerminals(t *testing.T) {
	model := NewModel(newFakeController(), nil, nil, "")
	for _, size := range []tea.WindowSizeMsg{
		{Width: 1, Height: 1},
		{Width: 20, Height: 3},
		{Width: 40, Height: 12},
	} {
		model.Update(size)
		screen := model.measureFrame()
		if screen.mainHeight < 1 {
			t.Fatalf("%dx%d: mainHeight = %d", size.Width, size.Height, screen.mainHeight)
		}
		if capacity := model.logRowCapacity(screen); capacity < 1 {
			t.Fatalf("%dx%d: logRowCapacity = %d", size.Width, size.Height, capacity)
		}
		if capacity := model.statusRowCapacity(screen); capacity < 1 {
			t.Fatalf("%dx%d: statusRowCapacity = %d", size.Width, size.Height, capacity)
		}
		if view := model.View(); view == "" {
			t.Fatalf("%dx%d: empty view", size.Width, size.Height)
		}
	}
}
