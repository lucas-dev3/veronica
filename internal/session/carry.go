package session

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

// The summary an agent wrote when it asked for a new conversation
// (start_new_chat): it is read at the start of that conversation, in the
// place of the one put away. It is kept beside the conversation, moves with
// it, and goes when the conversation is cleared.

const carryExt = ".resumo.txt"

// MaxCarryRunes is the longest summary.
const MaxCarryRunes = 6000

// SaveCarry keeps text as the summary that opens the conversation of agent.
func (s Store) SaveCarry(agent, text string) error {
	p, err := s.file(agent, carryExt, true)
	if err != nil {
		return err
	}
	return safefile.WriteAtomic(p, []byte(strings.TrimSpace(text)+"\n"), ".resumo-")
}

// Carry returns the summary that opens the conversation of agent; "" when
// there is none or it cannot be read.
func (s Store) Carry(agent string) string {
	p, err := s.file(agent, carryExt, false)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// DropCarry removes the summary of agent; none is not an error.
func (s Store) DropCarry(agent string) error {
	p, err := s.file(agent, carryExt, false)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
