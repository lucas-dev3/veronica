package tui

import (
	"fmt"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// silenceAfter is how long without any signal, with no tool running, makes
// the line say so.
const silenceAfter = 30 * time.Second

// activityText is the line about the turn in a: every stage comes from a
// provider signal or from something veronica measured.
func activityText(a orchestrator.Activity, now time.Time) string {
	seconds := func(since time.Time) int { return max(0, int(now.Sub(since)/time.Second)) }
	var text string
	switch {
	case a.Queued:
		text = "aguardando vaga…"
	case a.RunningTool != "":
		text = "executando " + oneLine(a.RunningTool) + "…"
	case a.Sent && now.Sub(a.LastSignal) >= silenceAfter:
		return fmt.Sprintf("sem sinal do provedor há %ds", seconds(a.LastSignal))
	case a.Stage == llm.StageWaiting:
		text = "aguardando o modelo…"
	case a.Stage == llm.StageThinking:
		text = "pensando…"
		if a.Tokens > 0 {
			text += fmt.Sprintf(" ~%d tokens", a.Tokens)
		}
	case a.Stage == llm.StageWriting:
		text = "escrevendo…"
	case a.Stage == llm.StagePreparingTool:
		text = "preparando " + oneLine(a.Tool) + "…"
	case a.ToolEnded:
		text = "ferramenta encerrada…"
	default:
		text = "enviando…"
	}
	return fmt.Sprintf("%s · %ds", text, seconds(a.Since))
}

// chatActivity is the activity line of the open conversation; "" outside a
// conversation or with its agent at rest.
func (m *model) chatActivity() string {
	if m.mode != modeChat || m.snap.Path != m.chat || m.snap.Activity == nil {
		return ""
	}
	return activityText(*m.snap.Activity, m.now())
}
