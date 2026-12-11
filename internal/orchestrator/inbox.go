package orchestrator

import (
	"errors"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agenttools"
)

// MaxInbox is how many messages may wait in an agent's inbox; one more is
// refused with ErrInboxFull.
const MaxInbox = 20

var (
	// ErrInboxFull is returned by Deliver when MaxInbox messages already wait.
	ErrInboxFull = errors.New("orchestrator: inbox is full")
	// ErrNoMessaging is returned by Deliver when the destination does not
	// take messages from agents (fala_com_agentes: false).
	ErrNoMessaging = errors.New("orchestrator: agent does not take agent messages")
	// ErrChainStopped is returned by Deliver for a message of a chain the
	// user cut with Stop (e.g. sent by a tool call already in flight).
	ErrChainStopped = errors.New("orchestrator: chain was stopped")
)

// Message is a message from one agent to another. From and To are agent
// paths (the caller resolves To); Chains come from the sender's turn.
//
// Nothing counts the messages of a chain. What keeps two agents from going
// on forever is the shape of an exchange: only a message that expects a
// reply is owed one (agent.owed), what the Manager sends back (the relayed
// final text, the notice of a stopped turn) expects none, and so is never
// answered by the Manager again. A chain the agents themselves keep alive
// ends with the user's Stop.
type Message struct {
	From, To string
	Text     string
	Chains   []uint64
	// ExpectsReply is true when the sender waits for an answer: the
	// recipient is told to answer, and its final text is sent back when it
	// does not. A result or a notice has it false.
	ExpectsReply bool
	// Failed marks the notice that the sender's turn stopped without doing
	// what the recipient asked. Set by the Manager only.
	Failed bool
}

// inboxState is the messaging part of an agent, embedded in agent and, like
// every agent field, guarded by Manager.mu.
type inboxState struct {
	inbox []Message // waiting messages, in arrival order; in memory only
	// inboxQueued is set while the agent waits in Manager.queue for a slot
	// to run its inbox (as opposed to a user message, hasPending).
	inboxQueued bool
	// turnInfo describes the current (or last) turn: who started it, its
	// chains. Meaningful while running.
	turnInfo agenttools.TurnInfo
	// origin is the sender (or senders) of the current delivery turn, kept
	// in its run; "" for a user turn.
	origin string
	// delivered are the messages the current delivery turn answers; nil for
	// a user turn.
	delivered []Message
	// answered are the agents the current turn sent a message to.
	answered map[string]bool
	// finalText is the text the current turn wrote after its last tool call.
	finalText string
}

// Deliver puts msg in the inbox of the agent at msg.To. It refuses an
// unknown agent (ErrUnknownAgent), one whose file failed to load
// (ErrBrokenAgent), one being released or moved (ErrBusy), one that does not
// take agent messages (ErrNoMessaging), a message of a chain cut by Stop
// (ErrChainStopped) and a full inbox (ErrInboxFull).
func (m *Manager) Deliver(msg Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deliverLocked(msg)
}

// deliverLocked is Deliver with m.mu held.
func (m *Manager) deliverLocked(msg Message) error {
	if m.closed {
		return ErrClosed
	}
	a, ok := m.agents[msg.To]
	switch {
	case !ok && m.broken[msg.To]:
		return brokenAgentError(msg.To)
	case !ok:
		return ErrUnknownAgent
	case a.releasing:
		return ErrBusy
	case !a.def.EffectiveFala():
		return ErrNoMessaging
	case anyIn(msg.Chains, m.stopped):
		return ErrChainStopped
	case len(a.inbox) >= MaxInbox:
		return ErrInboxFull
	}
	msg.Chains = append([]uint64(nil), msg.Chains...)
	a.inbox = append(a.inbox, msg)
	if s, ok := m.agents[msg.From]; ok && s.running {
		if s.answered == nil {
			s.answered = map[string]bool{}
		}
		s.answered[msg.To] = true
	}
	// A running agent, or one with a turn already waiting, reads the inbox
	// when that turn ends (finishLocked).
	if !a.running && !a.hasPending && !a.inboxQueued && !a.holding() {
		m.scheduleInboxLocked(a)
	}
	m.notifyLocked()
	return nil
}

// scheduleInboxLocked starts a turn with a's whole inbox when a slot is
// free, or queues a in the existing waiting state; the turn's text is
// composed when it starts, so messages arriving meanwhile join it.
func (m *Manager) scheduleInboxLocked(a *agent) {
	if len(a.inbox) == 0 || m.closed || a.holding() {
		return
	}
	if m.active < m.o.MaxConcurrent {
		m.startInboxLocked(a)
		return
	}
	a.state = StateWaiting
	a.queuedAt = m.o.Now()
	a.inboxQueued = true
	m.queue = append(m.queue, a)
}

// queueInboxLocked puts a, whose turn just ended, at the end of the queue
// when its inbox has messages; startNextLocked then starts the queue head.
func (m *Manager) queueInboxLocked(a *agent) {
	if len(a.inbox) == 0 || m.closed || a.running || a.hasPending || a.inboxQueued || a.holding() {
		return
	}
	a.state = StateWaiting
	a.queuedAt = m.o.Now()
	a.inboxQueued = true
	m.queue = append(m.queue, a)
}

// keepInboxLocked keeps only the messages of a's inbox for which keep is
// true (nil keeps none). An agent queued for its inbox that is left with
// nothing leaves the queue and returns to idle.
func (m *Manager) keepInboxLocked(a *agent, keep func(Message) bool) {
	var kept []Message
	for _, msg := range a.inbox {
		if keep != nil && keep(msg) {
			kept = append(kept, msg)
		}
	}
	a.inbox = kept
	if len(kept) == 0 && a.inboxQueued {
		m.dequeueLocked(a)
		a.inboxQueued = false
		a.state = StateIdle
		a.task = ""
	}
}

// anyIn reports whether one of chains is in set.
func anyIn(chains []uint64, set map[uint64]bool) bool {
	for _, c := range chains {
		if set[c] {
			return true
		}
	}
	return false
}

// startInboxLocked starts one turn of a with every message of its inbox.
// Each message shows in its transcript as a LineAgent naming the sender.
func (m *Manager) startInboxLocked(a *agent) {
	msgs := a.inbox
	m.startLocked(a, composeDelivery(msgs), deliveryTurn(msgs))
	a.delivered = msgs
	a.inbox = nil
	a.inboxQueued = false
	var senders []string
	seen := map[string]bool{}
	for _, msg := range msgs {
		a.addLine(Line{At: a.started, Kind: LineAgent, From: msg.From, Text: msg.Text})
		if !seen[msg.From] {
			seen[msg.From] = true
			senders = append(senders, msg.From)
		}
	}
	a.origin = strings.Join(senders, ", ")
}

// userTurnLocked is the TurnInfo of a turn started by the user: a new chain.
func (m *Manager) userTurnLocked() agenttools.TurnInfo {
	m.chainSeq++
	return agenttools.TurnInfo{FromUser: true, Chains: []uint64{m.chainSeq}}
}

// deliveryTurn is the TurnInfo of a turn that delivers msgs: the union of
// their chains (first-seen order).
func deliveryTurn(msgs []Message) agenttools.TurnInfo {
	ti := agenttools.TurnInfo{}
	seen := map[uint64]bool{}
	for _, msg := range msgs {
		for _, c := range msg.Chains {
			if !seen[c] {
				seen[c] = true
				ti.Chains = append(ti.Chains, c)
			}
		}
	}
	return ti
}

// composeDelivery is the input of a delivery turn: each message, in arrival
// order, under a header naming its sender and saying it is not the user,
// followed by what to do with it, separated by a blank line. It becomes the
// turn input, so the attribution is kept in the session history too.
func composeDelivery(msgs []Message) string {
	parts := make([]string, len(msgs))
	for i, msg := range msgs {
		note := replyNote(msg.From, msg.ExpectsReply)
		if msg.Failed {
			note = failureNote(msg.From)
		}
		parts[i] = deliveryHeaderPrefix + msg.From + " — não é o usuário]\n" + msg.Text + "\n" + note
	}
	return strings.Join(parts, "\n\n")
}

// replyNote is the line under a delivered message that says what to do with
// it. A request: finish it and answer the sender in the reply format
// (situation, result, evidence). A result or a notice: do not answer; the
// recipient still owns what it asked for and reports to the user in natural
// language.
func replyNote(from string, expectsReply bool) string {
	if expectsReply {
		return "(" + from + " espera uma resposta: responda com send_message para " + from +
			" (expectsReply false), ou termine o turno com a resposta em texto, que será enviada a " + from + ". " +
			"Conclua o pedido inteiro antes de responder; se algo falhar, procure a causa e tente outro caminho antes de responder bloqueado. " +
			"Responda em três linhas: Situação: feito | parcial | bloqueado; Resultado: o que foi obtido; Evidência: arquivo, comando, link ou nenhuma. " +
			"Quando bloqueado, acrescente Destrava: a única ação que destrava. Não responda só para confirmar o recebimento.)"
	}
	return "(" + from + " não espera resposta. Não responda a " + from +
		". Se o usuário aguarda esse resultado, responda a ele em linguagem natural, com as suas palavras, sem copiar a mensagem. " +
		"Se isto responde a um pedido seu e veio parcial ou bloqueado, o pedido continua seu: termine o resto você mesmo ou com outro agente, " +
		"e leve o bloqueio ao usuário só quando for ele quem precisa agir. Mande nova mensagem a " + from +
		" só para pedir outra ação ou dar uma informação que destrave o trabalho dele, nunca para agradecer ou confirmar.)"
}

// failureNote is the line under a notice that from stopped.
func failureNote(from string) string {
	return "(" + from + " parou sem concluir o que você pediu. Avise o usuário agora, em linguagem natural: " +
		"quem parou, o que ficou sem fazer e o motivo, e pergunte como seguir. Não reenvie o pedido antes de o " +
		"usuário responder. Se foi outro agente que pediu isso a você, avise-o com send_message (expectsReply false).)"
}

// failedLocked tells each of to that a's turn stopped, and why. The notice
// expects no reply, so a recipient whose turn stops too sends none back. A
// refusal (stopped chain, full inbox...) is noted in a's transcript.
func (m *Manager) failedLocked(a *agent, to []string, reason string) {
	for _, dest := range to {
		err := m.deliverLocked(Message{From: a.def.Key(), To: dest, Text: capRunes(reason, maxRelayRunes),
			Chains: a.turnInfo.Chains, Failed: true})
		if err != nil {
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "aviso a " + dest + " não entregue: " + err.Error()})
		}
	}
}

// relayLocked sends the final text of a's finished delivery turn to each
// sender that expected a reply and got none from a send_message, as a
// message that expects no reply. A refusal (stopped chain, full inbox...)
// is noted in a's transcript.
func (m *Manager) relayLocked(a *agent) {
	text := strings.TrimSpace(a.finalText)
	if text == "" {
		m.failedLocked(a, a.awaiting(), "terminei sem responder")
		return
	}
	if r := []rune(text); len(r) > maxRelayRunes {
		text = string(r[:maxRelayRunes])
	}
	for _, to := range a.awaiting() {
		err := m.deliverLocked(Message{From: a.def.Key(), To: to, Text: text,
			Chains: a.turnInfo.Chains})
		if err != nil {
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "resposta a " + to + " não entregue: " + err.Error()})
		}
	}
}

// maxRelayRunes caps the text relayed to a sender (the cap of send_message).
const maxRelayRunes = 8000

// deliveryHeaderPrefix starts the header composeDelivery puts over each message.
const deliveryHeaderPrefix = "[mensagem do agente "

// IsDelivery reports whether text is the input of a delivery turn (a saved
// user-role message that came from another agent, not from the user).
func IsDelivery(text string) bool { return strings.HasPrefix(text, deliveryHeaderPrefix) }
