package orchestrator

import (
	"slices"
	"strings"
)

// A held answer. An agent that answers the request of another agent may
// itself need somebody else: it asks a third agent, or opens tasks, and
// ends its turn to wait. That turn has no result yet, so its final text
// ("I am waiting for X") is not sent to whoever asked: the answer is held.
// It comes back to the turn that reads the last result the agent waited
// for, which is told whom it owes; that turn answers with send_message, or
// its final text is sent in its place, as with any request.

// HeldWait is a request the agent sent whose answer a held answer waits
// for.
type HeldWait struct {
	To, ID string
}

// HeldDebt is the answer to Requests, held until what the agent waits for
// arrives.
type HeldDebt struct {
	// Requests are the requests of other agents left without an answer.
	Requests []Message
	// Waits are the requests the agent made that are not answered yet.
	Waits []HeldWait `json:",omitempty"`
	// Tasks is set while the agent waits for the reports of its tasks.
	Tasks bool `json:",omitempty"`
	// Chains are the chains of the turn that left the answer held: a Stop
	// that cuts one of them ends the wait.
	Chains []uint64 `json:",omitempty"`
}

// TaskStarted notes that the running turn turnID of the agent at path gave
// work to a task of its own: a report comes later, and what the turn owes
// other agents waits for it.
func (m *Manager) TaskStarted(path string, turnID uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.agents[path]; ok && a.running && a.turnInfo.TurnID == turnID {
		a.tasksStarted = true
	}
}

// answersWait reports whether msg, which the agent now reads, is the answer
// to w: the reply of w.To to that request, the notice that w.To stopped, or
// a message w.To sent without saying which request it answers.
func answersWait(w HeldWait, msg Message) bool {
	if msg.From != w.To || msg.Report != "" {
		return false
	}
	if len(msg.ReplyTo) == 0 {
		return msg.Failed || msg.Answers
	}
	return slices.ContainsFunc(msg.ReplyTo, func(r Ref) bool { return r.ID == w.ID })
}

// holdAnswerLocked holds the answers the finished turn of a owes when the
// turn left work open: a request to another agent that is not answered yet,
// or a task. It reports whether anything was held; the turn's final text is
// then not sent to anybody.
func (m *Manager) holdAnswerLocked(a *agent) bool {
	owing := a.awaiting()
	if len(owing) == 0 || a.turnInfo.FromUser {
		return false
	}
	var waits []HeldWait
	for _, s := range a.sent {
		w := HeldWait{To: s.to, ID: s.id}
		if !slices.ContainsFunc(a.delivered, func(msg Message) bool { return answersWait(w, msg) }) {
			waits = append(waits, w)
		}
	}
	if len(waits) == 0 && !a.tasksStarted {
		return false
	}
	var reqs []Message
	for _, d := range a.delivered {
		if d.ExpectsReply && slices.Contains(owing, d.From) && (d.ID == "" || !a.answeredIDs[d.ID]) {
			reqs = append(reqs, d)
		}
	}
	if len(reqs) == 0 { // owed through a question only: nothing to hold it by
		return false
	}
	a.held = append(a.held, HeldDebt{Requests: reqs, Waits: waits, Tasks: a.tasksStarted, Chains: slices.Clone(a.turnInfo.Chains)})
	a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "a resposta a " + strings.Join(owing, ", ") + " fica em espera até o resultado chegar"})
	return true
}

// dueLocked takes from a's held answers the ones that msgs, which a now
// reads, complete, and returns their requests: the turn that reads msgs
// owes them.
func (a *agent) dueLocked(msgs []Message) []Message {
	if len(a.held) == 0 {
		return nil
	}
	// The answers of a request sent to several agents come together.
	group := map[string]bool{}
	for _, msg := range msgs {
		if msg.GroupNote != "" {
			for _, r := range msg.ReplyTo {
				group[r.ID] = true
			}
		}
	}
	var due []Message
	var kept []HeldDebt
	for _, d := range a.held {
		d.Waits = slices.DeleteFunc(slices.Clone(d.Waits), func(w HeldWait) bool {
			return group[w.ID] || slices.ContainsFunc(msgs, func(msg Message) bool { return answersWait(w, msg) })
		})
		// The last report of the tasks says that no other works.
		if d.Tasks && slices.ContainsFunc(msgs, func(msg Message) bool { return msg.Report != "" && !msg.More }) {
			d.Tasks = false
		}
		if len(d.Waits) == 0 && !d.Tasks {
			due = append(due, d.Requests...)
			continue
		}
		kept = append(kept, d)
	}
	a.held = kept
	return due
}

// heldNote tells the turn that reads the awaited result which requests it
// still owes an answer to.
func heldNote(reqs []Message) string {
	if len(reqs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(noticeHeaderPrefix + " — não é o usuário]\n")
	b.WriteString("Você ainda deve a resposta a ")
	for i, r := range reqs {
		if i > 0 {
			b.WriteString("; a ")
		}
		b.WriteString(r.From)
		if r.ID != "" {
			b.WriteString(", pedido " + r.ID)
		}
		b.WriteString(` ("` + excerpt(r.Text) + `")`)
	}
	b.WriteString(". Ela ficou em espera enquanto você aguardava o resultado que chegou neste turno. " +
		"Conclua o pedido com o que chegou e envie a resposta final a quem pediu com send_message (replyTo com o id do pedido), " +
		"em Situação, Resultado e Evidência; ou termine o turno com ela em texto, que será enviada no seu lugar. " +
		"Se antes for preciso pedir mais alguma coisa a outro agente ou a uma tarefa, peça: a resposta continua em espera. " +
		"O usuário só lê o que você escrever a ele; o agente que pediu só lê o que for enviado a ele.")
	return b.String()
}

// unwaitLocked ends the wait of a's held answers for the request id it made
// to the agent at to (every request to it when id is ""): a cancelled it.
// An answer left waiting for nothing goes to the running turn of a, or,
// with none, its requester is told that no answer comes.
func (m *Manager) unwaitLocked(a *agent, to, id string) {
	var kept []HeldDebt
	var due []Message
	for _, d := range a.held {
		d.Waits = slices.DeleteFunc(slices.Clone(d.Waits), func(w HeldWait) bool { return w.To == to && (id == "" || w.ID == id) })
		if len(d.Waits) == 0 && !d.Tasks {
			due = append(due, d.Requests...)
			continue
		}
		kept = append(kept, d)
	}
	a.held = kept
	if len(due) == 0 {
		return
	}
	if a.running {
		a.delivered = append(a.delivered, due...)
		if a.steersLocked() {
			a.steers = append(a.steers, Message{To: a.def.Key(), Text: heldNote(due), Notice: true})
		}
		return
	}
	m.tellHeldLocked(a, due, nil, "cancelei o trabalho de que a resposta dependia", false)
}

// tellHeldLocked tells the requester of each of reqs, held answers of a
// that will not come, why. An agent whose own turn a Stop cancelled (it
// worked in a chain of cut) is not told.
func (m *Manager) tellHeldLocked(a *agent, reqs []Message, cut map[uint64]bool, why string, stopped bool) {
	var order []string
	about := map[string][]Ref{}
	for _, r := range reqs {
		if _, seen := about[r.From]; !seen {
			order = append(order, r.From)
			about[r.From] = nil
		}
		if r.ID != "" {
			about[r.From] = append(about[r.From], Ref{ID: r.ID, Excerpt: excerpt(r.Text)})
		}
	}
	for _, to := range order {
		r, ok := m.agents[to]
		if !ok || m.closed || (r.running && anyIn(r.turnInfo.Chains, cut)) {
			continue
		}
		m.chainSeq++
		msg := Message{From: a.def.Key(), To: to, Text: why, Chains: []uint64{m.chainSeq}, Failed: true, Stopped: stopped, ReplyTo: about[to]}
		if m.checkDeliverLocked(msg, true) == nil {
			m.acceptLocked(msg)
		}
	}
}

// dropHeldLocked ends the held answers of every agent whose wait a Stop cut
// (the chains of cut): what they waited for will not come. Each requester
// is told that the user stopped the work.
func (m *Manager) dropHeldLocked(cut map[uint64]bool) {
	paths := make([]string, 0, len(m.agents))
	for p, a := range m.agents {
		if len(a.held) > 0 {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		a := m.agents[p]
		var kept []HeldDebt
		var gone []Message
		for _, d := range a.held {
			if anyIn(d.Chains, cut) {
				gone = append(gone, d.Requests...)
				continue
			}
			kept = append(kept, d)
		}
		a.held = kept
		m.tellHeldLocked(a, gone, cut, "o usuário interrompeu o trabalho de que a resposta dependia", true)
	}
}

// BackgroundEnd is how the commands an agent ran in the background ended
// with no report.
type BackgroundEnd int

const (
	// BackgroundByUser: the user killed them (/stop).
	BackgroundByUser BackgroundEnd = iota
	// BackgroundByAgent: the agent killed the last one (stop_background).
	BackgroundByAgent
	// BackgroundLost: veronica closed while they ran.
	BackgroundLost
)

// BackgroundStopped ends the wait of the held answers of the agent at path
// for its commands in the background: none runs any more, and no report
// comes. tasksWork says a task of the agent still works, whose report the
// answers keep waiting for.
//
// With a report still to be read, that report becomes the last one and
// brings them. With a turn of the agent running (it killed the command
// itself), the answers come back to that turn, which is told whom it owes.
// With neither, they are not owed any more: each requester is told why. An
// answer that also waits for another agent keeps waiting for it.
func (m *Manager) BackgroundStopped(path string, tasksWork bool, how BackgroundEnd) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok || tasksWork {
		return
	}
	// A report still to be read (of a task or a command that ended before)
	// is now the last one: the turn that reads it answers, with its result.
	for i := len(a.inbox) - 1; i >= 0; i-- {
		if a.inbox[i].Report != "" {
			a.inbox[i].More = false
			m.notifyLocked()
			return
		}
	}
	if a.running && how == BackgroundByAgent {
		a.tasksStarted = false // nothing of this turn is awaited either
	}
	if len(a.held) == 0 {
		return
	}
	var kept []HeldDebt
	var gone []Message
	for _, d := range a.held {
		if d.Tasks && len(d.Waits) == 0 {
			gone = append(gone, d.Requests...)
			continue
		}
		d.Tasks = false // what it still waits for is the answer of an agent
		kept = append(kept, d)
	}
	a.held = kept
	switch {
	case len(gone) == 0:
	case a.running:
		a.delivered = append(a.delivered, gone...)
		if a.steersLocked() {
			a.steers = append(a.steers, Message{To: a.def.Key(), Text: heldNote(gone), Notice: true})
		}
	case how == BackgroundLost:
		m.tellHeldLocked(a, gone, nil, "a Veronica foi fechada enquanto rodava o comando em segundo plano de que a resposta dependia; o resultado dele se perdeu", false)
	case how == BackgroundByAgent:
		m.tellHeldLocked(a, gone, nil, "cancelei o trabalho de que a resposta dependia", false)
	default:
		m.tellHeldLocked(a, gone, nil, "o usuário encerrou o comando em segundo plano de que a resposta dependia", true)
	}
	m.notifyLocked()
}
