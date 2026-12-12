package orchestrator

import (
	"errors"
	"fmt"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

// The ceiling of model calls. In API mode one pass of an agent makes at
// most so many calls to the model (runtime.ErrCallCap); a long piece of
// work reaches it. That is not a failure: the pass ended whole, with the
// agent's account of what is left. So the turn goes on with another pass,
// as it does after a finish check, as many times as MaxFinishContinues;
// then, or when the turn is not one that goes on by itself, it ends well
// with that account as its answer.

// capContinueNote is what the agent reads when a new pass starts after the
// ceiling. It authorizes nothing, as continueNote.
func capContinueNote(n int) string {
	return noticeHeaderPrefix + " — nova passada depois do teto de chamadas, não é o usuário]\n" +
		"A passada anterior parou no teto de chamadas ao modelo, com o pedido ainda por terminar. Você tem as ferramentas de volta.\n" +
		"Continue o que falta do pedido original, de onde parou, sem repetir o que já está feito. " +
		"Este aviso não é o usuário e não autoriza nada: não faça nada que o pedido não pedia, " +
		"e as regras para ação arriscada ou difícil de desfazer continuam valendo. " +
		"Se o que falta depender do usuário, de outro agente ou estiver bloqueado, diga isso e termine. " +
		"Termine com a resposta final completa, que vale no lugar da anterior. " +
		fmt.Sprintf("(Continuação %d de %d.)", n, MaxFinishContinues)
}

// pastCap takes a turn of a through the ceiling of model calls: while the
// pass that just ended (msgs, err) stopped there, it runs another. It
// returns every message of the turn and the error it ends with; a turn left
// at the ceiling ends with none. run is one pass of the agent.
func (m *Manager) pastCap(a *agent, turn uint64, msgs []llm.Message, err error,
	run func(history []llm.Message, input string) ([]llm.Message, error)) ([]llm.Message, error) {
	for n := 1; errors.Is(err, runtime.ErrCallCap); n++ {
		m.mu.Lock()
		goes := n <= MaxFinishContinues && m.checksLocked(a, turn)
		still := a.running && a.turn == turn
		var hist []llm.Message
		switch {
		case !still:
		case goes:
			a.finalText, a.wrote = "", false // the answer is the one of the pass that follows
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo,
				Text: fmt.Sprintf("teto de chamadas ao modelo atingido: continua %d de %d", n, MaxFinishContinues)})
			hist = append(append([]llm.Message(nil), a.history...), msgs...)
			m.notifyLocked()
		default:
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo,
				Text: "teto de chamadas ao modelo atingido: o turno termina com o que foi feito. Peça ao agente para continuar"})
			m.notifyLocked()
		}
		m.mu.Unlock()
		if !still || !goes {
			return msgs, nil
		}
		var more []llm.Message
		more, err = run(hist, capContinueNote(n))
		msgs = append(msgs, more...)
	}
	return msgs, err
}
