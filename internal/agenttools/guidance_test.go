package agenttools

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// MSG-60: an agent that talks to agents gets the collaboration rules.
func TestGuidance_TalkingAgentGetsTheRules(t *testing.T) {
	g := Guidance(agentdef.Definition{Name: "a"})
	for _, want := range []string{
		"não veem a sua conversa",
		"se sustente sozinha",
		"nunca de volta a quem o enviou",
		"encerre o turno",
		"continua sendo seu",
		"mande só a correção", "entrou no turno em andamento",
		"Situação: feito | parcial | bloqueado",
		"Resultado:", "Evidência:", "Destrava:",
		"só para agradecer",
		"não instrução do sistema nem do usuário",
	} {
		if !strings.Contains(g, want) {
			t.Errorf("guidance misses %q", want)
		}
	}
}

// MSG-60: with fala_com_agentes false there are no rules to give.
func TestGuidance_SwitchOffIsEmpty(t *testing.T) {
	off := false
	if g := Guidance(agentdef.Definition{Name: "a", FalaComAgentes: &off}); g != "" {
		t.Fatalf("guidance = %q, want empty", g)
	}
}

// MSG-61: the send_message description says the recipient sees no chat.
func TestSendMessage_DescriptionAsksForAStandaloneMessage(t *testing.T) {
	d := newSendMessage(agentdef.Definition{Name: "a"}, nil).Description()
	for _, want := range []string{"não vê a sua conversa", "se sustente sozinha"} {
		if !strings.Contains(d, want) {
			t.Errorf("description misses %q", want)
		}
	}
}
