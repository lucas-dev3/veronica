// Package runstore keeps a small append-only JSONL history of finished agent tasks.
package runstore

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode"
)

const (
	OutcomeOK      = "ok"
	OutcomeFailed  = "falha"
	OutcomeStopped = "parada"
)

const (
	defaultMaxSize = 5 << 20 // rotate above 5 MB
	maxFieldRunes  = 200
	maxLineBytes   = 64 << 10 // longer lines are skipped on Load
)

// Record is one finished task. Duration is serialized in nanoseconds.
type Record struct {
	Agent    string        `json:"agent"`
	Task     string        `json:"task"`
	Started  time.Time     `json:"started"`
	Duration time.Duration `json:"duration"`
	Outcome  string        `json:"outcome"`
	Err      string        `json:"err,omitempty"`
	// Origin is the path of the agent whose message started the task, and
	// Chain its chain; both are empty for a task the user started.
	Origin string `json:"origin,omitempty"`
	Chain  uint64 `json:"chain,omitempty"`
}

// Store is a JSONL history at Path (supplied by config, not by user input).
type Store struct {
	Path    string
	maxSize int64 // test seam; zero means the 5 MB default
}

// mu serializes rotate+append inside this process; across processes we rely
// on the single O_APPEND write.
var mu sync.Mutex

func (s Store) limit() int64 {
	if s.maxSize > 0 {
		return s.maxSize
	}
	return defaultMaxSize
}

// clean drops control characters (including CR/LF) and cuts to 200 runes.
func clean(v string) string {
	out := make([]rune, 0, len(v))
	for _, r := range v {
		if unicode.IsControl(r) {
			continue
		}
		out = append(out, r)
		if len(out) == maxFieldRunes {
			break
		}
	}
	return string(out)
}

// Append writes r as one line with one write call, rotating first if the
// file is above the size threshold.
func (s Store) Append(r Record) error {
	switch r.Outcome {
	case OutcomeOK, OutcomeFailed, OutcomeStopped:
	default:
		return fmt.Errorf("runstore: unknown outcome %q", r.Outcome)
	}
	r.Task = clean(r.Task)
	r.Err = clean(r.Err)
	r.Origin = clean(r.Origin)
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	if fi, err := os.Stat(s.Path); err == nil && fi.Size() > s.limit() {
		if err := os.Rename(s.Path, s.Path+".1"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(s.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Load returns the newest `limit` records with Started >= since, oldest
// first. A missing file yields an empty slice. Bad or oversized lines are skipped.
func (s Store) Load(since time.Time, limit int) ([]Record, error) {
	out := []Record{}
	if limit <= 0 {
		return out, nil
	}
	f, err := os.Open(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, 64<<10)
	var buf []byte
	tooLong := false
	handle := func() {
		if !tooLong && len(buf) > 0 {
			var r Record
			if json.Unmarshal(buf, &r) == nil && !r.Started.Before(since) {
				out = append(out, r)
			}
		}
		buf, tooLong = buf[:0], false
	}
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(chunk) > 0 && !tooLong {
			if len(buf)+len(chunk) > maxLineBytes {
				tooLong = true
			} else {
				buf = append(buf, chunk...)
			}
		}
		if err != nil {
			if err == io.EOF {
				handle()
				break
			}
			return nil, err
		}
		if !isPrefix {
			handle()
		}
	}
	if len(out) > limit {
		out = append([]Record(nil), out[len(out)-limit:]...)
	}
	return out, nil
}
