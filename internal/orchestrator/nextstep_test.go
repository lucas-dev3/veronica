package orchestrator

import (
	"strings"
	"testing"
)

// NS-01: the endings that are a step announced or offered and not done,
// and the ones that only look like it.
func TestNextStep_Recognized(t *testing.T) {
	yes := []string{
		"Revisei 3 arquivos. Posso continuar com o resto?",
		"Posso continuar?",
		"Fiz os itens 1 a 3. Quer que eu continue com os próximos passos?",
		"Devo prosseguir com os itens 4 a 10?",
		"Done with the first three. Shall I continue with the rest?",
		"Want me to keep going?",
		"Vou verificar agora.",
		"Achei o erro no arquivo config.yaml. Agora vou corrigir o caminho.",
		"Certo, vou rodar os testes:",
		"**Deixa eu olhar os logs.**",
		"Estou verificando os arquivos.",
		"Verificando os arquivos…",
		"Rodando os testes...",
		"Let me check the logs.",
		"I'll now run the tests.",
		"I’m going to fix the import.",
	}
	for _, a := range yes {
		if !stoppedBeforeNextStep(a) {
			t.Errorf("not recognized: %q", a)
		}
	}
	no := []string{
		"",
		"Revisei os 10 arquivos.",
		"Posso apagar a pasta tmp?",
		"Posso continuar apagando os arquivos antigos?", // names an action
		"Quer que eu continue ou prefere revisar antes?",
		"Qual arquivo devo usar?",
		"Vou verificar amanhã.",
		"Vou corrigir quando você confirmar o caminho.",
		"Vou continuar se você quiser.",
		"Vou aplicar a mudança depois da sua aprovação.",
		"Vou atualizar você assim que terminar.",
		"Vou aguardar a resposta do analista.",
		"Pronto. Não vou criar o arquivo.",
		"I'll wait for your answer.",
		"I'll fix it once you approve.",
		"Falta a sua autorização para apagar a pasta. Vou verificar os arquivos agora.", // about consent
		"A mudança é arriscada. Posso continuar?",
		"Apliquei 3 de 10 migrações, aguardando o seu ok para as demais. Posso continuar com o resto?",
		"I need your approval for the delete. Let me check the logs.",
		strings.Repeat("Relato do que fiz. ", 30) + "Posso continuar com o resto?",                                 // long: left to the check
		"Verificando os arquivos, encontrei 3 erros.",                                                              // a report, it does not trail off
		"O relatório está pronto.\n\n" + strings.Repeat("Detalhe do que foi feito. ", 20) + "Vou verificar agora.", // long: a report
	}
	for _, a := range no {
		if stoppedBeforeNextStep(a) {
			t.Errorf("recognized: %q", a)
		}
	}
}

// NS-02: a turn that ends on an announced step goes on in the same turn,
// with no call to the checking model; the pass that follows is checked.
func TestNextStep_TurnGoesOnWithoutACheck(t *testing.T) {
	m, c := newCheckManager(t, pathDefs("x/a"), "FEITO")
	if err := m.Submit("x/a", "corrija o caminho no config"); err != nil {
		t.Fatal(err)
	}
	c.waitStarted(t, "x/a")
	c.release(t, "x/a", passSays("Achei o erro. Agora vou corrigir o caminho.", "shell"))
	c.waitStarted(t, "x/a")
	if n := len(c.checks()); n != 0 {
		t.Fatalf("the checking model was asked %d times before the continuation", n)
	}
	in, turns := c.runsOf(t, "x/a")
	for _, want := range []string{"[aviso da Veronica — continuação automática, não é o usuário]", "você o anunciou, ou perguntou se podia continuar", "não autoriza nada", "as regras para ação arriscada", "Continuação 1 de 8"} {
		if !strings.Contains(in[1], want) {
			t.Fatalf("the continuation misses %q:\n%s", want, in[1])
		}
	}
	if turns[0].TurnID != turns[1].TurnID {
		t.Fatalf("the continuation is another turn: %+v", turns)
	}
	c.release(t, "x/a", passSays("Corrigi o caminho.", "shell"))
	waitState(t, m, "x/a", StateDone)
	if asked := c.checks(); len(asked) != 1 || !strings.Contains(asked[0], "Corrigi o caminho.") {
		t.Fatalf("checks = %q", asked)
	}
	s, _ := m.Get("x/a")
	found := false
	for _, l := range s.Lines {
		found = found || strings.Contains(l.Text, "continuação automática: continua 1 de 8 (anunciou o próximo passo e parou)")
	}
	if !found || len(s.Runs) != 1 {
		t.Fatalf("lines %v, runs %d", found, len(s.Runs))
	}
}

// NS-03: an agent that keeps announcing and does nothing is left after two
// continuations with no tool call.
func TestNextStep_StopsWhenNothingMoves(t *testing.T) {
	m, c := newCheckManager(t, pathDefs("x/a"))
	if err := m.Submit("x/a", "verifique os logs"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		c.waitStarted(t, "x/a")
		c.release(t, "x/a", passSays("Vou verificar agora."))
	}
	waitState(t, m, "x/a", StateDone)
	if in, _ := c.runsOf(t, "x/a"); len(in) != 3 || len(c.checks()) != 0 {
		t.Fatalf("passes = %d, checks = %d", len(in), len(c.checks()))
	}
	s, _ := m.Get("x/a")
	found := false
	for _, l := range s.Lines {
		found = found || strings.Contains(l.Text, "parou depois de duas continuações sem nenhum passo")
	}
	if !found {
		t.Fatal("the chat does not say why it stopped")
	}
}

// NS-04: with the finish check off for the agent, nothing goes on.
func TestNextStep_OffWithTheCheck(t *testing.T) {
	defs := pathDefs("x/a")
	off := false
	defs[0].ConfereTermino = &off
	m, c := newCheckManager(t, defs)
	if err := m.Submit("x/a", "verifique os logs"); err != nil {
		t.Fatal(err)
	}
	c.waitStarted(t, "x/a")
	c.release(t, "x/a", passSays("Vou verificar agora."))
	waitState(t, m, "x/a", StateDone)
	if in, _ := c.runsOf(t, "x/a"); len(in) != 1 {
		t.Fatalf("passes = %d", len(in))
	}
}
