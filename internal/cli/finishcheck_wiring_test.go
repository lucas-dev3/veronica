package cli

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// FC-20, through the screen's Manager and a scripted provider: the agent
// stops early, the finish check (a call with no tools and only the check's
// instructions) says what is missing, and the agent goes on in the same
// turn. With VERONICA_NO_FINISH_CHECK the turn ends at the first answer.
func TestWiring_FinishCheckMakesTheAgentGoOn(t *testing.T) {
	for _, off := range []bool{false, true} {
		checks := 0
		script := func(marker string, n int) llm.Message {
			if marker == "" { // the check: not the agent's instructions
				if checks++; checks == 1 {
					return endTurn("CONTINUAR\nfaltam os itens 4 a 10")
				}
				return endTurn("FEITO")
			}
			if n == 0 {
				return endTurn("revisei 3 itens; posso continuar?")
			}
			return endTurn("revisei os 10 itens")
		}
		e := newEnv(t)
		if !off {
			t.Setenv("VERONICA_NO_FINISH_CHECK", "")
		}
		_, mgr, p := wiredEnvIn(t, e, script)
		if err := mgr.Submit("a", "revise os 10 itens"); err != nil {
			t.Fatal(err)
		}
		waitState(t, mgr, "a", orchestrator.StateDone)
		reqs := p.reqs("AGENTE-A")
		if off {
			if len(reqs) != 1 || checks != 0 {
				t.Fatalf("off: %d requests of the agent, %d checks", len(reqs), checks)
			}
			continue
		}
		if len(reqs) != 2 || checks != 2 {
			t.Fatalf("%d requests of the agent, %d checks", len(reqs), checks)
		}
		if got := lastUserText(reqs[1]); !strings.Contains(got, "conferência de término") || !strings.Contains(got, "faltam os itens 4 a 10") {
			t.Fatalf("the continuation:\n%s", got)
		}
		check := p.reqs("")
		if len(check) == 0 || len(check[0].Tools) != 0 || !strings.Contains(check[0].System, "Você confere se um agente de IA concluiu o pedido") ||
			!strings.Contains(lastUserText(check[0]), "<<<INÍCIO PEDIDO>>>\nrevise os 10 itens\n<<<FIM PEDIDO>>>") {
			t.Fatalf("the check request: %+v", check)
		}
	}
}
