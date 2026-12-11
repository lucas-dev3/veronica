package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// QT-20, through the screen's Manager: a sends b a notice that asks for no
// answer; b's turn is told it may end in silence, calls no_update and ends
// without a word: b goes back to idle with no finished run, and its turn is
// not run again. When b tries the same on a turn of the user, the tool
// refuses and says to answer.
func TestWiring_NoticeWithNothingNewEndsInSilence(t *testing.T) {
	_, mgr, p := wiredEnv(t, func(marker string, n int) llm.Message {
		switch {
		case marker == "AGENTE-A" && n == 0:
			return toolCall("t1", "send_message", `{"to":"b","text":"continuo trabalhando, nada mudou","expectsReply":false}`)
		case marker == "AGENTE-A":
			return endTurn("avisei o b")
		case marker == "AGENTE-B" && (n == 0 || n == 2):
			return toolCall("q", "no_update", `{}`)
		case marker == "AGENTE-B" && n == 1:
			return llm.Message{Role: "assistant", StopReason: "end_turn"} // no text at all
		}
		return endTurn("respondi ao usuário")
	})
	if err := mgr.Submit("a", "avise o b"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateDone)
	waitUntil(t, "b's quiet turn", func() bool {
		s, _ := mgr.Get("b")
		return len(p.reqs("AGENTE-B")) == 2 && s.State == orchestrator.StateIdle
	})
	b := p.reqs("AGENTE-B")
	if !slices.Contains(specNames(b[0].Tools), "no_update") {
		t.Fatalf("b's tools: %v", specNames(b[0].Tools))
	}
	if in := lastUserText(b[0]); !strings.Contains(in, "chame no_update em vez de escrever uma resposta") {
		t.Fatalf("the notice does not offer the quiet end:\n%s", in)
	}
	if res := toolResults(b[1]); len(res) != 1 || !strings.Contains(res[0], "termina em silêncio") {
		t.Fatalf("no_update result: %q", res)
	}
	for _, r := range mgr.RecentRuns(10) {
		if r.Agent == "b" {
			t.Fatalf("b's quiet turn counts as a finished run: %+v", r)
		}
	}
	snap, _ := mgr.Get("b")
	if last := snap.Lines[len(snap.Lines)-1]; !strings.Contains(last.Text, "terminou em silêncio") {
		t.Fatalf("b's last line: %+v", last)
	}

	if err := mgr.Submit("b", "tem novidade?"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "b", orchestrator.StateDone)
	b = p.reqs("AGENTE-B")
	if res := toolResults(b[len(b)-1]); len(res) == 0 || !strings.Contains(res[len(res)-1], "responda normalmente") {
		t.Fatalf("no_update on a turn of the user: %q", res)
	}
}
