package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

// The memory of an agent: short notes it chose to keep (a correction of
// the user, a preference, a fact of the work), which outlive the
// conversation. They are kept beside the conversation, in one file per
// agent, and move with it; clearing the conversation leaves them.

// memoryExt names the file with the memories of an agent.
const memoryExt = ".memoria.json"

const (
	// MaxMemories is how many notes an agent keeps; MaxEssential how many
	// of them may be essential (read in every turn).
	MaxMemories  = 200
	MaxEssential = 20
	// MaxMemoryRunes is the longest note.
	MaxMemoryRunes = 500
)

// Errors of the memory.
var (
	ErrNoMemory       = errors.New("session: no such memory")
	ErrMemoryFull     = errors.New("session: the memory of the agent is full")
	ErrEssentialFull  = errors.New("session: too many essential memories")
	ErrMemoryTooLong  = errors.New("session: memory too long")
	ErrMemoryEmpty    = errors.New("session: empty memory")
	ErrMemoryRepeated = errors.New("session: the agent already keeps this memory")
	// ErrMemoryCorrupt says the file of the notes cannot be read as notes.
	// Nothing is changed in it: the person repairs or removes it.
	ErrMemoryCorrupt = errors.New("session: the memory file is not valid")
)

// Memory is one note of an agent.
type Memory struct {
	ID        string
	Text      string
	Essential bool `json:",omitempty"`
	At        time.Time
}

type memoryFile struct {
	Next  int // the number of the next id
	Items []Memory
}

var memoryMu sync.Mutex

func (s Store) loadMemory(agent string) (memoryFile, string, error) {
	p, err := s.file(agent, memoryExt, false)
	if err != nil {
		return memoryFile{}, "", err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return memoryFile{Next: 1}, p, nil
	}
	if err != nil {
		return memoryFile{}, "", err
	}
	var f memoryFile
	if err := json.Unmarshal(data, &f); err != nil {
		return memoryFile{}, "", fmt.Errorf("%w: %s: %v", ErrMemoryCorrupt, p, err)
	}
	if f.Next < 1 {
		f.Next = 1
	}
	return f, p, nil
}

func (s Store) saveMemory(agent string, f memoryFile) error {
	p, err := s.file(agent, memoryExt, true)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	return safefile.WriteAtomic(p, data, ".memoria-")
}

// MemoryStamp tells when the notes of agent last changed and how big their
// file is; zero values when it keeps none. It is for a cache: two equal
// stamps mean the same notes.
func (s Store) MemoryStamp(agent string) (time.Time, int64) {
	p, err := s.file(agent, memoryExt, false)
	if err != nil {
		return time.Time{}, 0
	}
	fi, err := os.Stat(p)
	if err != nil {
		return time.Time{}, 0
	}
	return fi.ModTime(), fi.Size()
}

// Memories returns the notes of agent, oldest first; none is not an error.
func (s Store) Memories(agent string) ([]Memory, error) {
	memoryMu.Lock()
	defer memoryMu.Unlock()
	f, _, err := s.loadMemory(agent)
	return f.Items, err
}

// Remember keeps text as a note of agent, seen at now.
func (s Store) Remember(agent, text string, essential bool, now time.Time) (Memory, error) {
	text = strings.Join(strings.Fields(text), " ")
	switch {
	case text == "":
		return Memory{}, ErrMemoryEmpty
	case len([]rune(text)) > MaxMemoryRunes:
		return Memory{}, ErrMemoryTooLong
	}
	memoryMu.Lock()
	defer memoryMu.Unlock()
	f, _, err := s.loadMemory(agent)
	if err != nil {
		return Memory{}, err
	}
	n := 0
	for _, m := range f.Items {
		if strings.EqualFold(m.Text, text) {
			return m, ErrMemoryRepeated
		}
		if m.Essential {
			n++
		}
	}
	switch {
	case len(f.Items) >= MaxMemories:
		return Memory{}, ErrMemoryFull
	case essential && n >= MaxEssential:
		return Memory{}, ErrEssentialFull
	}
	m := Memory{ID: fmt.Sprintf("m%d", f.Next), Text: text, Essential: essential, At: now}
	f.Next++
	f.Items = append(f.Items, m)
	return m, s.saveMemory(agent, f)
}

// Forget removes the note id of agent and returns it.
func (s Store) Forget(agent, id string) (Memory, error) {
	id = strings.TrimSpace(id)
	memoryMu.Lock()
	defer memoryMu.Unlock()
	f, _, err := s.loadMemory(agent)
	if err != nil {
		return Memory{}, err
	}
	for i, m := range f.Items {
		if m.ID == id {
			f.Items = append(f.Items[:i], f.Items[i+1:]...)
			return m, s.saveMemory(agent, f)
		}
	}
	return Memory{}, ErrNoMemory
}

// DropMemories removes every note of agent; none is not an error.
func (s Store) DropMemories(agent string) error {
	memoryMu.Lock()
	defer memoryMu.Unlock()
	p, err := s.file(agent, memoryExt, false)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
