package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netsieve/internal/dns"
)

func newTestQueryLogger(t *testing.T) (*QueryLogger, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "queries.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open temp log: %v", err)
	}
	return &QueryLogger{file: file, path: path}, path
}

func TestNewQueryLogger(t *testing.T) {
	logger, err := NewQueryLogger()
	if err != nil {
		t.Fatalf("NewQueryLogger: %v", err)
	}
	defer logger.Close()
	if logger.file == nil {
		t.Fatal("file is nil")
	}
	if logger.path == "" {
		t.Fatal("path is empty")
	}
}

func TestQueryLoggerLogQuery(t *testing.T) {
	logger, path := newTestQueryLogger(t)
	defer logger.Close()

	event := dns.QueryEvent{
		Time:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Domain:   "example.com",
		Type:     "A",
		Status:   dns.QuerySuccess,
		Duration: 42 * time.Millisecond,
	}
	logger.LogQuery(event)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	content := string(data)
	for _, want := range []string{"example.com", "A", "SUCCESS", "42ms", "2026-01-02"} {
		if !strings.Contains(content, want) {
			t.Fatalf("log content = %q, missing %q", content, want)
		}
	}
}

func TestQueryLoggerLogQueryWithError(t *testing.T) {
	logger, path := newTestQueryLogger(t)
	defer logger.Close()

	event := dns.QueryEvent{
		Time:   time.Now(),
		Domain: "fail.example",
		Type:   "AAAA",
		Status: dns.QueryError,
		Error:  "connection refused",
	}
	logger.LogQuery(event)

	data, _ := os.ReadFile(path)
	content := string(data)
	if !strings.Contains(content, "error=connection refused") {
		t.Fatalf("log content = %q, missing error info", content)
	}
}

func TestQueryLoggerLogQueryNoDurationWhenZero(t *testing.T) {
	logger, path := newTestQueryLogger(t)
	defer logger.Close()

	event := dns.QueryEvent{
		Time:   time.Now(),
		Domain: "nodur.example",
		Type:   "A",
		Status: dns.QuerySuccess,
	}
	logger.LogQuery(event)

	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "ms") {
		t.Fatalf("log content = %q, unexpected duration when zero", string(data))
	}
}

func TestQueryLoggerPath(t *testing.T) {
	logger, path := newTestQueryLogger(t)
	defer logger.Close()

	if got := logger.Path(); got != path {
		t.Fatalf("Path() = %q, want %q", got, path)
	}
}

func TestQueryLoggerClose(t *testing.T) {
	logger, _ := newTestQueryLogger(t)
	if err := logger.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestQueryLoggerNilSafety(t *testing.T) {
	var logger *QueryLogger
	logger.LogQuery(dns.QueryEvent{})
	if got := logger.Path(); got != "" {
		t.Fatalf("nil Path() = %q, want empty", got)
	}
	if err := logger.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestFormatQueryStatus(t *testing.T) {
	tests := []struct {
		status dns.QueryStatus
		want   string
	}{
		{dns.QueryPending, "PENDING"},
		{dns.QuerySuccess, "SUCCESS"},
		{dns.QueryError, "ERROR"},
		{dns.QueryDropped, "DROPPED"},
		{dns.QueryStatus("unknown"), "UNKNOWN"},
	}
	for _, tt := range tests {
		if got := formatQueryStatus(tt.status); got != tt.want {
			t.Fatalf("formatQueryStatus(%q) = %q, want %q", tt.status, got, tt.want)
		}
	}
}
