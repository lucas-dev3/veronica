package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/safefile"
)

// The conversations of an agent that were cleared. Clearing a conversation
// takes it out of the agent's context, not off the disk: it goes to the end
// of one file beside the conversation, so the agent can still search its
// own past work (history_search). The file keeps the newest maxArchiveBytes
// and moves with the conversation; deleting the agent with its history
// removes it.

const (
	archiveExt      = ".antigas.log"
	maxArchiveBytes = 4 << 20
	// ArchiveMarkRole is the role of the line that opens each cleared
	// conversation in the file; its text says when it was cleared.
	ArchiveMarkRole = "arquivo"
)

// ClearedByUser and ClearedByAgent are how a conversation was put away, as
// the line that opens it in the file says.
const (
	ClearedByUser  = "conversa encerrada com /clear"
	ClearedByAgent = "conversa guardada a pedido do próprio agente (start_new_chat)"
)

// Clear takes the conversation of agent out of use, as /clear does: it is
// appended to the file of cleared conversations and then removed (Reset).
func (s Store) Clear(agent string, now time.Time) error {
	return s.ClearAs(agent, now, ClearedByUser)
}

// ClearAs is Clear with how the conversation was put away (ClearedBy…).
func (s Store) ClearAs(agent string, now time.Time, how string) error {
	p, err := s.path(agent)
	if err != nil {
		return err
	}
	appendMu.Lock()
	data, err := os.ReadFile(p)
	if err == nil && len(bytes.TrimSpace(data)) > 0 {
		err = s.archiveLocked(agent, data, now, how)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	appendMu.Unlock()
	if err != nil {
		return err
	}
	// The summary that opened this conversation goes with it.
	if err := s.DropCarry(agent); err != nil {
		return err
	}
	return s.Reset(agent)
}

// archiveLocked appends one cleared conversation, with appendMu held.
func (s Store) archiveLocked(agent string, conv []byte, now time.Time, how string) error {
	ap, err := s.file(agent, archiveExt, true)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(ap)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	mark, err := json.Marshal(llm.Message{Role: ArchiveMarkRole, At: now,
		Blocks: []llm.Block{{Text: how + " em " + now.Local().Format("02/01/2006 15:04")}}})
	if err != nil {
		return err
	}
	if len(conv) > 0 && conv[len(conv)-1] != '\n' {
		conv = append(conv, '\n')
	}
	all := append(append(append(old, mark...), '\n'), conv...)
	if over := len(all) - maxArchiveBytes; over > 0 {
		// The oldest lines go, whole.
		if i := bytes.IndexByte(all[over:], '\n'); i >= 0 {
			all = all[over+i+1:]
		} else {
			all = nil
		}
	}
	// Atomic: veronica closing in the middle never leaves half a file.
	return safefile.WriteAtomic(ap, all, ".antigas-")
}

// LoadArchive returns the cleared conversations of agent, oldest first,
// each opened by a message of role ArchiveMarkRole. A line that cannot be
// read is skipped; no file is an empty result.
func (s Store) LoadArchive(agent string) ([]llm.Message, error) {
	p, err := s.file(agent, archiveExt, false)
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
	for {
		raw, rerr := r.ReadBytes('\n')
		if line := bytes.TrimSpace(raw); len(line) > 0 {
			var m llm.Message
			if json.Unmarshal(line, &m) == nil {
				msgs = append(msgs, m)
			}
		}
		if rerr == io.EOF {
			return msgs, nil
		}
		if rerr != nil {
			return msgs, rerr
		}
	}
}

// Purge removes everything kept for agent: the conversation (Reset), the
// cleared conversations and the memories.
func (s Store) Purge(agent string) error {
	if err := s.Reset(agent); err != nil {
		return err
	}
	if err := s.DropMemories(agent); err != nil {
		return err
	}
	if err := s.DropCarry(agent); err != nil {
		return err
	}
	p, err := s.file(agent, archiveExt, false)
	if err != nil {
		return err
	}
	appendMu.Lock()
	defer appendMu.Unlock()
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
