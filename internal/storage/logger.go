package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"netsieve/pkg/platform"
)

// StatusLogger writes status messages and errors to a log file.
type StatusLogger struct {
	mu   sync.Mutex
	file *os.File
	path string
}

// NewStatusLogger creates a logger that writes to ~/.netsieve/status.log
func NewStatusLogger() (*StatusLogger, error) {
	home, err := platform.HomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	dir := filepath.Join(filepath.Clean(home), ".netsieve")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create settings directory: %w", err)
	}
	logPath := filepath.Join(dir, "status.log")
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}
	return &StatusLogger{
		file: file,
		path: logPath,
	}, nil
}

// Log writes a status message to the log file with a timestamp
func (logger *StatusLogger) Log(message string) {
	if logger == nil || logger.file == nil {
		return
	}
	logger.mu.Lock()
	defer logger.mu.Unlock()
	timestamp := time.Now().Format("2006-01-02 15:04:05")
	fmt.Fprintf(logger.file, "[%s] %s\n", timestamp, message)
	logger.file.Sync()
}

// LogError writes an error to the log file with a timestamp
func (logger *StatusLogger) LogError(err error) {
	if logger == nil || err == nil {
		return
	}
	logger.Log("ERROR: " + err.Error())
}

// Close closes the log file
func (logger *StatusLogger) Close() error {
	if logger == nil || logger.file == nil {
		return nil
	}
	logger.mu.Lock()
	defer logger.mu.Unlock()
	return logger.file.Close()
}

// Path returns the log file path
func (logger *StatusLogger) Path() string {
	if logger == nil {
		return ""
	}
	return logger.path
}
