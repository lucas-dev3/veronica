// Package session persists per-agent conversation history as JSONL.
package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
)

// Store keeps one file per agent at <Dir>/<path>.jsonl, one message per line.
// An agent is identified by its path ("bot" or "empresa/financeiro/analista");
// nested paths live in subdirectories (0700) mirroring the spaces, so two
// agents with the same short name in different spaces share nothing.
//
// Concurrency: Append writes the whole line with a single write call on an
// O_APPEND file, and additionally holds a package-level mutex (Store is a
// plain value type, so the lock cannot live in it) to serialize appends
// within this process.
type Store struct{ Dir string }

var appendMu sync.Mutex

// file returns <Dir>/<agent><ext> after validating agent as a path. It checks
// every space directory between Dir and the file with Lstat and refuses a
// symlink or non-directory there; with create it also makes Dir and the
// missing space directories (0700). Without create, a missing directory is
// fine (the file then simply does not exist).
func (s Store) file(agent, ext string, create bool) (string, error) {
	if !agentdef.ValidPath(agent) {
		return "", fmt.Errorf("session: invalid agent path %q", agent)
	}
	space, _ := agentdef.SplitPath(agent)
	if err := s.spaceDir(space, create); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, filepath.FromSlash(agent)+ext), nil
}

func (s Store) path(agent string) (string, error) { return s.file(agent, ".jsonl", false) }

// spaceDir walks the (already validated) space path under Dir segment by
// segment, refusing symlinks and non-directories, creating missing ones when
// create is set. Dir itself may be a symlink; nothing below it may.
func (s Store) spaceDir(space string, create bool) error {
	if create {
		if err := os.MkdirAll(s.Dir, 0o700); err != nil {
			return fmt.Errorf("session: create dir: %w", err)
		}
	}
	if space == "" {
		return nil
	}
	cur := s.Dir
	for _, seg := range strings.Split(space, "/") {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			if !create {
				return nil
			}
			if err := os.Mkdir(cur, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("session: create dir: %w", err)
			}
			fi, err = os.Lstat(cur)
		}
		if err != nil {
			return fmt.Errorf("session: %w", err)
		}
		if !fi.IsDir() { // a symlink is not a dir under Lstat
			return fmt.Errorf("session: %s is not a directory", cur)
		}
	}
	return nil
}

// Append adds m to the agent's history, creating Dir and the space
// directories (0700) and the file (0600).
func (s Store) Append(agent string, m llm.Message) error {
	if _, err := s.path(agent); err != nil {
		return err
	}
	line, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("session: encode message: %w", err)
	}
	line = append(line, '\n')

	appendMu.Lock()
	defer appendMu.Unlock()
	p, err := s.file(agent, ".jsonl", true)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("session: open %s: %w", p, err)
	}
	prefix, err := repairTail(f)
	if err != nil {
		f.Close()
		return fmt.Errorf("session: repair %s: %w", p, err)
	}
	if _, err := f.Write(append(prefix, line...)); err != nil {
		f.Close()
		return fmt.Errorf("session: write %s: %w", p, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("session: close %s: %w", p, err)
	}
	return nil
}

// repairTail makes the file end on a line boundary. If the last byte is not
// '\n', the unterminated tail is either dropped (invalid JSON: a crash
// mid-write, truncate back to just after the previous newline) or kept
// (complete JSON message, in which case the returned prefix is a "\n" to be
// written together with the next line). It reads backwards in chunks and never
// loads the whole file.
func repairTail(f *os.File) ([]byte, error) {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil || size == 0 {
		return nil, err
	}
	const chunk = 4096
	buf := make([]byte, chunk)
	start := int64(0) // offset just after the last '\n'
	first := true
	for end := size; end > 0 && start == 0; {
		lo := end - chunk
		if lo < 0 {
			lo = 0
		}
		b := buf[:end-lo]
		if _, err := f.ReadAt(b, lo); err != nil {
			return nil, err
		}
		if first {
			first = false
			if b[len(b)-1] == '\n' {
				return nil, nil
			}
		}
		if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
			start = lo + int64(i) + 1
			break
		}
		end = lo
	}
	tail := make([]byte, size-start)
	if _, err := f.ReadAt(tail, start); err != nil {
		return nil, err
	}
	var m llm.Message
	if json.Unmarshal(bytes.TrimSpace(tail), &m) == nil {
		return []byte{'\n'}, nil
	}
	return nil, f.Truncate(start)
}

// Load returns the agent's history; a missing file is an empty history.
// A truncated final line (no trailing newline, invalid JSON) is ignored; any
// other invalid line is an error naming its line number.
func (s Store) Load(agent string) ([]llm.Message, error) {
	p, err := s.path(agent)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var msgs []llm.Message
	r := bufio.NewReader(f)
	for n := 1; ; n++ {
		raw, rerr := r.ReadBytes('\n')
		if rerr != nil && rerr != io.EOF {
			return nil, rerr
		}
		complete := rerr == nil
		line := bytes.TrimSpace(raw)
		if len(line) > 0 {
			var m llm.Message
			if err := json.Unmarshal(line, &m); err != nil {
				if !complete {
					break // crash mid-write on the last line
				}
				return nil, fmt.Errorf("session: %s line %d: %w", p, n, err)
			}
			msgs = append(msgs, m)
		}
		if !complete {
			break
		}
	}
	return msgs, nil
}

// Reset deletes the agent's history and its backend marker; a missing file is not an error.
func (s Store) Reset(agent string) error {
	p, err := s.path(agent)
	if err != nil {
		return err
	}
	appendMu.Lock()
	defer appendMu.Unlock()
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := s.RemoveQuestion(agent); err != nil {
		return err
	}
	mp, err := s.markerPath(agent)
	if err != nil {
		return err
	}
	if err := os.Remove(mp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
