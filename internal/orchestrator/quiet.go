package orchestrator

import "errors"

var (
	// ErrQuietTurn is returned by Quiet for a turn that may not end in
	// silence: one the user started, or one that reads no message.
	ErrQuietTurn = errors.New("orchestrator: only a turn that reads agent messages ends quietly")
	// ErrQuietResult is returned by Quiet when the turn reads something the
	// user may wait for: the answer to a request of the agent, the notice
	// that an agent stopped, or the report of a task.
	ErrQuietResult = errors.New("orchestrator: the turn reads a result")
	// ErrQuietUnanswered is returned by Quiet when the turn reads a request
	// it has not answered yet.
	ErrQuietUnanswered = errors.New("orchestrator: a request is not answered yet")
)

// quietNote goes under a delivered message that may end its turn in
// silence: a notice that asks for nothing.
const quietNote = "(Se nada nesta mensagem for novo para o usuário, chame no_update em vez de escrever uma resposta: o turno termina em silêncio.)"

// quietable reports whether msg, alone, lets its turn end in silence: a
// notice from an agent that asks for no answer and answers no request.
func quietable(msg Message) bool {
	return !msg.ExpectsReply && len(msg.ReplyTo) == 0 && !msg.Answers && !msg.Failed && msg.Report == "" && !msg.Notice
}

// Quiet marks the running turn turnID of the agent at path as one with
// nothing for the user: when it ends well it is not counted as a finished
// run, the agent goes back to idle instead of done, a turn without text is
// not run again, and what the agent writes from here on is not shown (it
// stays in the agent's own history). It is for a turn that only read notices of other agents
// (messages that ask for no answer and answer no request), and requests it
// already answered; anything else is refused, so a result the user waits
// for is never swallowed.
func (m *Manager) Quiet(path string, turnID uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	switch {
	case !ok:
		return ErrUnknownAgent
	case !a.running || a.turnInfo.TurnID != turnID:
		return ErrNoTurn
	case a.turnInfo.FromUser || len(a.delivered) == 0:
		return ErrQuietTurn
	}
	for _, msg := range a.delivered {
		switch {
		case msg.ExpectsReply && !a.answered[msg.From] && !a.answeredIDs[msg.ID]:
			return ErrQuietUnanswered
		case msg.ExpectsReply, quietable(msg):
		default:
			return ErrQuietResult
		}
	}
	a.quiet = true
	m.notifyLocked()
	return nil
}

// QuietTurnNotice is the notice of a turn that ended in silence, with
// nothing for the user.
const QuietTurnNotice = "nada de novo para você: o turno terminou em silêncio"
