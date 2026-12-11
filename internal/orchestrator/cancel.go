package orchestrator

import (
	"slices"
	"strings"
)

// Cancelled is what Cancel did.
type Cancelled struct {
	// Dropped is how many messages of the requester left the agent's queue
	// before being read.
	Dropped int
	// Stopped is true when the agent's running turn worked only on what was
	// cancelled, and was stopped.
	Stopped bool
	// Released is true when the agent's running turn also works for someone
	// else: it goes on, but no longer owes the requester an answer. Told
	// says whether the agent was told so in the middle of the turn.
	Released, Told bool
	// Also are the agents whose work for the stopped turn was cancelled in
	// turn: the requests that turn had made.
	Also []string
}

// sent is a request the running turn of an agent made, kept so that
// cancelling the turn cancels what it asked for.
type sent struct {
	to, id string
}

// Cancel takes back what the agent at from asked of the agent at to: the
// request id, or every request of from when id is "". Only from's own
// requests are touched; work the user or another agent started goes on.
//
// What still waits to be read is dropped. A running turn that works on
// nothing else is stopped, and so are the requests it had made to other
// agents (and theirs). A turn that also serves someone else goes on, without
// owing from an answer. No chain is cut: unlike the user's Stop, this is one
// agent withdrawing its own request.
func (m *Manager) Cancel(from, to, id string) (Cancelled, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch _, ok := m.agents[to]; {
	case m.closed:
		return Cancelled{}, ErrClosed
	case !ok && m.broken[to]:
		return Cancelled{}, brokenAgentError(to)
	case !ok:
		return Cancelled{}, ErrUnknownAgent
	}
	res := m.cancelLocked(from, to, id, map[string]bool{from: true})
	if f, ok := m.agents[from]; ok {
		m.unwaitLocked(f, to, id) // an answer that waited for this request
	}
	m.sweepGroupsLocked() // an agent that no longer owes an answer frees its group
	m.notifyLocked()
	return res, nil
}

// cancelLocked is Cancel with m.mu held. seen are the agents whose turn must
// not be stopped by the cascade: the one that cancels, and those already
// stopped (two agents that asked each other would otherwise go round).
func (m *Manager) cancelLocked(from, to, id string, seen map[string]bool) Cancelled {
	var res Cancelled
	a, ok := m.agents[to]
	if !ok {
		return res
	}
	mine := func(msg Message) bool { return msg.From == from && !msg.Notice && (id == "" || msg.ID == id) }
	count := func(msgs []Message) (n int) {
		for _, msg := range msgs {
			if mine(msg) {
				n++
			}
		}
		return n
	}
	// An answer to from that a held for later is no longer owed.
	for i := range a.held {
		a.held[i].Requests = slices.DeleteFunc(a.held[i].Requests, func(msg Message) bool {
			if mine(msg) {
				res.Dropped++
				return true
			}
			return false
		})
	}
	a.held = slices.DeleteFunc(a.held, func(d HeldDebt) bool { return len(d.Requests) == 0 })
	if n := count(a.inbox) + count(a.steers); n > 0 {
		res.Dropped += n
		a.steers = slices.DeleteFunc(a.steers, mine)
		m.keepInboxLocked(a, func(msg Message) bool { return !mine(msg) })
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: from + " cancelou um pedido que esperava na fila"})
	}
	// A question asked on behalf of from: the user may still answer it, but
	// the answer is no longer owed to from. Without an id only, since the
	// question does not say which request it serves.
	if id == "" && !a.running && a.question != nil && slices.Contains(a.question.Waiting, from) {
		p := *a.question
		p.Waiting = slices.DeleteFunc(slices.Clone(p.Waiting), func(w string) bool { return w == from })
		a.question = &p
		if m.o.Questions != nil {
			if err := m.o.Questions.SaveQuestion(a.def.Key(), p); err != nil {
				m.questionNoteLocked(a, "a pergunta não foi gravada", err)
			}
		}
		res.Dropped++
	}
	if !a.running || count(a.delivered) == 0 {
		return res
	}
	if count(a.delivered) == len(a.delivered) && !seen[to] {
		// The turn works on nothing else: stop it, and what it asked for.
		seen[to] = true
		res.Stopped = true
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: from + " cancelou o pedido: o turno foi interrompido"})
		asked := a.sent
		a.sent = nil
		a.cancel()
		for _, s := range asked {
			sub := m.cancelLocked(to, s.to, s.id, seen)
			if sub.Dropped > 0 || sub.Stopped || sub.Released {
				res.Also = appendNew(res.Also, s.to)
			}
			for _, also := range sub.Also {
				res.Also = appendNew(res.Also, also)
			}
		}
		return res
	}
	// The turn also works for someone else: it goes on, owing from nothing.
	var gone []Ref
	for _, msg := range a.delivered {
		if mine(msg) {
			gone = append(gone, Ref{ID: msg.ID, Excerpt: excerpt(msg.Text)})
		}
	}
	a.delivered = slices.DeleteFunc(a.delivered, mine)
	res.Released = true
	a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: from + " cancelou um pedido deste turno; o turno continua pelos outros"})
	if a.steersLocked() {
		a.steerLocked(Message{From: from, To: to, Notice: true, Text: cancelNote(from, gone)})
		res.Told = true
	}
	return res
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// cancelNote is what an agent reads in the middle of a turn when one of the
// requests it works on was cancelled and the others stand.
func cancelNote(from string, refs []Ref) string {
	what := strings.TrimSuffix(refLine("o pedido", "os pedidos", refs), "\n")
	if what == "" {
		what = "o pedido que fez a você"
	}
	return noticeHeaderPrefix + " — não é o usuário]\n" + from + " cancelou " + what + ". " +
		"Pare o que fazia só para isso e não responda a " + from + " sobre isso. Continue o restante do trabalho deste turno."
}
