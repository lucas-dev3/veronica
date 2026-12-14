package cli

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// MEM-20, through the screen's Manager and a scripted provider: the agent
// keeps a note, the user clears the conversation, and the next conversation
// starts with the note in the instructions and finds the old conversation
// with history_search.
func TestWiring_MemoryAndHistorySurviveClear(t *testing.T) {
	script := func(marker string, n int) llm.Message {
		switch {
		case marker != "AGENTE-A":
			return endTurn("FEITO")
		case n == 0:
			return toolCall("t1", "remember", `{"text":"O usuário quer as respostas em tabela.","essential":true}`)
		case n == 1:
			return endTurn("guardei a preferência")
		case n == 2:
			return toolCall("t2", "history_search", `{"query":"relatorio vendas"}`)
		}
		return endTurn("achei a conversa antiga")
	}
	e, mgr, p := wiredEnv(t, script)
	t.Setenv("VERONICA_NO_FINISH_CHECK", "1")
	if err := mgr.Submit("a", "prefiro tabela; e faça o relatório de vendas"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateDone)
	if sys := p.reqs("AGENTE-A")[0].System; strings.Contains(sys, "## Sua memória") || !strings.Contains(sys, "## Memória e histórico") {
		t.Fatalf("the first conversation's instructions:\n%s", sys)
	}
	b := &busImpl{d: e.d, mgr: mgr}
	if err := b.ScreenClear("a"); err != nil {
		t.Fatal(err)
	}
	if e.histLen(t, "a") != 0 {
		t.Fatal("the conversation was not cleared")
	}
	if err := mgr.Submit("a", "como fizemos o relatório da outra vez?"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateDone)
	reqs := p.reqs("AGENTE-A")
	if len(reqs) != 4 {
		t.Fatalf("%d requests", len(reqs))
	}
	sys := reqs[2].System
	if !strings.Contains(sys, "## Sua memória") || !strings.Contains(sys, "O usuário quer as respostas em tabela.") ||
		strings.Index(sys, "## Sua memória") > strings.Index(sys, "Você é o AGENTE-A.") {
		t.Fatalf("the note is not in the new conversation's instructions, ahead of the agent's own:\n%s", sys)
	}
	if len(reqs[2].Messages) != 1 {
		t.Fatalf("the new conversation starts with %d messages", len(reqs[2].Messages))
	}
	res := strings.Join(toolResults(reqs[3]), "\n")
	if !strings.Contains(res, "conversa encerrada com /clear em ") || !strings.Contains(res, "faça o relatório de vendas") || !strings.Contains(res, "ref a") {
		t.Fatalf("history_search:\n%s", res)
	}
}
