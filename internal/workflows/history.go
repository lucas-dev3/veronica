package workflows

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

// Outcomes of a finished flow run.
const (
	OutcomeOK      = "ok"
	OutcomeFailed  = "falha"
	OutcomeStopped = "parada"
)

const (
	historyMaxSize   = 5 << 20 // rotate above 5 MB
	historyMaxRunes  = 200
	historyMaxLineSz = 64 << 10 // longer lines are skipped on read
)

// RunRecord is one finished flow execution. It deliberately has no field for
// step result text: that content must never be persisted. Duration is
// serialized in nanoseconds.
type RunRecord struct {
	Flow      string        `json:"flow"`
	Started   time.Time     `json:"started"`
	Duration  time.Duration `json:"duration"`
	Outcome   string        `json:"outcome"`
	StoppedAt string        `json:"stopped_at,omitempty"`
	Err       string        `json:"err,omitempty"`
}

// History is an append-only JSONL log at Path (supplied by config, not by
// user input).
type History struct {
	Path    string
	maxSize int64 // test seam; zero means the 5 MB default
}

// historyMu serializes rotate+append inside this process; across processes we
// rely on the single O_APPEND write.
var historyMu sync.Mutex

func (h History) limit() int64 {
	if h.maxSize > 0 {
		return h.maxSize
	}
	return historyMaxSize
}

// cleanField drops control characters (including CR/LF) and cuts to 200 runes.
func cleanField(v string) string {
	out := make([]rune, 0, len(v))
	for _, r := range v {
		if unicode.IsControl(r) {
			continue
		}
		out = append(out, r)
		if len(out) == historyMaxRunes {
			break
		}
	}
	return string(out)
}

// Append writes r as one line with one write call, rotating first if the file
// is above the size threshold.
func (h History) Append(r RunRecord) error {
	switch r.Outcome {
	case OutcomeOK, OutcomeFailed, OutcomeStopped:
	default:
		return fmt.Errorf("histórico: desfecho desconhecido %q", escapeText(r.Outcome))
	}
	r.Flow = cleanField(r.Flow)
	r.StoppedAt = cleanField(r.StoppedAt)
	r.Err = cleanField(r.Err)
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	historyMu.Lock()
	defer historyMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(h.Path), 0o700); err != nil {
		return err
	}
	if fi, err := os.Stat(h.Path); err == nil && fi.Size() > h.limit() {
		if err := os.Rename(h.Path, h.Path+".1"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(h.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Recent returns the newest n records, oldest first. A missing file yields an
// empty slice. Bad or oversized lines are skipped.
func (h History) Recent(n int) ([]RunRecord, error) {
	out := []RunRecord{}
	if n <= 0 {
		return out, nil
	}
	f, err := os.Open(h.Path)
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
			var r RunRecord
			if json.Unmarshal(buf, &r) == nil {
				out = append(out, r)
			}
		}
		buf, tooLong = buf[:0], false
	}
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(chunk) > 0 && !tooLong {
			if len(buf)+len(chunk) > historyMaxLineSz {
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
	if len(out) > n {
		out = append([]RunRecord(nil), out[len(out)-n:]...)
	}
	return out, nil
}
