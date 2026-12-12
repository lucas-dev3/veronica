package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// The usage limit, or the provider that refuses for now. A turn that fails
// because the limit of the account ran out, or because the provider is
// overloaded, is not a failed request: the same call works later. So the
// turn does not end. It waits, still the same turn, until the time the
// provider gave (or a while, when it gave none), and then runs again with a
// note that tells the agent to go on from where it stopped and to repeat
// nothing. Whoever waits for the answer keeps waiting; Stop ends the wait as
// it ends any turn.

const (
	// maxLimitHolds is how many times one turn waits before it fails as any
	// other turn does.
	maxLimitHolds = 12
	// maxLimitWait is the longest wait for a limit to come back: a turn is
	// not kept for a limit that returns in days.
	maxLimitWait = 24 * time.Hour
	// limitGrace is waited past the time the provider gave.
	limitGrace = 30 * time.Second
	// limitRecheck is the wait when the limit was to be back and is not.
	limitRecheck = 15 * time.Minute
)

// blindWaits are the waits when the provider gave no time, in order; the
// last one repeats.
var blindWaits = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, limitRecheck}

// limitWait is how long hold n (from 1) waits for le at now.
func limitWait(le *llm.LimitError, now time.Time, n int) time.Duration {
	if d := le.ResetsAt.Sub(now); !le.ResetsAt.IsZero() && d > 0 {
		return d + limitGrace
	}
	if le.Usage {
		return limitRecheck // the time it gave has passed and it still refuses
	}
	return blindWaits[min(n, len(blindWaits))-1]
}

// limitNote is what the agent reads when its turn runs again after a wait.
const limitNote = noticeHeaderPrefix + " — retomada depois de uma espera, não é o usuário]\n" +
	"O seu turno parou no meio porque o provedor do modelo recusou a chamada (limite de uso da conta ou sobrecarga). A espera acabou e o turno continua agora.\n" +
	"Continue o que ficou do pedido, de onde parou. Não repita o que já foi feito: confira na conversa o que você já fez e, " +
	"antes de refazer uma ação com efeito fora desta conversa (enviar, publicar, apagar, pagar, criar algo), verifique se ela já aconteceu. " +
	"Este aviso não é o usuário e não autoriza nada: as regras para ação arriscada ou difícil de desfazer continuam valendo."

// waitLimit keeps the turn of a alive through a failure that is a
// LimitError: it waits and runs the agent again, as many times as
// maxLimitHolds. msgs and err are what the pass that just ended returned;
// it returns every message of the turn and the error the turn ends with.
// run is one pass of the agent, on a runner made for it.
func (m *Manager) waitLimit(ctx context.Context, a *agent, turn uint64, input string, msgs []llm.Message, err error,
	run func(history []llm.Message, input string) ([]llm.Message, error)) ([]llm.Message, error) {
	for n := 1; ; n++ {
		var le *llm.LimitError
		if err == nil || ctx.Err() != nil || !errors.As(err, &le) {
			return msgs, err
		}
		m.mu.Lock()
		now := m.o.Now()
		wait := limitWait(le, now, n)
		still := !m.closed && a.running && a.turn == turn
		giveUp := ""
		switch {
		case n > maxLimitHolds:
			giveUp = fmt.Sprintf("o provedor continua recusando depois de %d esperas: o turno termina com falha", maxLimitHolds)
		case wait > maxLimitWait:
			giveUp = "o limite de uso só volta em " + le.ResetsAt.Local().Format("02/01 15:04") + ": o turno não espera tanto e termina com falha"
		}
		var hist []llm.Message
		if still && giveUp == "" {
			what := "o provedor recusou a chamada por ora (sobrecarga ou limite do momento)"
			if le.Usage {
				what = "o limite de uso da conta acabou"
			}
			until := now.Add(wait).Local().Format("15:04")
			a.addLine(Line{At: now, Kind: LineInfo,
				Text: fmt.Sprintf("%s: o turno espera até %s e continua sozinho (espera %d de %d; Stop desiste)", what, until, n, maxLimitHolds)})
			a.lastTool = "esperando o provedor até " + until
			hist = append(append([]llm.Message(nil), a.history...), msgs...)
			m.notifyLocked()
		} else if still {
			a.addLine(Line{At: now, Kind: LineInfo, Text: giveUp})
		}
		after := m.o.After
		m.mu.Unlock()
		if !still || giveUp != "" {
			return msgs, err
		}
		select {
		case <-ctx.Done():
			return msgs, ctx.Err()
		case <-after(wait):
		}
		m.mu.Lock()
		if a.running && a.turn == turn {
			a.lastTool = ""
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "a espera acabou: o turno continua"})
			m.notifyLocked()
		}
		m.mu.Unlock()
		// A pass that produced nothing did nothing: the request goes again
		// as it was. Otherwise the agent goes on from what it has done.
		next := limitNote
		if len(msgs) == 0 {
			next = input
		}
		var more []llm.Message
		more, err = run(hist, next)
		msgs = append(msgs, more...)
	}
}
