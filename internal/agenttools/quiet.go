package agenttools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

type noUpdate struct {
	self agentdef.Definition
	bus  Bus
}

func newNoUpdate(self agentdef.Definition, b Bus) tools.Tool { return noUpdate{self: self, bus: b} }

func (noUpdate) Name() string { return "no_update" }

func (noUpdate) Description() string {
	return "Encerra o turno em silêncio. Só quando o turno leu o aviso de outro agente (uma mensagem que não pede resposta) e nada nele é novo para o usuário. " +
		"Não escreva texto antes nem depois: a Veronica não mostra o turno como concluído nem avisa o usuário. " +
		"Um resultado que o usuário espera (a resposta a um pedido seu, o relatório de uma tarefa, o aviso de que um agente parou) é novidade: conte a ele. " +
		"Se o turno também trouxe um pedido de outro agente, responda a ele antes."
}

func (noUpdate) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t noUpdate) Run(ctx context.Context, _ json.RawMessage) (string, error) {
	if err := t.bus.Quiet(ctx, t.self.Key(), turnOrZero(ctx)); err != nil {
		return "", fmt.Errorf("no_update: %w", err)
	}
	return "o turno termina em silêncio: encerre agora, sem escrever nada", nil
}
