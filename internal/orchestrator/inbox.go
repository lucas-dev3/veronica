package orchestrator

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/llm"
)

// MaxInbox is how many messages of other agents may wait for an agent
// (requests and notices of theirs); one more is refused with ErrInboxFull.
// What answers a request the agent itself made, and what the Manager
// writes (a failure, a stop), is not counted: the agent asked for it, and
// refusing it would leave the agent waiting for an answer that never
// comes. Answers have a ceiling of their own, MaxInboxAnswers, far above
// what the requests of an agent can bring.
const (
	MaxInbox        = 20
	MaxInboxAnswers = 200
)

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
	// ID names the message, so an answer can say which request it is about
	// and the sender can tell its requests apart. A request sent to several
	// agents has one id. Send and SendAll give one to a message without it.
	ID       string `json:",omitempty"`
	From, To string
	Text     string
	Chains   []uint64
	// ReplyTo are the requests this message answers. The sender gives the
	// ids (they must be requests it got from To: ReplyError otherwise); the
	// Manager fills in how each starts, and sets it on what it sends back.
	ReplyTo []Ref `json:",omitempty"`
	// ExpectsReply is true when the sender waits for an answer: the
	// recipient is told to answer, and its final text is sent back when it
	// does not. A result or a notice has it false.
	ExpectsReply bool
	// Failed marks the notice that the sender's turn stopped without doing
	// what the recipient asked. Set by the Manager only.
	Failed bool
	// Stopped, with Failed, tells that the user stopped the sender's turn
	// (Stop), as opposed to a turn that failed. Set by the Manager only.
	Stopped bool
	// Retry marks a message given again to a turn because the one that got
	// it first ended without a word. Set by the Manager only.
	Retry bool
	// Requeued marks a message a turn was working on when veronica closed,
	// given to the agent again when it opened. Set by the Manager only.
	Requeued bool
	// Notice marks a text of the Manager that joins a running turn as it is
	// (cancel.go): it is no request, is owed nothing and is never queued.
	Notice bool `json:",omitempty"`
	// GroupNote, on the first answer of a request sent to several agents,
	// is the note that goes over those answers. Set by the Manager only.
	GroupNote string
	// Report, when set, makes the message a report about work of the agent
	// itself (report.go): the name of that work. Text is then the whole of
	// what the model reads. Set by the Manager only.
	Report string `json:",omitempty"`
	// More, on a report, says that other work of the agent still runs and
	// will report too. Set by the Manager only.
	More bool `json:",omitempty"`
	// UserSaid are the passages in quotation marks of the message that the
	// user wrote, as the Manager checked (usersaid.go). Set by the Manager
	// only: what a caller puts here is dropped.
	UserSaid []string `json:",omitempty"`
	// Answers marks a message its sender wrote, without saying which
	// request it answers, in a turn that owed the recipient an answer: it
	// is a result, not a notice (quiet.go). Set by the Manager only.
	Answers bool `json:",omitempty"`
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
	// answered are the agents the current turn sent a message to without
	// saying which request it answers: it counts for all of that agent's.
	answered map[string]bool
	// answeredIDs are the requests the current turn answered by id.
	answeredIDs map[string]bool
	// sent are the requests the current turn made (cancel.go).
	sent []sent
	// userText is what the user wrote in the current turn, when the user
	// started it: its input and what the user added while it ran.
	userText []string
	// tasksStarted is set once the current turn gave work to a task of the
	// agent; held are the answers past turns left for later (held.go).
	tasksStarted bool
	// aside are notices of veronica the next turn reads (Aside).
	aside []string
	// newChat is what the running turn asked to do once it ends: put the
	// conversation away and start a new one (newchat.go). nil: nothing.
	newChat func() error
	held    []HeldDebt
	// got are the requests this agent read, by id, oldest first in gotOrder
	// (msgid.go). It outlives the turn: an answer may come in a later one.
	got      map[string]request
	gotOrder []string
	// finalText is the text the current turn wrote after its last tool call.
	finalText string
	// wrote is set once the current turn wrote any text.
	wrote bool
	// quiet is set when the current turn said it has nothing for the user
	// (quiet.go).
	quiet bool

	steerState // messages that join the running turn (steer.go)
}

// Deliver puts msg in the inbox of the agent at msg.To. It refuses an
// unknown agent (ErrUnknownAgent), one whose file failed to load
// (ErrBrokenAgent), one being released or moved (ErrBusy), one that does not
// take agent messages (ErrNoMessaging), a message of a chain cut by Stop
// (ErrChainStopped) and a full inbox (ErrInboxFull).
func (m *Manager) Deliver(msg Message) error {
	_, err := m.Send(msg)
	return err
}

// Send is Deliver that also says what happened to the message: whether it
// starts a turn, joins the one that runs or waits behind it.
func (m *Manager) Send(msg Message) (Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.resolveReplyLocked(&msg); err != nil {
		return 0, err
	}
	return m.deliverLocked(msg)
}

// deliverLocked is Deliver with m.mu held. A message that answers a request
// sent to several agents (DeliverAll), sent by the agent whose running turn
// owes that answer, waits with the other answers instead (holdLocked).
func (m *Manager) deliverLocked(msg Message) (Delivery, error) {
	s, sending := m.agents[msg.From]
	sending = sending && s.running
	if g := m.groupOfLocked(msg.To, msg.From); g != nil && sending && !msg.ExpectsReply && slices.Contains(s.owed(), msg.To) {
		if err := m.checkDeliverLocked(msg, false); err != nil {
			return 0, err
		}
		m.tagAnswerLocked(&msg)
		m.holdLocked(g, msg)
		m.markAnsweredLocked(msg)
		return Held, nil
	}
	if err := m.checkDeliverLocked(msg, true); err != nil {
		return 0, err
	}
	d := m.acceptLocked(msg)
	m.notifyLocked()
	return d, nil
}

// checkDeliverLocked is the refusal Deliver gives msg, or nil. full tells
// whether a full inbox refuses it; an answer that waits with its group is
// not counted against the inbox.
func (m *Manager) checkDeliverLocked(msg Message, full bool) error {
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
	case full && m.inboxFullLocked(a, msg):
		return ErrInboxFull
	}
	return nil
}

// answersLocked reports whether msg gives its receiver something it asked
// for: it names the request it answers, or its sender's running turn owes
// the receiver an answer and msg asks for none (tagAnswerLocked).
func (m *Manager) answersLocked(msg Message) bool {
	if len(msg.ReplyTo) > 0 || msg.Answers {
		return true
	}
	s, ok := m.agents[msg.From]
	return ok && s.running && !msg.ExpectsReply && len(s.unansweredLocked(msg.To)) > 0
}

// inboxFullLocked reports whether a has no room for msg. A notice of the
// Manager always has room; an answer has it up to MaxInboxAnswers; anything
// else, up to MaxInbox, counted among its like.
func (m *Manager) inboxFullLocked(a *agent, msg Message) bool {
	system := func(x Message) bool { return x.Failed || x.Notice || x.Report != "" }
	if system(msg) {
		return false
	}
	answer := m.answersLocked(msg)
	n := 0
	for _, list := range [][]Message{a.inbox, a.steers} {
		for _, x := range list {
			if !system(x) && (len(x.ReplyTo) > 0 || x.Answers) == answer {
				n++
			}
		}
	}
	if answer {
		return n >= MaxInboxAnswers
	}
	return n >= MaxInbox
}

// acceptLocked takes msg, already checked: into the running turn of its
// agent when that turn takes messages (steer.go), otherwise into the inbox,
// starting the agent's turn when it is free. A message sent by a running
// turn also carries the chains that turn joined after it started, which the
// caller's copy of the turn does not have.
func (m *Manager) acceptLocked(msg Message) Delivery {
	a := m.agents[msg.To]
	msg.Chains = append([]uint64(nil), msg.Chains...)
	if msg.ID == "" {
		msg.ID = m.newIDLocked()
	}
	if s, ok := m.agents[msg.From]; ok && s.running {
		for _, c := range s.joined {
			if !slices.Contains(msg.Chains, c) {
				msg.Chains = append(msg.Chains, c)
			}
		}
	}
	msg.UserSaid = m.userSaidLocked(msg)
	m.tagAnswerLocked(&msg)
	m.markAnsweredLocked(msg)
	if s, ok := m.agents[msg.From]; ok && s.running && msg.ExpectsReply {
		s.sent = append(s.sent, sent{to: msg.To, id: msg.ID})
	}
	if a.joinsLocked(msg) {
		a.steerLocked(msg)
		return Steered
	}
	a.inbox = append(a.inbox, msg)
	switch {
	case a.running && a.turnInfo.FromUser:
		return BehindUser
	case a.running:
		return Behind
	}
	// A running agent, or one with a turn already waiting, reads the inbox
	// when that turn ends (finishLocked).
	if a.holding() {
		return BehindQuestion
	}
	if !a.hasPending && !a.inboxQueued {
		m.scheduleInboxLocked(a)
	}
	return Queued
}

// tagAnswerLocked sets msg.Answers when the running turn of msg's sender
// owes msg.To an answer and msg, which asks for none, does not say which
// request it answers: it counts for them (markAnsweredLocked).
func (m *Manager) tagAnswerLocked(msg *Message) {
	s, ok := m.agents[msg.From]
	if ok && s.running && !msg.ExpectsReply && len(msg.ReplyTo) == 0 && len(s.unansweredLocked(msg.To)) > 0 {
		msg.Answers = true
	}
}

// markAnsweredLocked notes, in the running turn of msg's sender, that it
// sent msg.To a message: its final text is then not relayed on top. A
// message that says which requests it answers settles only those; one that
// does not counts for every request of msg.To.
func (m *Manager) markAnsweredLocked(msg Message) {
	s, ok := m.agents[msg.From]
	if !ok || !s.running {
		return
	}
	if len(msg.ReplyTo) > 0 {
		if s.answeredIDs == nil {
			s.answeredIDs = map[string]bool{}
		}
		for _, r := range msg.ReplyTo {
			s.answeredIDs[r.ID] = true
		}
		return
	}
	if s.answered == nil {
		s.answered = map[string]bool{}
	}
	s.answered[msg.To] = true
}

// scheduleInboxLocked starts a turn with the first subject of a's inbox
// when a slot is free, or queues a in the existing waiting state; the
// turn's text is composed when it starts, so messages of that subject
// arriving meanwhile join it.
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

// startInboxLocked starts one turn of a with the messages of the first
// subject of its inbox (subject.go); the rest waits for the turns after it.
// Each message shows in its transcript as a LineAgent naming the sender.
func (m *Manager) startInboxLocked(a *agent) {
	msgs, rest := splitSubject(a.inbox)
	due := a.dueLocked(msgs) // answers that waited for what this turn reads
	input := composeDelivery(msgs)
	if note := heldNote(due); note != "" {
		input += "\n\n" + note
	}
	m.startLocked(a, input, deliveryTurn(msgs))
	a.delivered = append(slices.Clone(msgs), due...)
	if len(due) > 0 {
		a.addLine(Line{At: a.started, Kind: LineInfo, Text: "este turno deve a resposta que estava em espera"})
	}
	a.gotLocked(msgs...)
	a.inbox = rest
	a.inboxQueued = false
	var senders []string
	seen := map[string]bool{}
	for _, msg := range msgs {
		from := msg.From
		if msg.Report != "" {
			from = msg.Report
			a.addLine(Line{At: a.started, Kind: LineInfo, Text: "relatório de " + msg.Report})
		} else {
			a.addLine(agentLine(Line{At: a.started}, msg))
		}
		if !seen[from] {
			seen[from] = true
			senders = append(senders, from)
		}
	}
	a.origin = strings.Join(senders, ", ")
	if reportsOnly(msgs) { // the screens show what the turn is about, not the notice
		a.task = "relatório de " + a.origin
	}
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
	parts := make([]string, 0, len(msgs)+1)
	switch {
	case slices.ContainsFunc(msgs, func(msg Message) bool { return msg.Retry }):
		parts = append(parts, retryNote)
	case slices.ContainsFunc(msgs, func(msg Message) bool { return msg.Requeued }):
		parts = append(parts, requeueNote)
	}
	for _, msg := range msgs {
		if msg.GroupNote != "" {
			parts = append(parts, msg.GroupNote)
		}
		if msg.Report != "" {
			// The first line is the header the Manager's caller wrote; the
			// rest carries what an agent said.
			head, body, _ := strings.Cut(msg.Text, "\n")
			parts = append(parts, head+"\n"+guardBody(body))
			continue
		}
		note := replyNote(msg.From, msg.ExpectsReply, msg.ID)
		if quietable(msg) {
			note += "\n" + quietNote
		}
		parts = append(parts, composeMessage(msg, note))
	}
	return strings.Join(parts, "\n\n")
}

// composeMessage is one message as the model reads it: a header that names
// the sender and says it is not the user, the text, and note, what to do
// with it. The notice that an agent stopped is written by the Manager, and
// says so: the header names veronica, the body is in the reply format
// (situation, result, evidence) and the note is failureNote.
func composeMessage(msg Message, note string) string {
	msg.Text = guardBody(msg.Text)
	if !msg.Failed && msg.ExpectsReply && strings.HasSuffix(note, ")") {
		// What the Manager checked of the user's words closes the note.
		note = note[:len(note)-1] + " " + userSaidNote(msg.UserSaid) + ")"
	}
	if !msg.Failed {
		return deliveryHeaderPrefix + msg.From + " — não é o usuário]\n" +
			refLine("Em resposta ao seu pedido", "Em resposta aos seus pedidos", msg.ReplyTo) + msg.Text + "\n" + note
	}
	return noticeHeaderPrefix + " sobre o agente " + msg.From + " — escrito pela Veronica, não por " + msg.From + " nem pelo usuário]\n" +
		refLine("Sobre o seu pedido", "Sobre os seus pedidos", msg.ReplyTo) +
		"Situação: bloqueado\nResultado: " + msg.From + " não entregou o que você pediu: " + msg.Text + "\nEvidência: nenhuma\n" +
		failureNote(msg.From, msg.Stopped)
}

// guardMark goes before a line of a message that starts like a header of
// veronica.
const guardMark = "› "

// guardBody is text, what an agent wrote, with every line that starts like
// one of the headers veronica puts over a message marked as a quote. A
// message can then not pass a part of itself off, to the model that reads
// it or to the user who is shown it (ParseDelivery), as a message of
// another agent or a text of veronica.
func guardBody(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		t := strings.TrimLeft(l, " \t\r")
		// What the Manager says it checked of the user's words, too,
		// wherever in the line and however it is disguised.
		if strings.HasPrefix(t, deliveryHeaderPrefix) || strings.HasPrefix(t, noticeHeaderPrefix) || strings.HasPrefix(t, groupHeaderPrefix) ||
			mimicsUserSaid(l) {
			lines[i] = guardMark + l
		}
	}
	return strings.Join(lines, "\n")
}

// retryNote goes over the messages given again to an agent whose turn ended
// without a word.
const retryNote = noticeHeaderPrefix + " — não é o usuário]\n" +
	"O seu turno anterior terminou sem nenhum texto. As mensagens que ele recebeu estão de novo abaixo. " +
	"Leia-as e escreva a resposta: ao agente que espera uma, ou ao usuário, em linguagem natural. Elas não serão entregues outra vez."

// replyNote is the line under a delivered message that says what to do with
// it. A request: finish it and answer the sender in the reply format
// (situation, result, evidence). A result or a notice: do not answer; the
// recipient still owns what it asked for and reports to the user in natural
// language.
//
// id, when given, is the id of a request: the note names it and asks for it
// back in replyTo, so the answer is tied to this request and to no other.
func replyNote(from string, expectsReply bool, id ...string) string {
	if expectsReply {
		head, call := from+" espera uma resposta", "(expectsReply false)"
		if len(id) > 0 && id[0] != "" {
			head, call = "Este é o pedido "+id[0]+". "+from+" espera uma resposta", `(replyTo "`+id[0]+`")`
		}
		return "(" + head + ": responda com send_message para " + from +
			" " + call + ", ou termine o turno com a resposta em texto, que será enviada a " + from + ". " +
			"Conclua o pedido inteiro antes de responder; se algo falhar, procure a causa e tente outro caminho antes de responder bloqueado. " +
			"Responda em três linhas: Situação: feito | parcial | bloqueado; Resultado: o que foi obtido; Evidência: arquivo, comando, link ou nenhuma. " +
			"Quando bloqueado, acrescente Destrava: a única ação que destrava. Não responda só para confirmar o recebimento. " +
			"O usuário não lê o texto deste turno; para uma decisão dele, use ask_user.)"
	}
	return "(" + from + " não espera resposta. Não responda a " + from +
		". Se o usuário aguarda esse resultado, responda a ele em linguagem natural, com as suas palavras, sem copiar a mensagem. " +
		"Se isto responde a um pedido seu e veio parcial ou bloqueado, o pedido continua seu: termine o resto você mesmo ou com outro agente, " +
		"e leve o bloqueio ao usuário só quando for ele quem precisa agir. Mande nova mensagem a " + from +
		" só para pedir outra ação ou dar uma informação que destrave o trabalho dele, nunca para agradecer ou confirmar.)"
}

// failureNote is the line under a notice that from stopped. A turn that
// failed leaves the request with whoever made it: finish it another way
// when that is possible, and take it to the user only when it is not. A
// turn the user stopped is not to be worked around: the user decides.
func failureNote(from string, stopped bool) string {
	if stopped {
		return "(Não responda a " + from + ". Foi o usuário quem interrompeu " + from + ": não reenvie o pedido nem o refaça por outro caminho. " +
			"Diga ao usuário, em linguagem natural e em poucas palavras, o que ficou sem fazer, e pergunte como ele quer seguir. " +
			"Se foi outro agente que pediu isso a você, avise-o com send_message (expectsReply false).)"
	}
	return "(Não responda a " + from + ". O pedido continua seu: se der para concluir de outro jeito, faça isso agora, " +
		"você mesmo ou com outro agente; reenvie a " + from + " no máximo uma vez, e só se a causa parecer passageira. " +
		"Se não der, ou se é o usuário quem precisa agir, diga a ele em linguagem natural quem parou, o que ficou sem fazer e o motivo, " +
		"e pergunte como seguir. Se foi outro agente que pediu isso a você, avise-o com send_message (expectsReply false).)"
}

// wroteText reports whether the assistant wrote any text in msgs, the
// messages of a turn: a runner may save a text it did not stream.
func wroteText(msgs []llm.Message) bool {
	for _, msg := range msgs {
		if msg.Role != "assistant" {
			continue
		}
		for _, b := range msg.Blocks {
			if strings.TrimSpace(b.Text) != "" {
				return true
			}
		}
	}
	return false
}

// retryEmptyLocked gives the messages of a's delivery turn to a once more
// when the turn ended well but wrote nothing and sent nothing: an answer
// that reached the agent must not end in silence. It reports whether it did;
// a turn made of messages already given twice is not tried again.
func (m *Manager) retryEmptyLocked(a *agent) bool {
	// A turn that only read reports and had nothing to add ends quietly.
	if m.closed || a.turnInfo.FromUser || len(a.delivered) == 0 || reportsOnly(a.delivered) || a.wrote || len(a.answered)+len(a.answeredIDs) > 0 ||
		anyIn(a.turnInfo.Chains, m.stopped) || slices.ContainsFunc(a.delivered, func(msg Message) bool { return msg.Retry }) {
		return false
	}
	again := slices.Clone(a.delivered)
	for i := range again {
		again[i].Retry = true
	}
	a.inbox = append(again, a.inbox...)
	a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "o turno terminou sem nenhum texto: as mensagens serão entregues mais uma vez"})
	return true
}

// failedLocked tells each of to that a's turn stopped, and why. The notice
// expects no reply, so a recipient whose turn stops too sends none back. A
// refusal (stopped chain, full inbox...) is noted in a's transcript.
func (m *Manager) failedLocked(a *agent, to []string, reason string) {
	for _, dest := range to {
		err := m.replyLocked(Message{From: a.def.Key(), To: dest, Text: capRunes(reason, maxRelayRunes),
			Chains: a.turnInfo.Chains, Failed: true, ReplyTo: a.unansweredLocked(dest)})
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
		text = string(r[:maxRelayRunes]) + cutNote(a.def.Key())
	}
	for _, to := range a.awaiting() {
		err := m.replyLocked(Message{From: a.def.Key(), To: to, Text: text,
			Chains: a.turnInfo.Chains, ReplyTo: a.unansweredLocked(to)})
		if err != nil {
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "resposta a " + to + " não entregue: " + err.Error()})
		}
	}
}

// maxRelayRunes caps the text relayed to a sender (the cap of send_message).
const maxRelayRunes = 8000

// cutNote ends a relayed text that passed maxRelayRunes: whoever reads it
// knows that it is not whole, and whom to ask for the rest.
func cutNote(from string) string {
	return fmt.Sprintf("\n\n[cortado pela Veronica: a resposta passava de %d caracteres e o resto não foi enviado. Se precisar dele, peça a %s só a parte que falta.]", maxRelayRunes, from)
}

// deliveryHeaderPrefix starts the header composeDelivery puts over each
// message; noticeHeaderPrefix the one over what the Manager itself writes.
const (
	deliveryHeaderPrefix = "[mensagem do agente "
	noticeHeaderPrefix   = "[aviso da Veronica"
)

// IsDelivery reports whether text is the input of a delivery turn (a saved
// user-role message that came from another agent, not from the user).
func IsDelivery(text string) bool {
	return strings.HasPrefix(text, deliveryHeaderPrefix) || strings.HasPrefix(text, groupHeaderPrefix) ||
		strings.HasPrefix(text, noticeHeaderPrefix)
}
