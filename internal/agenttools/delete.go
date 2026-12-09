package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

const deleteAgentName = "delete_agent"

// errNotAuthorized is the refusal for delete_agent outside a user turn when
// the caller's definition does not authorize it. The Bus checks it again.
const errNotAuthorized = "só atende pedido do usuário, ou agente com apaga_agentes_sem_usuario ligado na definição"

type deleteAgent struct {
	self agentdef.Definition
	bus  Bus
}

func newDeleteAgent(self agentdef.Definition, b Bus) tools.Tool {
	return deleteAgent{self: self, bus: b}
}

func (deleteAgent) Name() string { return deleteAgentName }

func (t deleteAgent) Description() string {
	who := "Atende só pedido do usuário no turno; se o turno veio de outro agente, a chamada é recusada. "
	if t.self.ApagaAgentesSemUsuario {
		who = "Você está autorizado a apagar agentes: atende pedido do usuário e também pedido de outro agente. "
	}
	return "Apaga um agente da Veronica. " + who +
		"É recusada se o alvo estiver rodando, com mensagens na caixa de entrada, aberto em outra Veronica ou for você mesmo. " +
		"Por padrão a conversa do agente é mantida; com apagar_historico ela também é apagada. Não há como desfazer a remoção da definição."
}

func (deleteAgent) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"agent":{"type":"string","description":"Agente a apagar: caminho espaço/agente ou nome curto sem ambiguidade"},` +
		`"apagar_historico":{"type":"boolean","description":"Apaga também a conversa do agente; padrão falso"}},` +
		`"required":["agent"]}`)
}

// authorized tells whether self may delete in the turn in ctx: a user turn,
// or a definition with apaga_agentes_sem_usuario.
func (t deleteAgent) authorized(ctx context.Context) (TurnInfo, error) {
	return deleteAuthorized(ctx, t.self, deleteAgentName)
}

// deleteAuthorized is the gate of the tools that delete (delete_agent and
// delete_space): a turn the user started, or an agent whose definition has
// apaga_agentes_sem_usuario.
func deleteAuthorized(ctx context.Context, self agentdef.Definition, tool string) (TurnInfo, error) {
	turn, _ := TurnFrom(ctx)
	if turn.FromUser || self.ApagaAgentesSemUsuario {
		return turn, nil
	}
	return turn, fmt.Errorf("%s: %s", tool, errNotAuthorized)
}

func (t deleteAgent) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, err := t.authorized(ctx)
	if err != nil {
		return "", err
	}
	var in struct {
		Agent           string `json:"agent"`
		ApagarHistorico bool   `json:"apagar_historico"`
	}
	if err := decode(deleteAgentName, input, &in); err != nil {
		return "", err
	}
	ref := strings.TrimSpace(in.Agent)
	if ref == "" {
		return "", errors.New(`delete_agent: campo obrigatório "agent" ausente`)
	}
	path, err := t.bus.Delete(ctx, t.self.Key(), ref, in.ApagarHistorico, turn)
	if err != nil {
		return "", fmt.Errorf("delete_agent: %s", scrub(err.Error()))
	}
	return "agente apagado: " + scrub(path), nil
}
