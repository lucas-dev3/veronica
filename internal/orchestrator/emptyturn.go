package orchestrator

import "github.com/lucas-dev3/veronica/internal/llm"

// A turn for the user that ends with no text. The agent called its tools
// and stopped, or read the report of a task and wrote nothing: the turn is
// "done" and the chat is empty, so the result never reaches the user. Such
// a turn runs once more, in the same turn, with a note that asks for the
// answer; when that pass writes nothing either, the chat says so. A turn
// started by the message of another agent has its own second try
// (retryEmptyLocked), and a turn that asked the user a question is left as
// it is.

// emptyNote is what the agent reads when its turn ended with no text. It
// asks for words, not for work, and authorizes nothing.
const emptyNote = noticeHeaderPrefix + " — turno sem resposta, não é o usuário]\n" +
	"O seu turno terminou sem nenhum texto: o usuário não leu nada. " +
	"Escreva agora a resposta final para ele: o que você fez, o resultado e o que falta, se falta algo. " +
	"Não repita o que já está feito. Se você ainda não terminou o que o pedido já mandava, termine e então responda. " +
	"Se este turno leu o relatório de uma tarefa, diga ao usuário o resultado dela. " +
	"Este aviso não é o usuário e não autoriza nada: as regras para ação arriscada ou difícil de desfazer continuam valendo."

// emptyWarning is the line of the chat when the second pass was empty too.
const emptyWarning = "o turno terminou sem resposta: o agente não escreveu nada, nem depois de uma segunda tentativa. " +
	"O trabalho pode ter sido feito; peça a ele o resultado"

// emptyForUserLocked reports whether the turn of a, whose passes so far are
// msgs, ended with no text where the user was to read one: a turn of the
// user, or one that only read reports of tasks.
func (m *Manager) emptyForUserLocked(a *agent, turn uint64, msgs []llm.Message) bool {
	// A backend may leave a turn with no text as it ended (the tests' do).
	if o, ok := m.o.Backend.(interface{ skipEmptyAnswer() bool }); ok && o.skipEmptyAnswer() {
		return false
	}
	if m.closed || !a.running || a.turn != turn || a.wrote || wroteText(msgs) {
		return false
	}
	if a.quiet || len(a.asked) > 0 || a.question != nil || anyIn(a.turnInfo.Chains, m.stopped) {
		return false
	}
	return a.turnInfo.FromUser || reportsOnly(a.delivered)
}

// answerEmpty gives a turn that ended with no text one more pass to write
// its answer, and says so in the chat when that pass is empty too. It
// returns every message of the turn. run is one pass of the agent.
func (m *Manager) answerEmpty(a *agent, turn uint64, msgs []llm.Message,
	run func(history []llm.Message, input string) ([]llm.Message, error)) ([]llm.Message, error) {
	m.mu.Lock()
	empty := m.emptyForUserLocked(a, turn, msgs)
	var hist []llm.Message
	if empty {
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "o turno terminou sem nenhum texto: o agente foi chamado mais uma vez para responder"})
		m.notifyLocked()
		hist = append(append([]llm.Message(nil), a.history...), msgs...)
	}
	m.mu.Unlock()
	if !empty {
		return msgs, nil
	}
	more, err := run(hist, emptyNote)
	msgs = append(msgs, more...)
	if err != nil {
		return msgs, err
	}
	m.mu.Lock()
	if m.emptyForUserLocked(a, turn, more) {
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: emptyWarning})
		m.notifyLocked()
	}
	m.mu.Unlock()
	return msgs, nil
}
