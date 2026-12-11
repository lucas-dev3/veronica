package orchestrator

import (
	"errors"
	"slices"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
)

var (
	// ErrNoTurn is returned by Ask when the turn it names is not running.
	ErrNoTurn = errors.New("orchestrator: the turn is not running")
	// ErrAlreadyAsked is returned by the second Ask of a turn.
	ErrAlreadyAsked = errors.New("orchestrator: the turn already asked")
)

// QuestionStore keeps the question each agent waits on, so it survives a
// restart. Agents are named by path.
type QuestionStore interface {
	LoadQuestion(path string) (ask.Pending, bool, error)
	SaveQuestion(path string, p ask.Pending) error
	RemoveQuestion(path string) error
}

// discardedNote is what a sender that waited for the result is told when the
// user discards the question.
const discardedNote = "o usuário descartou a pergunta; não haverá resultado para este pedido"

// Ask records the questions of the running turn turnID of the agent at path.
// They take effect when the turn ends well: the agent then waits for the
// user (StateAsking) without holding a slot.
func (m *Manager) Ask(path string, turnID uint64, qs []ask.Question) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	switch {
	case !ok:
		return ErrUnknownAgent
	case !a.running || a.turnInfo.TurnID != turnID:
		return ErrNoTurn
	case a.asked != nil:
		return ErrAlreadyAsked
	}
	a.asked = slices.Clone(qs)
	a.addLine(Line{At: m.o.Now(), Kind: LineAsk, Text: ask.Text(qs)})
	m.notifyLocked()
	return nil
}

// savedQuestions reads the pending question of every agent of defs not
// listed yet. One that cannot be read is ignored.
func (m *Manager) savedQuestions(defs []agentdef.Definition) map[string]ask.Pending {
	if m.o.Questions == nil {
		return nil
	}
	var unknown []string
	m.mu.Lock()
	for _, d := range defs {
		if _, ok := m.agents[d.Key()]; !ok {
			unknown = append(unknown, d.Key())
		}
	}
	m.mu.Unlock()
	out := map[string]ask.Pending{}
	for _, key := range unknown {
		if p, ok, err := m.o.Questions.LoadQuestion(key); ok && err == nil {
			out[key] = p
		}
	}
	return out
}

// carryInbox gives the messages held for a moved agent to its new path.
func (m *Manager) carryInbox(path string, held []Message) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok || len(held) == 0 {
		return
	}
	for i := range held {
		held[i].To = path
	}
	a.inbox = append(held, a.inbox...)
	if !a.running && !a.hasPending && !a.inboxQueued {
		m.scheduleInboxLocked(a) // a no-op while it waits on the user
	}
	m.notifyLocked()
}

// repoint follows an agent that changed path from from to to: the questions
// that owe it a result and the messages it sent that still wait name the new
// one. to "" (a delete) or equal to from changes nothing.
func (m *Manager) repoint(from, to string) {
	if to == "" || to == from {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.agents {
		for i := range a.inbox {
			if a.inbox[i].From == from {
				a.inbox[i].From = to
			}
		}
		// A releasing entry may be the old path of a renamed space: saving it
		// would write back where its files were.
		if a.question == nil || a.releasing || !slices.Contains(a.question.Waiting, from) {
			continue
		}
		p := *a.question
		p.Waiting = slices.Clone(p.Waiting)
		p.Waiting[slices.Index(p.Waiting, from)] = to
		a.question = &p
		if m.o.Questions != nil {
			if err := m.o.Questions.SaveQuestion(a.def.Key(), p); err != nil {
				m.questionNoteLocked(a, "a pergunta não foi gravada", err)
			}
		}
	}
}

// awaiting are the agents still owed the result of a's turn: those that
// waited on the question it answers and the senders of its delivery that
// expect a reply, less the ones the turn already sent a message to.
func (a *agent) awaiting() []string {
	return slices.DeleteFunc(a.owed(), func(from string) bool { return a.answered[from] || a.settled(from) })
}

// owed are the agents that asked for the result of a's turn, whether or not
// the turn already sent them a message.
func (a *agent) owed() []string {
	var out []string
	add := func(from string) {
		if !slices.Contains(out, from) {
			out = append(out, from)
		}
	}
	if a.question != nil {
		for _, w := range a.question.Waiting {
			add(w)
		}
	}
	for _, d := range a.delivered {
		if d.ExpectsReply {
			add(d.From)
		}
	}
	return out
}

// askingLocked makes qs, asked by the turn that just ended, a's pending
// question.
func (m *Manager) askingLocked(a *agent, qs []ask.Question) {
	p := &ask.Pending{Questions: qs, Waiting: a.awaiting(), At: m.o.Now()}
	a.question = p
	a.state = StateAsking
	if m.o.Questions != nil {
		if err := m.o.Questions.SaveQuestion(a.def.Key(), *p); err != nil {
			m.questionNoteLocked(a, "a pergunta não foi gravada", err)
		}
	}
}

// dropQuestionLocked forgets a's pending question, in memory and on disk.
func (m *Manager) dropQuestionLocked(a *agent) {
	a.question = nil
	if m.o.Questions != nil {
		if err := m.o.Questions.RemoveQuestion(a.def.Key()); err != nil {
			m.questionNoteLocked(a, "a pergunta não foi apagada do disco", err)
		}
	}
}

func (m *Manager) questionNoteLocked(a *agent, what string, err error) {
	text := what + ": " + strings.ReplaceAll(err.Error(), "\n", " ")
	a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: capRunes(text, maxToolLineRunes)})
}

// discardLocked drops a's question without an answer: the agent goes idle
// and whoever waited for the result is told there will be none.
func (m *Manager) discardLocked(a *agent) {
	waiting := a.question.Waiting
	m.dropQuestionLocked(a)
	a.state, a.task = StateIdle, ""
	a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "pergunta descartada"})
	for _, to := range waiting {
		m.chainSeq++
		err := m.replyLocked(Message{From: a.def.Key(), To: to, Text: discardedNote,
			Chains: []uint64{m.chainSeq}})
		if err != nil {
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "aviso a " + to + " não entregue: " + err.Error()})
		}
	}
}

// holding reports that a waits for the user and starts nothing on its own:
// agent messages stay in its inbox.
func (a *agent) holding() bool { return a.question != nil && !a.running }
