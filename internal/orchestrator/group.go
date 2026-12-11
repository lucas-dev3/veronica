package orchestrator

import (
	"fmt"
	"slices"
	"strings"
)

// group is one request sent to several agents at once (DeliverAll). The
// answers wait in held until every member has ended its part, and then start
// one turn of the sender, so whoever asked several agents decides once, with
// every answer in hand. Groups live in memory only.
type group struct {
	from    string          // who asked
	members []string        // who was asked, in the order given
	pending map[string]bool // members that still owe their answer
	held    []Message       // the answers so far, in arrival order
	chains  []uint64        // chains of the request; a Stop of one drops the group
}

// DeliverError is the refusal of one message of a DeliverAll: To is the agent
// it was for.
type DeliverError struct {
	To  string
	Err error
}

func (e *DeliverError) Error() string { return e.To + ": " + e.Err.Error() }
func (e *DeliverError) Unwrap() error { return e.Err }

// DeliverAll delivers msgs, all or none: the first refusal (a *DeliverError
// naming the agent, wrapping what Deliver would return) delivers nothing.
// Two or more messages that expect a reply, from one sender, make a group:
// their answers reach the sender together, in one turn.
func (m *Manager) DeliverAll(msgs []Message) error {
	_, err := m.SendAll(msgs)
	return err
}

// SendAll is DeliverAll that also says, in the order of msgs, what happened
// to each message (see Send).
func (m *Manager) SendAll(msgs []Message) ([]Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, msg := range msgs {
		if err := m.checkDeliverLocked(msg, true); err != nil {
			return nil, &DeliverError{To: msg.To, Err: err}
		}
	}
	// One request, one id: every agent it goes to answers the same id.
	msgs = slices.Clone(msgs)
	if len(msgs) > 0 && msgs[0].ID == "" {
		id := m.newIDLocked()
		for i := range msgs {
			if msgs[i].ID == "" {
				msgs[i].ID = id
			}
		}
	}
	if g := newGroup(msgs); g != nil {
		if m.groups == nil {
			m.groups = map[uint64]*group{}
		}
		m.groupSeq++
		m.groups[m.groupSeq] = g
	}
	out := make([]Delivery, 0, len(msgs))
	for _, msg := range msgs {
		out = append(out, m.acceptLocked(msg))
	}
	m.notifyLocked()
	return out, nil
}

// newGroup is the group of msgs, or nil when they make none: fewer than two
// agents, a message that expects no reply, or more than one sender.
func newGroup(msgs []Message) *group {
	if len(msgs) < 2 {
		return nil
	}
	g := &group{from: msgs[0].From, pending: map[string]bool{}}
	for _, msg := range msgs {
		if !msg.ExpectsReply || msg.From != g.from || g.pending[msg.To] {
			return nil
		}
		g.members = append(g.members, msg.To)
		g.pending[msg.To] = true
		for _, c := range msg.Chains {
			if !slices.Contains(g.chains, c) {
				g.chains = append(g.chains, c)
			}
		}
	}
	return g
}

// groupOfLocked is the oldest group in which member still owes requester an
// answer, or nil.
func (m *Manager) groupOfLocked(requester, member string) *group {
	var found *group
	var id uint64
	for i, g := range m.groups {
		if g.from == requester && g.pending[member] && (found == nil || i < id) {
			found, id = g, i
		}
	}
	return found
}

// replyLocked sends msg, what the agent at msg.From gives back to an agent
// that asked it something (its answer, or the notice that it stopped). When
// the request went to several agents, msg waits with the other answers;
// otherwise it is delivered now.
func (m *Manager) replyLocked(msg Message) error {
	g := m.groupOfLocked(msg.To, msg.From)
	if g == nil {
		_, err := m.deliverLocked(msg)
		return err
	}
	if err := m.checkDeliverLocked(msg, false); err != nil {
		return err
	}
	m.holdLocked(g, msg)
	return nil
}

// holdLocked keeps msg with the answers of g.
func (m *Manager) holdLocked(g *group, msg Message) {
	msg.Chains = append([]uint64(nil), msg.Chains...)
	if msg.ID == "" {
		msg.ID = m.newIDLocked()
	}
	g.held = append(g.held, msg)
	if a, ok := m.agents[g.from]; ok {
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo,
			Text: "resposta de " + msg.From + " guardada até os outros responderem"})
	}
	m.notifyLocked()
}

// owesLocked reports whether member still owes requester an answer: the
// request waits in its inbox, its running turn answers it, or it waits on
// the user to go on with it.
func (m *Manager) owesLocked(member, requester string) bool {
	a, ok := m.agents[member]
	if !ok {
		return false
	}
	asks := func(msg Message) bool { return msg.ExpectsReply && msg.From == requester }
	if a.running {
		return slices.Contains(a.owed(), requester) || slices.ContainsFunc(a.steers, asks)
	}
	if a.question != nil && slices.Contains(a.question.Waiting, requester) {
		return true
	}
	return slices.ContainsFunc(a.inbox, asks)
}

// sweepGroupsLocked closes the part of every member that no longer owes its
// answer and delivers the groups left with no one pending. Called whenever
// that can have changed: a turn ended, a Stop, a Refresh.
func (m *Manager) sweepGroupsLocked() {
	ids := make([]uint64, 0, len(m.groups))
	for id := range m.groups {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		g := m.groups[id]
		for member := range g.pending {
			if !m.owesLocked(member, g.from) {
				delete(g.pending, member)
			}
		}
		if len(g.pending) == 0 {
			delete(m.groups, id)
			m.flushLocked(g)
		}
	}
}

// flushLocked puts the answers of g in the sender's inbox, the first under
// the note that names the group, and starts its turn when it is free. The
// answers are not counted against MaxInbox: they answer what the agent
// itself asked. A group with no answer, of a cut chain or whose sender is
// gone delivers nothing.
func (m *Manager) flushLocked(g *group) {
	a, ok := m.agents[g.from]
	if !ok || m.closed || len(g.held) == 0 || anyIn(g.chains, m.stopped) {
		return
	}
	var missing []string
	for _, member := range g.members {
		if !slices.ContainsFunc(g.held, func(msg Message) bool { return msg.From == member }) {
			missing = append(missing, member)
		}
	}
	g.held[0].GroupNote = groupNote(g.members, len(g.held), missing)
	a.inbox = append(a.inbox, g.held...)
	if !a.running && !a.hasPending && !a.inboxQueued && !a.holding() {
		m.scheduleInboxLocked(a)
	}
	m.notifyLocked()
}

// dropGroupsLocked drops the groups of the chains in cut, with their answers.
func (m *Manager) dropGroupsLocked(cut map[uint64]bool) {
	for id, g := range m.groups {
		if anyIn(g.chains, cut) {
			delete(m.groups, id)
		}
	}
}

// groupHeaderPrefix starts the note over the answers of a group.
const groupHeaderPrefix = "[respostas ao pedido que você enviou a "

// groupNote is the text over the answers of a group: who was asked, how
// many answers the turn brings and who will not answer.
func groupNote(members []string, answers int, missing []string) string {
	var b strings.Builder
	b.WriteString(groupHeaderPrefix + list(members) + " — não é o usuário]\n")
	if answers == 1 {
		b.WriteString("Este turno traz 1 resposta a esse pedido.")
	} else {
		fmt.Fprintf(&b, "Este turno traz %d respostas ao mesmo pedido. Leia todas antes de responder.", answers)
	}
	switch len(missing) {
	case 0:
	case 1:
		b.WriteString(" Nenhuma resposta virá de " + missing[0] + ": o pedido a ele terminou antes da resposta. Não espere por ele.")
	default:
		b.WriteString(" Nenhuma resposta virá de " + list(missing) + ": o pedido a eles terminou antes da resposta. Não espere por eles.")
	}
	return b.String()
}

// list joins names as "a, b e c".
func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " e " + names[len(names)-1]
}
