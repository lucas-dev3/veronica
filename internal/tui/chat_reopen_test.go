package tui

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// After an agent is released and reopened in the same process, its history
// also holds this session's turn, which the transcript lines hold too; the
// Manager keeps HistoryLoaded from the first open, so the chat shows the
// turn once.
func TestChat_ReopenShowsTheLastTurnOnce(t *testing.T) {
	asciiRenderer(t)
	f := chatFake()
	old := []llm.Message{textMsg("user", "pergunta-velha"), textMsg("assistant", "resposta-velha")}
	turn := []llm.Message{textMsg("user", "pergunta-nova"), textMsg("assistant", "resposta-nova")}
	set := func(hist []llm.Message, loaded int) {
		f.mu.Lock()
		f.hist[chatPath] = hist
		sn := f.snaps[chatPath]
		sn.State = orchestrator.StateDone
		sn.HistoryLoaded = loaded
		sn.Lines = []orchestrator.Line{
			{At: at(13, 52), Kind: orchestrator.LineUser, Text: "pergunta-nova"},
			{At: at(13, 53), Kind: orchestrator.LineText, Text: "resposta-nova"},
		}
		sn.LinesTotal = 2
		f.snaps[chatPath] = sn
		f.mu.Unlock()
	}
	count := func(m *model, what string) int {
		m2, _ := m.Update(changedMsg{})
		return strings.Count(m2.View(), what)
	}
	set(old, 2)
	m := chatModel(t, f, 120, 40)
	if n := count(m, "resposta-nova"); n != 1 {
		t.Fatalf("before the reopen: %d", n)
	}
	set(old, 0) // released
	if n := count(m, "resposta-nova"); n != 1 {
		t.Fatalf("released: %d", n)
	}
	set(append(append([]llm.Message(nil), old...), turn...), 2) // reopened
	if n := count(m, "resposta-nova"); n != 1 {
		t.Fatalf("after the reopen the turn shows %d times", n)
	}
	if n := count(m, "resposta-velha"); n != 1 {
		t.Fatalf("old reply shows %d times", n)
	}
}
