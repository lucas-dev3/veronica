package cli

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// HD-20, through the screen's Manager and the real tools: a asks b, b asks
// c and ends its turn saying it waits. a is not sent that sentence: it gets
// one answer, the one b writes after c's result arrived, in a turn that is
// told it still owes a.
func TestWiring_MiddleAgentAnswersAfterTheResult(t *testing.T) {
	e, mgr, p := wiredEnv(t, func(marker string, n int) llm.Message {
		switch {
		case marker == "AGENTE-A" && n == 0:
			return toolCall("t1", "send_message", `{"to":"b","text":"quanto vendeu em novembro?"}`)
		case marker == "AGENTE-A" && n == 1:
			return endTurn("pedi ao b")
		case marker == "AGENTE-A":
			return endTurn("o b respondeu")
		case marker == "AGENTE-B" && n == 0:
			return toolCall("t2", "send_message", `{"to":"c","text":"some as vendas de novembro"}`)
		case marker == "AGENTE-B" && n == 1:
			return endTurn("pedi ao c, estou aguardando")
		case marker == "AGENTE-B":
			return endTurn("Situação: feito\nResultado: 410 unidades\nEvidência: nenhuma")
		}
		return endTurn("410 unidades")
	})
	e.saveAt(t, "c", func(d *agentdef.Definition) { d.Instructions = "Você é o AGENTE-C." })
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Submit("a", "pergunte ao b"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a to read b's answer", func() bool {
		s, _ := mgr.Get("a")
		return len(p.reqs("AGENTE-A")) == 3 && s.State == orchestrator.StateDone
	})
	a, b := p.reqs("AGENTE-A"), p.reqs("AGENTE-B")
	got := lastUserText(a[2])
	if !strings.Contains(got, "Resultado: 410 unidades") || !strings.Contains(got, "Em resposta ao seu pedido") {
		t.Fatalf("a's answer:\n%s", got)
	}
	for _, r := range a {
		if strings.Contains(lastUserText(r), "estou aguardando") {
			t.Fatalf("a was sent the wait as an answer:\n%s", lastUserText(r))
		}
	}
	if len(b) != 3 || !strings.Contains(lastUserText(b[2]), "410 unidades") || !strings.Contains(lastUserText(b[2]), "Você ainda deve a resposta a a, pedido") {
		t.Fatalf("b's result turn (%d requests):\n%s", len(b), lastUserText(b[len(b)-1]))
	}
	snap, _ := mgr.Get("b")
	found := false
	for _, l := range snap.Lines {
		found = found || strings.Contains(l.Text, "fica em espera até o resultado chegar")
	}
	if !found {
		t.Fatal("b's chat does not say that the answer is held")
	}
}
