package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"netsieve/internal/dns"
	"netsieve/pkg/platform"
)

// QueryLogger writes DNS query events to a log file.
type QueryLogger struct {
	mu   sync.Mutex
	file *os.File
	path string
}

// NewQueryLogger creates a logger that writes to ~/.netsieve/queries.log
func NewQueryLogger() (*QueryLogger, error) {
	home, err := platform.HomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	dir := filepath.Join(filepath.Clean(home), ".netsieve")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create settings directory: %w", err)
	}
	logPath := filepath.Join(dir, "queries.log")
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}
	return &QueryLogger{
		file: file,
		path: logPath,
	}, nil
}

// LogQuery writes a DNS query event to the log file
func (logger *QueryLogger) LogQuery(event dns.QueryEvent) {
	if logger == nil || logger.file == nil {
		return
	}
	logger.mu.Lock()
	defer logger.mu.Unlock()

	timestamp := event.Time.Format("2006-01-02 15:04:05")
	status := formatQueryStatus(event.Status)
	latency := ""
	if event.Duration > 0 {
		latency = fmt.Sprintf(" %dms", event.Duration.Milliseconds())
	}

	errorInfo := ""
	if event.Error != "" {
		errorInfo = fmt.Sprintf(" error=%s", event.Error)
	}

	fmt.Fprintf(logger.file, "[%s] %s %s %s%s%s\n",
		timestamp, event.Domain, event.Type, status, latency, errorInfo)
	logger.file.Sync()
}

// Close closes the log file
func (logger *QueryLogger) Close() error {
	if logger == nil || logger.file == nil {
		return nil
	}
	logger.mu.Lock()
	defer logger.mu.Unlock()
	return logger.file.Close()
}

// Path returns the log file path
func (logger *QueryLogger) Path() string {
	if logger == nil {
		return ""
	}
	return logger.path
}

func formatQueryStatus(status dns.QueryStatus) string {
	switch status {
	case dns.QueryPending:
		return "PENDING"
	case dns.QuerySuccess:
		return "SUCCESS"
	case dns.QueryError:
		return "ERROR"
	case dns.QueryDropped:
		return "DROPPED"
	default:
		return "UNKNOWN"
	}
}
