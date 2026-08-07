package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStatusLogger(t *testing.T) (*StatusLogger, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "status.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open temp log: %v", err)
	}
	return &StatusLogger{file: file, path: path}, path
}

func TestNewStatusLogger(t *testing.T) {
	logger, err := NewStatusLogger()
	if err != nil {
		t.Fatalf("NewStatusLogger: %v", err)
	}
	defer logger.Close()
	if logger.file == nil {
		t.Fatal("file is nil")
	}
	if logger.path == "" {
		t.Fatal("path is empty")
	}
}

func TestStatusLoggerLog(t *testing.T) {
	logger, path := newTestStatusLogger(t)
	defer logger.Close()

	logger.Log("hello world")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "hello world") {
		t.Fatalf("log content = %q, want to contain %q", content, "hello world")
	}
	if !strings.Contains(content, "[") {
		t.Fatalf("log content = %q, missing timestamp bracket", content)
	}
}

func TestStatusLoggerLogError(t *testing.T) {
	logger, path := newTestStatusLogger(t)
	defer logger.Close()

	logger.LogError(os.ErrNotExist)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "ERROR:") {
		t.Fatalf("log content = %q, want ERROR: prefix", content)
	}
	if !strings.Contains(content, os.ErrNotExist.Error()) {
		t.Fatalf("log content = %q, missing error text", content)
	}
}

func TestStatusLoggerPath(t *testing.T) {
	logger, path := newTestStatusLogger(t)
	defer logger.Close()

	if got := logger.Path(); got != path {
		t.Fatalf("Path() = %q, want %q", got, path)
	}
}

func TestStatusLoggerClose(t *testing.T) {
	logger, _ := newTestStatusLogger(t)
	if err := logger.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestStatusLoggerNilSafety(t *testing.T) {
	var logger *StatusLogger
	logger.Log("should not panic")
	logger.LogError(os.ErrNotExist)
	if got := logger.Path(); got != "" {
		t.Fatalf("nil Path() = %q, want empty", got)
	}
	if err := logger.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestStatusLoggerLogErrorNilErr(t *testing.T) {
	logger, path := newTestStatusLogger(t)
	defer logger.Close()

	logger.LogError(nil)

	data, _ := os.ReadFile(path)
	if len(data) != 0 {
		t.Fatalf("expected no output for nil error, got %q", data)
	}
}
