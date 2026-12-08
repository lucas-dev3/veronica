// Package audit records agent actions as JSON lines.
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxResultRunes = 500

// Entry is one audit record. Time is set by the caller.
type Entry struct {
	Time    time.Time       `json:"time"`
	Agent   string          `json:"agent"`
	Tool    string          `json:"tool"`
	Input   json.RawMessage `json:"input,omitempty"`
	Allowed bool            `json:"allowed"`
	Reason  string          `json:"reason,omitempty"`
	Result  string          `json:"result,omitempty"`
	IsError bool            `json:"is_error,omitempty"`
}

// Logger records audit entries.
type Logger interface {
	Record(Entry) error
}

type discard struct{}

func (discard) Record(Entry) error { return nil }

// Discard is a Logger that does nothing.
var Discard Logger = discard{}

// FileLogger appends JSONL entries to a file; safe for concurrent use.
type FileLogger struct {
	mu sync.Mutex
	f  *os.File
}

// NewFileLogger creates parent directories and opens path in append mode.
func NewFileLogger(path string) (*FileLogger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("audit: create dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("audit: open: %w", err)
	}
	return &FileLogger{f: f}, nil
}

// Record writes e as one JSON line, truncating Result to 500 runes plus "…".
func (l *FileLogger) Record(e Entry) error {
	if r := []rune(e.Result); len(r) > maxResultRunes {
		e.Result = string(r[:maxResultRunes]) + "…"
	}
	b, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("audit: marshal: %w", err)
	}
	b = append(b, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.f.Write(b); err != nil {
		return fmt.Errorf("audit: write: %w", err)
	}
	return nil
}

// Close closes the underlying file.
func (l *FileLogger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}
