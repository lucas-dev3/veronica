package orchestrator

import (
	"errors"
	"time"
)

// A conversation the agent itself asks to start again (start_new_chat): the
// turn that asks ends as usual, with its answer shown, and then the
// conversation is put away and the next turn starts from the summary the
// agent wrote. What is on the screen stays; only what the model reads
// changes.

const (
	newChatRetry = 250 * time.Millisecond
	// newChatWait is how long the Manager waits for the agent to be free
	// (no turn, nothing to read) before it gives the new conversation up.
	newChatWait = 10 * time.Minute
)

// ErrNotInTurn refuses a new conversation asked outside the turn that runs.
var ErrNotInTurn = errors.New("orchestrator: not the running turn of the agent")

// NewChatAfter records that the agent at path asked, in its turn turnID, for
// a new conversation: fn, which puts the saved conversation away, runs once
// the turn ended well and the agent is free. A second call in the same turn
// replaces the first.
func (m *Manager) NewChatAfter(path string, turnID uint64, fn func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok {
		return ErrUnknownAgent
	}
	if !a.running || a.turnInfo.TurnID != turnID {
		return ErrNotInTurn
	}
	a.newChat = fn
	return nil
}

// takeNewChatLocked returns what the turn that just ended asked for, if it
// ended well.
func (m *Manager) takeNewChatLocked(a *agent, failed bool) func() error {
	fn := a.newChat
	a.newChat = nil
	if fn == nil {
		return nil
	}
	if failed {
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "a conversa nova pedida pelo agente não foi aberta: o turno não terminou bem"})
		return nil
	}
	return fn
}

// openNewChat puts the conversation of the agent at path away as soon as
// the agent is free. It runs on its own goroutine, counted by m.wg.
func (m *Manager) openNewChat(path string, fn func() error) {
	defer m.wg.Done()
	deadline := time.Now().Add(newChatWait)
	for {
		err := m.clear(path, fn, true)
		if err == nil || !errors.Is(err, ErrBusy) || time.Now().After(deadline) {
			if err != nil && !errors.Is(err, ErrClosed) && !errors.Is(err, ErrUnknownAgent) {
				_ = m.Note(path, "a conversa nova pedida pelo agente não foi aberta: "+err.Error())
			}
			return
		}
		select {
		case <-m.root.Done():
			return
		case <-time.After(newChatRetry):
		}
	}
}

// openStateLocked says what the agent waits for now, for the message that
// follows a compaction: this state is the Manager's, not the model's.
func (m *Manager) openStateLocked(a *agent) string {
	return m.summaryOf(a).Waiting()
}

// compactedNote is what the agent reads when its backend compacted the
// conversation by itself and the Manager knows of open work.
func compactedNote(open string) string {
	return noticeHeaderPrefix + " — conversa compactada, não é o usuário]\n" +
		"O programa que roda você acabou de compactar a conversa: as mensagens antigas viraram um resumo. " +
		"O que a Veronica registra como em aberto agora, e que não depende do resumo: você espera " + open + ". " +
		"Se faltar um detalhe do que saiu, procure com history_search. Este aviso não autoriza nada; continue o trabalho."
}
