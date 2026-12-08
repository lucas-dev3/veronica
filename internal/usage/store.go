// Package usage keeps veronica's own usage history (append-only JSONL), the
// last seen rate-limit windows per account, and the sums shown by /usage.
package usage

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

const maxLineBytes = 64 << 10 // longer lines are skipped on Load

// Record is the usage of one finished turn.
type Record struct {
	At         time.Time `json:"at"`
	Account    string    `json:"account"`
	Agent      string    `json:"agent,omitempty"` // agent path; "" for the flow generator and old lines
	Kind       string    `json:"kind"`
	Model      string    `json:"model"`
	Input      int       `json:"input"`
	Output     int       `json:"output"`
	CacheRead  int       `json:"cache_read"`
	CacheWrite int       `json:"cache_write"`
	CostUSD    float64   `json:"cost_usd"`
}

// Window is the last seen state of one rate-limit window.
type Window struct {
	Utilization float64   `json:"utilization"` // 0..1
	ResetsAt    time.Time `json:"resets_at"`
	Status      string    `json:"status"`
	SeenAt      time.Time `json:"seen_at"`
}

// Limits holds the windows of one account; nil means never seen.
type Limits struct {
	FiveHour *Window `json:"five_hour,omitempty"`
	SevenDay *Window `json:"seven_day,omitempty"`
}

// Store reads and writes the two files. An empty path writes nothing and
// reads as empty.
type Store struct{ Path, LimitsPath string }

// errBadLimits marks a limits file that was read but could not be decoded.
var errBadLimits = errors.New("usage: arquivo de limites ilegível")

// mu keeps the last-byte check and the write together inside this process;
// across processes we rely on the single O_APPEND write.
var mu sync.Mutex

// Append writes r as one line with one write call. If the file does not end
// in a newline (a write cut by a crash), the same call starts a new line.
func (s Store) Append(r Record) error {
	if s.Path == "" {
		return nil
	}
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
	f, err := os.OpenFile(s.Path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() // for the error paths; the success path checks Close below
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.Size() > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], fi.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := f.Write(line); err != nil {
		return err
	}
	return f.Close()
}

// Load returns every record, in file order. A missing file yields an empty
// slice. Bad or oversized lines are skipped.
func (s Store) Load() ([]Record, error) {
	out := []Record{}
	if s.Path == "" {
		return out, nil
	}
	f, err := os.Open(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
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
			if json.Unmarshal(buf, &r) == nil {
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
				return out, nil
			}
			return nil, err
		}
		if !isPrefix {
			handle()
		}
	}
}

// SaveLimits merges l into the account's saved windows, keeping for each
// window the one seen last. A blocking lock on <LimitsPath>.lock covers
// read, merge and write across processes. An unreadable JSON file is
// replaced: its data would be seen again on a later turn.
func (s Store) SaveLimits(account string, l Limits) error {
	if s.LimitsPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.LimitsPath), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.LimitsPath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // closing releases the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}

	all, err := s.Limits()
	if errors.Is(err, errBadLimits) {
		all = map[string]Limits{}
	} else if err != nil {
		return err
	}
	cur := all[account]
	cur.FiveHour = newest(cur.FiveHour, l.FiveHour)
	cur.SevenDay = newest(cur.SevenDay, l.SevenDay)
	all[account] = cur
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return safefile.WriteAtomic(s.LimitsPath, data, ".limits-")
}

func newest(saved, seen *Window) *Window {
	if seen == nil || (saved != nil && seen.SeenAt.Before(saved.SeenAt)) {
		return saved
	}
	return seen
}

// Limits returns the saved windows by account id. A missing file yields an
// empty map.
func (s Store) Limits() (map[string]Limits, error) {
	out := map[string]Limits{}
	if s.LimitsPath == "" {
		return out, nil
	}
	data, err := os.ReadFile(s.LimitsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errBadLimits, s.LimitsPath, err)
	}
	if out == nil { // the file held "null"
		out = map[string]Limits{}
	}
	return out, nil
}

// Stamp changes when either file changes (size and modification time).
func (s Store) Stamp() string {
	stamp := func(path string) string {
		fi, err := os.Stat(path)
		if err != nil {
			return "-"
		}
		return fmt.Sprintf("%d@%d", fi.Size(), fi.ModTime().UnixNano())
	}
	return stamp(s.Path) + " " + stamp(s.LimitsPath)
}
